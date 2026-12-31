package handler

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"time"

	"github.com/calnode/calnode/internal/booking"
	"github.com/calnode/calnode/internal/i18n"
	"github.com/calnode/calnode/internal/webhook"
)

// Answer later (migration 00090, per event type, off by default).
//
// An integration that books for someone in a chat has a name, an email and a time, and
// asking there for everything on the intake form loses bookings. With answer_later the
// booking is made at once and the confirmation email links to the questions, on a page
// behind the booking's own manage token. The booking page itself never offers it.

//go:embed templates/answers.html
var answersTmplSrc string

var answersTmpl = template.Must(template.Must(template.New("answers").Funcs(template.FuncMap{
	"supportedLocales": i18n.SupportedLocales,
}).Parse(sharedPartialsSrc)).Parse(answersTmplSrc))

// allowAnswerLater reports whether this request may book without the required answers: the
// event type opted in and the API key belongs to its owner or an administrator. The booking
// endpoint is public, so without the key anyone could skip the form. Writes the error response.
func (h *Handler) allowAnswerLater(w http.ResponseWriter, r *http.Request, et *bookableEventType) bool {
	var userID string
	var isAdmin, enabled bool
	if err := h.db.QueryRowContext(r.Context(), `
		SELECT u.id, u.is_admin, (SELECT answers_later FROM event_types WHERE id = ?)
		FROM api_keys ak JOIN users u ON u.id = ak.user_id
		WHERE ak.key_hash = ? AND u.archived_at IS NULL`,
		et.ID, hashAPIKey(extractAPIKey(r))).Scan(&userID, &isAdmin, &enabled); err != nil || !isAdmin && userID != et.UserID {
		h.writeError(w, http.StatusForbidden, "answer_later needs an API key of the event type's owner or an administrator")
		return false
	}
	if !enabled {
		h.writeError(w, http.StatusBadRequest, "this event type does not collect answers later")
		return false
	}
	return true
}

