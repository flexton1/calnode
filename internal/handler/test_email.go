package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/calnode/calnode/internal/booking"
	"github.com/calnode/calnode/internal/i18n"
	"github.com/calnode/calnode/internal/mailer"
)

// SendTestEmail handles POST /v1/event-types/{slug}/test-email.
// It sends a sample email to the caller so they can preview how the custom message
// looks inside the real email template. The recipient is always the signed-in caller.
func (h *Handler) SendTestEmail(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())
	slug := r.PathValue("slug")
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)

	var req struct {
		Type string `json:"type"` // confirmation | cancellation | reschedule | reminder | acceptance
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	validTypes := map[string]bool{
		"confirmation": true, "cancellation": true,
		"reschedule": true, "reminder": true, "acceptance": true,
	}
	if !validTypes[req.Type] {
		h.writeError(w, http.StatusBadRequest, "type must be one of: confirmation, cancellation, reschedule, reminder, acceptance")
		return
	}

	// Load the event type, its owner and its custom messages (verifies the caller may
	// edit it first).
	var etID, etName, routingMode, inviteDelivery, ownerEmail string
	var owner hostDisplay
	var durationMinutes int
	var locVal, msgConf, msgCancel, msgResched, msgRemind sql.NullString
	var subjConf, subjCancel, subjResched, subjRemind, msgAccept, msgAcceptHTML, subjAccept sql.NullString
	err := h.db.QueryRowContext(r.Context(), `
		SELECT u.id, u.name, u.email, COALESCE(u.avatar_url, ''),
		       et.id, et.name, et.duration_minutes, et.location_value, et.routing_mode, et.invite_delivery,
		       et.msg_confirmation, et.msg_cancellation, et.msg_reschedule, et.msg_reminder,
		       et.subj_confirmation, et.subj_cancellation, et.subj_reschedule, et.subj_reminder,
		       et.msg_acceptance, et.msg_acceptance_html, et.subj_acceptance
		FROM event_types et
		JOIN users u ON u.id = et.user_id
		WHERE et.slug = ?`, slug).
		Scan(&owner.ID, &owner.Name, &ownerEmail, &owner.AvatarURL, &etID, &etName, &durationMinutes, &locVal, &routingMode, &inviteDelivery,
			&msgConf, &msgCancel, &msgResched, &msgRemind,
			&subjConf, &subjCancel, &subjResched, &subjRemind, &msgAccept, &msgAcceptHTML, &subjAccept)
	if err == sql.ErrNoRows || (err == nil && !canManageEventType(user, owner.ID)) {
		h.writeError(w, http.StatusNotFound, "event type not found")
		return
	}
	if err != nil {
		h.logger.ErrorContext(r.Context(), "test email: load event type", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	// Check email is configured after verifying ownership so 404 takes precedence.
	if !h.isEmailEnabled() {
		h.writeError(w, http.StatusServiceUnavailable, "Email is not configured on this server — add SMTP settings to enable sending")
		return
	}

	// Pick the custom note + subject for the requested email type. NullString.String
	// is "" when unset, which is exactly the "use the default" sentinel.
	var customNote, customSubject string
	switch req.Type {
	case "confirmation":
		customNote, customSubject = msgConf.String, subjConf.String
	case "cancellation":
		customNote, customSubject = msgCancel.String, subjCancel.String
	case "reschedule":
		customNote, customSubject = msgResched.String, subjResched.String
	case "reminder":
		customNote, customSubject = msgRemind.String, subjRemind.String
	case "acceptance":
		customNote, customSubject = msgAccept.String, subjAccept.String
	}

	// Build placeholder booking data. The sample date is tomorrow at 14:00 UTC.
	if durationMinutes < 1 {
		durationMinutes = 30
	}
	start := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 1).Add(14 * time.Hour)
	end := start.Add(time.Duration(durationMinutes) * time.Minute)

	d := mailer.BookingData{
		BookingID:         "preview-test",
		EventTypeName:     etName,
		EventTypeSlug:     slug,
		HostName:          owner.Name,
		HostEmail:         ownerEmail,
		OrganizerName:     "Alex Johnson",
		OrganizerEmail:    user.Email, // send to host so they can review it
		OrganizerTimezone: user.IANATZ,
		StartAt:           start,
		EndAt:             end,
		PreviousStartAt:   start.AddDate(0, 0, -1), // for reschedule preview
		PreviousEndAt:     end.AddDate(0, 0, -1),
		LocationValue:     locVal.String,
		BaseURL:           h.publicURL(),
		CustomNote:        customNote,
		SubjectOverride:   customSubject,
	}
	brand := h.loadBranding(r.Context())
	if req.Type == "acceptance" {
		d.AcceptanceMessageHTML = msgAcceptHTML.String
		d.Locale = i18n.Get(brand.FallbackLocale)
		h.prepareAcceptancePreview(r.Context(), &d, etID, routingMode, inviteDelivery, owner)
	}
	brand.ApplyTo(&d, d.BaseURL)

	msg, _ := mailer.RenderBookingMessage(req.Type, d)
	if strings.HasPrefix(msg.Text, "(template render error:") {
		h.logger.ErrorContext(r.Context(), "test email: template render failed", "body", msg.Text)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	msg.Subject = "[TEST] " + msg.Subject
	if err := h.mailer.Send(r.Context(), msg); err != nil {
		h.logger.ErrorContext(r.Context(), "test email: send", "error", err)
		h.writeError(w, http.StatusInternalServerError, "failed to send test email")
		return
	}

	h.writeJSON(w, http.StatusOK, map[string]any{
		"sent": true,
		"to":   user.Email,
	})
}

func (h *Handler) prepareAcceptancePreview(ctx context.Context, d *mailer.BookingData, eventTypeID, routingMode, inviteDelivery string, owner hostDisplay) {
	d.AcceptancePreview = true
	hosts := h.displayHosts(ctx, eventTypeID, routingMode)
	if len(hosts) == 0 {
		hosts = []hostDisplay{owner}
	} else if routingMode != "collective" {
		hosts = hosts[:1] // one representative of the rotation, or the fixed host
	}
	for _, host := range hosts {
		d.AcceptanceHosts = append(d.AcceptanceHosts, host.emailHost(d.BaseURL))
	}

	switch inviteDelivery {
	case booking.InviteByCalnode:
		d.AcceptInInvite = h.rsvpAddress(ctx) != ""
	case booking.InviteByCalendar:
		gc := h.getCal()
		if gc == nil {
			return
		}
		for _, host := range hosts {
			if provider := gc.InviteResponseProvider(ctx, host.ID); provider != "" {
				d.AcceptInInvite = true
				d.PreviewCalendarLink = d.PreviewCalendarLink || provider == "google"
			}
		}
		if d.AcceptInInvite {
			d.CalendarEventTitle = d.Tf("calendar_event_summary", d.EventTypeName, d.OrganizerName)
		}
	}
}