// AnswersPage handles GET /manage/{token}/answers.
func (h *Handler) AnswersPage(w http.ResponseWriter, r *http.Request) {
	ctx, token, loc := r.Context(), r.PathValue("token"), h.resolveLocale(r)
	b, err := h.bookingSvc.ValidateManageToken(ctx, token)
	if errors.Is(err, booking.ErrTokenNotFound) {
		h.renderManageTemplate(w, r, answersTmpl, managePageData{TokenInvalid: true}, loc)
		return
	}
	var data managePageData
	if err == nil {
		data, err = h.loadManageData(r, b, token, loc)
	}
	if err == nil && data.AnswersPending {
		data.Questions, err = h.pendingQuestions(ctx, b)
	}
	if err != nil {
		h.logger.ErrorContext(ctx, "answers page", "error", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	h.renderManageTemplate(w, r, answersTmpl, data, loc)
}

// pendingQuestions are the event type's questions, filled in with what was answered already.
func (h *Handler) pendingQuestions(ctx context.Context, b *booking.Booking) ([]bookQuestion, error) {
	questions, err := h.loadBookQuestions(ctx, b.EventTypeID)
	if err != nil {
		return nil, err
	}
	rows, err := h.db.QueryContext(ctx, `SELECT question_id, value FROM booking_answers WHERE booking_id = ?`, b.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	given := map[string]string{}
	for rows.Next() {
		var id, value string
		if err := rows.Scan(&id, &value); err != nil {
			return nil, err
		}
		given[id] = value
	}
	for i := range questions {
		questions[i].Value = given[questions[i].ID]
	}
	return questions, rows.Err()
}

// SubmitAnswers handles POST /manage/{token}/answers.
func (h *Handler) SubmitAnswers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	b, err := h.bookingSvc.ValidateManageToken(ctx, r.PathValue("token"))
	if errors.Is(err, booking.ErrTokenNotFound) {
		h.writeError(w, http.StatusNotFound, "manage link not found or expired")
		return
	}
	if err != nil {
		h.logger.ErrorContext(ctx, "submit answers: validate token", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	var req struct {
		Language string `json:"language"`
		Answers  []struct {
			QuestionID string `json:"question_id"`
			Value      string `json:"value"`
		} `json:"answers"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	answers, _, err := h.validateAnswers(w, r, b.EventTypeID, i18n.Resolve("", req.Language), req.Answers, false)
	if err != nil {
		return // validateAnswers already wrote the error response
	}
	if err := h.bookingSvc.SaveLateAnswers(ctx, b.ID, answers); err != nil {
		if errors.Is(err, booking.ErrAnswersNotPending) {
			h.writeError(w, http.StatusConflict, "this booking is not waiting for answers")
			return
		}
		h.logger.ErrorContext(ctx, "submit answers: save", "error", err, "booking_id", b.ID)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	h.announceLateAnswers(context.WithoutCancel(ctx), b.ID)
	h.writeJSON(w, http.StatusOK, map[string]bool{"answers_pending": false})
}

// announceLateAnswers tells webhooks and the hosts' calendars about answers that came after
// the booking. The answers are saved, so failures are only logged.
func (h *Handler) announceLateAnswers(ctx context.Context, bookingID string) {
	b, err := h.bookingSvc.Get(ctx, bookingID)
	if err != nil {
		h.logger.Error("late answers: reload booking", "error", err, "booking_id", bookingID)
		return
	}
	var slug, locale string
	if err := h.db.QueryRowContext(ctx, `
		SELECT et.slug, COALESCE((SELECT locale FROM booking_attendees WHERE booking_id = ? AND is_organizer = 1), '')
		FROM event_types et WHERE et.id = ?`, b.ID, b.EventTypeID).Scan(&slug, &locale); err != nil {
		h.logger.Error("late answers: load event type", "error", err, "booking_id", b.ID)
		return
	}
	if h.webhookSvc != nil {
		p := webhook.BookingPayload{
			ID: b.ID, EventTypeSlug: slug, HostID: b.HostID, Status: b.Status,
			StartAt: b.StartAt.UTC().Format(time.RFC3339), EndAt: b.EndAt.UTC().Format(time.RFC3339),
			LocationValue: b.LocationValue, CreatedAt: b.CreatedAt.UTC().Format(time.RFC3339),
			BaseURL: h.publicURL(), LateAnswers: true,
		}
		for _, event := range []string{webhook.EventBookingAnswered, webhook.EventBookingCreated} {
			if err := h.webhookSvc.Enqueue(ctx, event, p); err != nil {
				h.logger.Error("late answers: enqueue webhook", "error", err, "event", event, "booking_id", b.ID)
			}
		}
	}
	go h.addLateAnswersToCalendar(ctx, b.ID, i18n.Get(locale))
}

// addLateAnswersToCalendar rewrites the description of the hosts' events, which was written
// before the answers existed.
func (h *Handler) addLateAnswersToCalendar(ctx context.Context, bookingID string, loc *i18n.Locale) {
	gc := h.getCal()
	if gc == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, dispatchCalendarBudget)
	defer cancel()
	rows, err := h.db.QueryContext(ctx, `
		SELECT bh.user_id, bh.external_event_id, COALESCE(bh.external_calendar_id, ''), COALESCE(bh.external_provider, '')
		FROM booking_hosts bh
		JOIN bookings b ON b.id = bh.booking_id
		JOIN event_types et ON et.id = b.event_type_id
		WHERE bh.booking_id = ? AND COALESCE(bh.external_event_id, '') != '' AND et.answers_in_calendar_event = 1`, bookingID)
	if err != nil {
		h.logger.Error("late answers: load calendar events", "error", err, "booking_id", bookingID)
		return
	}
	type hostEvent struct{ user, event, calendar, provider string }
	var events []hostEvent
	for rows.Next() {
		var e hostEvent
		if err := rows.Scan(&e.user, &e.event, &e.calendar, &e.provider); err != nil {
			h.logger.Error("late answers: scan calendar event", "error", err, "booking_id", bookingID)
			continue
		}
		events = append(events, e)
	}
	err = rows.Err()
	rows.Close() // before the calls below: the pool has a single connection
	if err != nil {
		h.logger.Error("late answers: read calendar events", "error", err, "booking_id", bookingID)
	}
	if len(events) == 0 {
		return
	}
	description := h.calendarEventDescription(ctx, loc, bookingID)
	for _, e := range events {
		if err := gc.UpdateEventDescription(ctx, e.user, e.calendar, e.event, e.provider, description); err != nil {
			h.logger.Error("late answers: update calendar event", "error", err, "booking_id", bookingID, "host", e.user)
		}
	}
}
