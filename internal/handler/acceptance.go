package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/calnode/calnode/internal/booking"
	"github.com/calnode/calnode/internal/branding"
	"github.com/calnode/calnode/internal/calendar"
	"github.com/calnode/calnode/internal/i18n"
	"github.com/calnode/calnode/internal/mailer"
	"github.com/calnode/calnode/internal/uid"
	"github.com/calnode/calnode/internal/webhook"
)

// Invite acceptance checks (migration 00085, per event type, off by default).
//
// After a booking is made, a chain of acceptance.check jobs asks whether the booker accepted
// the invite. Each nudge step that finds no acceptance emails the booker and raises
// booking.acceptance_nudge (for texts or other channels), then queues the next step. The
// final step cancels the booking. The chain ends as soon as the booker accepts, in their
// calendar or with the button on the manage page.
//
// Two rules keep the cancellation honest:
//   - It needs a positive "not accepted" from the calendar. When the answer cannot be read
//     (no Google/Microsoft event, a provider error), the booking stays.
//   - The booker was told. Only a nudge email that said the booking would be cancelled, or
//     the booker declining, allows it.
//
// Steps are queued one at a time, each counted from when the previous one actually ran, so a
// server that was down for a day does not send every nudge and the cancellation at once.

const (
	acceptanceJobType = "acceptance.check"
	// acceptanceCancelCutoff: nobody is cancelled this close to the start.
	acceptanceCancelCutoff = time.Hour
	// acceptanceMaxTries bounds how often one step is put off, at 5, 10, 20... minutes: about
	// 21 hours in all. After that the chain ends and the booking stays.
	acceptanceMaxTries = 8

	acceptanceMaxNudges  = 5
	acceptanceMinMinutes = 5
	acceptanceMaxMinutes = 7 * 24 * 60

	// The booker's local hours that acceptance_daytime_only allows.
	acceptanceDayStart = 8
	acceptanceDayEnd   = 21
)

// acceptanceAskTimeout bounds asking the hosts' calendars about one booking. The provider
// clients have no timeout of their own, and a stalled one would hold up the whole job queue.
var acceptanceAskTimeout = 15 * time.Second

// acceptanceJob is one step of a booking's chain. StartAt and HostID describe the booking
// the chain was started for; a job that no longer matches is stale.
type acceptanceJob struct {
	BookingID string `json:"booking_id"`
	StartAt   string `json:"start_at"`
	HostID    string `json:"host_id"`
	Chain     string `json:"chain"`            // random id shared by the chain's steps
	Step      int    `json:"step"`             // index into the nudges; past the last one = final check
	Warned    bool   `json:"warned,omitempty"` // the last nudge email said the booking would be cancelled
	Try       int    `json:"try,omitempty"`    // times this step was put off
}

type acceptanceSettings struct {
	Enabled     bool
	Nudges      []int // minutes; the first from the booking, each later one from the nudge before
	CancelAfter int   // minutes from the last nudge; 0 = never cancel
	DaytimeOnly bool
}

func (h *Handler) loadAcceptanceSettings(ctx context.Context, eventTypeID string) (acceptanceSettings, error) {
	var s acceptanceSettings
	var nudges string
	if err := h.db.QueryRowContext(ctx, `
		SELECT acceptance_enabled, acceptance_nudge_minutes, acceptance_cancel_after_minutes, acceptance_daytime_only
		FROM event_types WHERE id = ?`, eventTypeID).
		Scan(&s.Enabled, &nudges, &s.CancelAfter, &s.DaytimeOnly); err != nil {
		return s, fmt.Errorf("acceptance: load settings: %w", err)
	}
	if err := json.Unmarshal([]byte(nudges), &s.Nudges); err != nil {
		return s, fmt.Errorf("acceptance: parse nudges: %w", err)
	}
	if len(s.Nudges) == 0 {
		s.Enabled = false
	}
	return s, nil
}

// runAt is when a step due the given minutes after now should run.
func (s acceptanceSettings) runAt(now time.Time, minutes int, tz string) time.Time {
	at := now.Add(time.Duration(minutes) * time.Minute)
	if s.DaytimeOnly {
		at = nextDaytime(at, tz)
	}
	return at
}

// nextDaytime returns t, or the next morning's start when t falls outside daytime in tz. An
// unknown timezone leaves t alone.
func nextDaytime(t time.Time, tz string) time.Time {
	loc, err := time.LoadLocation(tz)
	if tz == "" || err != nil {
		return t
	}
	l := t.In(loc)
	switch {
	case l.Hour() < acceptanceDayStart:
		return time.Date(l.Year(), l.Month(), l.Day(), acceptanceDayStart, 0, 0, 0, loc)
	case l.Hour() >= acceptanceDayEnd:
		return time.Date(l.Year(), l.Month(), l.Day()+1, acceptanceDayStart, 0, 0, 0, loc)
	}
	return t
}

func validAcceptanceNudges(minutes []int) error {
	if len(minutes) == 0 || len(minutes) > acceptanceMaxNudges {
		return fmt.Errorf("acceptance_nudge_minutes needs 1 to %d entries", acceptanceMaxNudges)
	}
	for _, m := range minutes {
		if m < acceptanceMinMinutes || m > acceptanceMaxMinutes {
			return fmt.Errorf("acceptance_nudge_minutes must be between %d and %d", acceptanceMinMinutes, acceptanceMaxMinutes)
		}
	}
	return nil
}

func validAcceptanceCancelAfter(minutes int) error {
	if minutes != 0 && (minutes < acceptanceMinMinutes || minutes > acceptanceMaxMinutes) {
		return fmt.Errorf("acceptance_cancel_after_minutes must be 0 (never) or between %d and %d", acceptanceMinMinutes, acceptanceMaxMinutes)
	}
	return nil
}

// acceptanceBooker is the booker as the checks need them.
type acceptanceBooker struct {
	email, tz, locale, rsvp string
}

func (h *Handler) loadAcceptanceBooker(ctx context.Context, bookingID string) (acceptanceBooker, error) {
	var a acceptanceBooker
	err := h.db.QueryRowContext(ctx, `
		SELECT email, iana_timezone, locale, rsvp_status
		FROM booking_attendees WHERE booking_id = ? AND is_organizer = 1`, bookingID).
		Scan(&a.email, &a.tz, &a.locale, &a.rsvp)
	return a, err
}

func (h *Handler) enqueueAcceptance(ctx context.Context, job acceptanceJob, at time.Time) error {
	payload, err := json.Marshal(job)
	if err != nil {
		return fmt.Errorf("acceptance: marshal job: %w", err)
	}
	if _, err := h.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO jobs (id, type, payload, run_at, status, attempts, max_attempts)
		VALUES (?, ?, ?, ?, 'pending', 0, 3)`,
		uid.New(), acceptanceJobType, string(payload), at.UTC().Format(time.RFC3339)); err != nil {
		return fmt.Errorf("acceptance: enqueue: %w", err)
	}
	return nil
}

// startAcceptanceChecks begins a booking's chain from its first nudge, replacing any chain
// still queued. No-op when the event type does not use the checks.
func (h *Handler) startAcceptanceChecks(ctx context.Context, b *booking.Booking) error {
	s, err := h.loadAcceptanceSettings(ctx, b.EventTypeID)
	if err != nil || !s.Enabled {
		return err
	}
	a, err := h.loadAcceptanceBooker(ctx, b.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("acceptance: load booker: %w", err)
	}
	if _, err := h.db.ExecContext(ctx, `
		DELETE FROM jobs WHERE type = ? AND status = 'pending' AND json_extract(payload, '$.booking_id') = ?`,
		acceptanceJobType, b.ID); err != nil {
		return fmt.Errorf("acceptance: replace chain: %w", err)
	}
	at := s.runAt(time.Now(), s.Nudges[0], a.tz)
	if !at.Before(b.StartAt) {
		return nil
	}
	return h.enqueueAcceptance(ctx, acceptanceJob{
		BookingID: b.ID, StartAt: b.StartAt.UTC().Format(time.RFC3339), HostID: b.HostID, Chain: uid.New(),
	}, at)
}

// restartAcceptanceChecks is startAcceptanceChecks for a booking that moved: the booker's
// answer was to the old time, so it is cleared and asked for again.
func (h *Handler) restartAcceptanceChecks(ctx context.Context, b *booking.Booking) error {
	s, err := h.loadAcceptanceSettings(ctx, b.EventTypeID)
	if err != nil || !s.Enabled {
		return err
	}
	if _, err := h.db.ExecContext(ctx, `
		UPDATE booking_attendees SET rsvp_status = 'needs-action', rsvp_at = NULL
		WHERE booking_id = ? AND is_organizer = 1 AND rsvp_status != 'needs-action'`, b.ID); err != nil {
		return fmt.Errorf("acceptance: clear answer: %w", err)
	}
	return h.startAcceptanceChecks(ctx, b)
}

// bookerInvite checks the booker's response and finds the calendar event to link in the nudge.
// An empty response means no provider could determine the booker's answer.
func (h *Handler) bookerInvite(ctx context.Context, b *booking.Booking, a acceptanceBooker) (calendar.GuestInvite, error) {
	switch b.InviteDelivery {
	case booking.InviteByNone:
		return calendar.GuestInvite{}, nil
	case booking.InviteByCalnode:
		// Answers arrive by email (rsvp_inbound.go), but only for an invite that went out
		// with a private reply address while tracking is set up.
		var organizer string
		if err := h.db.QueryRowContext(ctx,
			`SELECT invite_organizer FROM bookings WHERE id = ?`, b.ID).Scan(&organizer); err != nil {
			return calendar.GuestInvite{}, err
		}
		if base := h.rsvpAddress(ctx); base == "" || !isReplyAddressFor(organizer, base) {
			return calendar.GuestInvite{}, nil
		}
		return calendar.GuestInvite{Response: a.rsvp}, nil
	}

	gc := h.getCal()
	if gc == nil {
		return calendar.GuestInvite{}, nil
	}
	hosts, err := h.assignedHosts(ctx, b.ID)
	if err != nil {
		return calendar.GuestInvite{}, err
	}
	// Group bookings can have several invites. Any acceptance stops the checks, while
	// the reminder can link to any pending invite that has a guest-facing URL.
	var invite, details calendar.GuestInvite
	var firstErr error
	for _, host := range hosts {
		got, err := gc.GuestInvite(ctx, host.UserID, host.ExternalCalendarID, host.ExternalEventID, host.ExternalProvider, a.email)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if got.Response == calendar.GuestAccepted {
			return got, nil
		}
		if got.Response != "" && (invite.Response == "" || invite.Response == calendar.GuestNeedsAction) {
			invite = got
		}
		if got.Response != calendar.GuestDeclined && details.EventURL == "" &&
			(got.EventURL != "" || details.Title == "") {
			details = got
		}
	}
	if firstErr != nil {
		return calendar.GuestInvite{}, firstErr
	}
	if details.EventURL != "" || invite.Title == "" {
		invite.Title, invite.EventURL = details.Title, details.EventURL
	}
	return invite, nil
}

// pendingAcceptanceBooking returns the booking while it still matches this chain's time.
// The caller handles host changes separately, since they need a fresh chain.
func (h *Handler) pendingAcceptanceBooking(ctx context.Context, job acceptanceJob, now time.Time) (*booking.Booking, error) {
	b, err := h.bookingSvc.Get(ctx, job.BookingID)
	if errors.Is(err, booking.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if b.Status != "confirmed" || !now.Before(b.StartAt) || job.StartAt != b.StartAt.UTC().Format(time.RFC3339) {
		return nil, nil
	}
	return b, nil
}

// JobAcceptanceCheck runs one step of a booking's acceptance chain. Settings are read as they
// are now, so switching the checks off, or cancelling off, also stops chains under way.
func (h *Handler) JobAcceptanceCheck(ctx context.Context, payload string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var job acceptanceJob
	if err := json.Unmarshal([]byte(payload), &job); err != nil {
		return fmt.Errorf("acceptance: parse job: %w", err)
	}
	now := time.Now()
	b, err := h.pendingAcceptanceBooking(ctx, job, now)
	if err != nil || b == nil {
		return err
	}
	s, err := h.loadAcceptanceSettings(ctx, b.EventTypeID)
	if err != nil {
		return err
	}
	if !s.Enabled {
		return nil
	}
	a, err := h.loadAcceptanceBooker(ctx, b.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("acceptance: load booker: %w", err)
	}
	if a.rsvp == calendar.GuestAccepted {
		return nil
	}
	if job.HostID != b.HostID {
		// Reassigned: the new host's calendar sent a new invite that nobody has been asked
		// about yet, and an answer to the old one is gone with its event. Begin again.
		return h.startAcceptanceChecks(ctx, b)
	}
	if at := s.runAt(now, 0, a.tz); at.After(now) {
		return h.postponeAcceptance(ctx, job, at)
	}

	askCtx, stopAsking := context.WithTimeout(ctx, acceptanceAskTimeout)
	invite, err := h.bookerInvite(askCtx, b, a)
	stopAsking()
	if err != nil {
		h.logger.WarnContext(ctx, "acceptance: could not read the booker's answer", "error", err, "booking_id", b.ID)
		return h.retryAcceptance(ctx, job)
	}

	// The calendar lookup can outlast a reschedule, reassignment, RSVP or settings change.
	now = time.Now()
	b, err = h.pendingAcceptanceBooking(ctx, job, now)
	if err != nil || b == nil {
		return err
	}
	s, err = h.loadAcceptanceSettings(ctx, b.EventTypeID)
	if err != nil || !s.Enabled {
		return err
	}
	bookerNow, err := h.loadAcceptanceBooker(ctx, b.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("acceptance: reload booker: %w", err)
	}
	if bookerNow.rsvp == calendar.GuestAccepted {
		return nil
	}
	if job.HostID != b.HostID {
		return h.startAcceptanceChecks(ctx, b)
	}
	if invite.Response != calendar.GuestAccepted && bookerNow.rsvp != a.rsvp {
		invite.Response = bookerNow.rsvp
	}
	a = bookerNow
	answer := invite.Response
	if rsvpStatuses[answer] && answer != a.rsvp {
		if err := h.recordCalendarAnswer(ctx, b.ID, a.rsvp, answer); err != nil {
			return err
		}
	}
	if answer == calendar.GuestAccepted {
		return nil
	}
	if at := s.runAt(now, 0, a.tz); at.After(now) {
		return h.postponeAcceptance(ctx, job, at)
	}
	if job.Step < len(s.Nudges) {
		return h.acceptanceNudge(ctx, b, a, s, job, invite)
	}
	return h.acceptanceFinal(ctx, b, a, s, job, answer)
}

// retryAcceptance puts a step off after a failure that may pass.
func (h *Handler) retryAcceptance(ctx context.Context, job acceptanceJob) error {
	return h.postponeAcceptance(ctx, job, time.Now().Add(5*time.Minute<<job.Try))
}

// postponeAcceptance queues the same step again. Try also keeps the payload different from
// the job now running, which the live-jobs unique index would otherwise reject.
func (h *Handler) postponeAcceptance(ctx context.Context, job acceptanceJob, at time.Time) error {
	if job.Try >= acceptanceMaxTries {
		h.logger.WarnContext(ctx, "acceptance: giving up; the booking stays", "booking_id", job.BookingID, "step", job.Step)
		return nil
	}
	job.Try++
	// The failure may have been ctx running out; the retry must still be saved.
	return h.enqueueAcceptance(context.WithoutCancel(ctx), job, at)
}

// recordCalendarAnswer stores an answer read from the calendar, unless the stored one changed
// since it was loaded: a "Yes, I'll be there" clicked meanwhile is newer.
func (h *Handler) recordCalendarAnswer(ctx context.Context, bookingID, from, to string) error {
	res, err := h.db.ExecContext(ctx, `
		UPDATE booking_attendees SET rsvp_status = ?, rsvp_at = ?
		WHERE booking_id = ? AND is_organizer = 1 AND rsvp_status = ?`,
		to, time.Now().UTC().Format(time.RFC3339), bookingID, from)
	if err != nil {
		return fmt.Errorf("acceptance: record answer: %w", err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		h.enqueueRSVPWebhook(ctx, bookingID, to)
	}
	return nil
}

// acceptanceCancellable reports whether a booking may be cancelled automatically at all. A
// paid one never is: paying is a clearer yes than Accept, and cancelling would refund it.
func acceptanceCancellable(b *booking.Booking, s acceptanceSettings, at time.Time) bool {
	return s.CancelAfter > 0 && (b.PaymentStatus == "" || b.PaymentStatus == "none") &&
		!at.After(b.StartAt.Add(-acceptanceCancelCutoff))
}

func (h *Handler) acceptanceNudge(ctx context.Context, b *booking.Booking, a acceptanceBooker, s acceptanceSettings, job acceptanceJob, invite calendar.GuestInvite) error {
	last := job.Step == len(s.Nudges)-1
	gap := s.CancelAfter
	if !last {
		gap = s.Nudges[job.Step+1]
	}
	nextAt := s.runAt(time.Now(), gap, a.tz)
	declined := invite.Response == calendar.GuestDeclined
	finalNext := last && acceptanceCancellable(b, s, nextAt)

	// Someone who said no is not asked again; later steps only see whether they changed
	// their mind.
	warned := false
	if !declined {
		warned = finalNext && invite.Response != "" && h.isEmailEnabled()
		if err := h.sendAcceptanceNudge(ctx, b, job, invite, warned); err != nil {
			h.logger.WarnContext(ctx, "acceptance: nudge not sent", "error", err, "booking_id", b.ID)
			return h.retryAcceptance(ctx, job)
		}
	}

	if last && !(finalNext && (warned || declined)) {
		return nil
	}
	if !nextAt.Before(b.StartAt) {
		return nil
	}
	job.Step, job.Warned, job.Try = job.Step+1, warned, 0
	return h.enqueueAcceptance(ctx, job, nextAt)
}

// sendAcceptanceNudge raises the webhook and emails the booker. The webhook goes first and is
// keyed on the chain and step, so a retry after a failed email does not text the booker twice.
func (h *Handler) sendAcceptanceNudge(ctx context.Context, b *booking.Booking, job acceptanceJob, invite calendar.GuestInvite, warn bool) error {
	d, err := h.loadCancellationData(ctx, b)
	if err != nil {
		return err
	}
	if h.webhookSvc != nil {
		key := fmt.Sprintf("booking.acceptance_nudge|%s|%s|%d", b.ID, job.Chain, job.Step)
		if err := h.webhookSvc.EnqueueOnce(ctx, "booking.acceptance_nudge", webhook.BookingPayload{
			ID:            b.ID,
			EventTypeSlug: d.EventTypeSlug,
			HostID:        b.HostID,
			StartAt:       b.StartAt.UTC().Format(time.RFC3339),
			EndAt:         b.EndAt.UTC().Format(time.RFC3339),
			Status:        b.Status,
			LocationValue: b.LocationValue,
			CreatedAt:     b.CreatedAt.UTC().Format(time.RFC3339),
			RSVPStatus:    invite.Response,
			NudgeNumber:   job.Step + 1,
		}, key); err != nil {
			return fmt.Errorf("enqueue webhook: %w", err)
		}
	}
	if !h.isEmailEnabled() || d.OrganizerEmail == "" {
		return nil
	}

	d.BaseURL = h.publicURL()
	h.applyBranding(ctx, &d)
	for _, host := range h.displayHostsForBooking(ctx, b.ID) {
		d.AcceptanceHosts = append(d.AcceptanceHosts, host.emailHost(d.BaseURL))
	}
	var note, noteHTML, subject sql.NullString
	if err := h.db.QueryRowContext(ctx,
		`SELECT msg_acceptance, msg_acceptance_html, subj_acceptance FROM event_types WHERE id = ?`, b.EventTypeID).Scan(&note, &noteHTML, &subject); err != nil {
		return fmt.Errorf("load message: %w", err)
	}
	d.CustomNote, d.SubjectOverride = note.String, subject.String
	d.AcceptanceMessageHTML = noteHTML.String
	tok, err := h.bookingSvc.IssueManageToken(ctx, b.ID)
	if err != nil {
		return err
	}
	d.ManageURL = strings.TrimRight(d.BaseURL, "/") + "/manage/" + tok
	d.CalendarEventTitle, d.CalendarEventURL = invite.Title, invite.EventURL
	d.AcceptInInvite = invite.Response != ""
	d.CancelsUnlessAccepted = warn
	return mailer.SendAcceptanceNudge(ctx, h.mailer, d)
}

func (host hostDisplay) emailHost(baseURL string) mailer.BookingHost {
	return mailer.BookingHost{Name: host.Name, AvatarURL: branding.AbsoluteAssetURL(host.AvatarURL, baseURL)}
}

func (h *Handler) acceptanceFinal(ctx context.Context, b *booking.Booking, a acceptanceBooker, s acceptanceSettings, job acceptanceJob, answer string) error {
	if answer == "" || !acceptanceCancellable(b, s, time.Now()) {
		return nil
	}
	if !job.Warned && answer != calendar.GuestDeclined {
		return nil
	}
	// The stored reason is read by hosts; the booker's email gets it in their own language.
	const reasonKey = "acceptance_cancel_reason"
	cancelled, err := h.bookingSvc.CancelUnaccepted(ctx, b.ID, b.HostID, b.StartAt, h.operatorLocale(ctx).T(reasonKey))
	if err != nil {
		return err
	}
	if !cancelled {
		current, err := h.pendingAcceptanceBooking(ctx, job, time.Now())
		if err != nil || current == nil {
			return err
		}
		if current.HostID != job.HostID {
			return h.startAcceptanceChecks(ctx, current)
		}
		return nil
	}
	h.logger.InfoContext(ctx, "acceptance: booking cancelled, invite not accepted", "booking_id", b.ID)
	b, err = h.bookingSvc.Get(ctx, b.ID)
	if err != nil {
		return err
	}
	h.cancelSideEffectsWithReason(*b, i18n.Get(a.locale).T(reasonKey))
	return nil
}

// Manage-page states for the "Yes, I'll be there" button.
const (
	acceptPending  = "pending"
	acceptAccepted = "accepted"
)

// manageAcceptState decides what the manage page shows: nothing unless the event type asks
// for acceptance and the booking is still ahead.
func (h *Handler) manageAcceptState(ctx context.Context, b *booking.Booking) string {
	if b.Status != "confirmed" || !time.Now().Before(b.StartAt) {
		return ""
	}
	s, err := h.loadAcceptanceSettings(ctx, b.EventTypeID)
	if err != nil || !s.Enabled {
		return ""
	}
	a, err := h.loadAcceptanceBooker(ctx, b.ID)
	if err != nil {
		return ""
	}
	if a.rsvp == calendar.GuestAccepted {
		return acceptAccepted
	}
	return acceptPending
}

// AcceptByToken handles POST /manage/{token}/accept: the booker says they are coming, for
// anyone whose mail or calendar app has no working Accept. It is a POST behind a button, not
// a link that confirms when opened, because mail scanners open every link.
func (h *Handler) AcceptByToken(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	b, err := h.bookingSvc.ValidateManageToken(ctx, r.PathValue("token"))
	if errors.Is(err, booking.ErrTokenNotFound) {
		h.writeError(w, http.StatusNotFound, "manage link not found or expired")
		return
	}
	if err != nil {
		h.logger.ErrorContext(ctx, "accept by token: validate", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if !time.Now().Before(b.StartAt) {
		h.writeError(w, http.StatusGone, "this booking has already started")
		return
	}
	// One statement checks and records, so it cannot interleave with an automatic cancel.
	res, err := h.db.ExecContext(ctx, `
		UPDATE booking_attendees SET rsvp_status = 'accepted', rsvp_at = ?
		WHERE booking_id = ? AND is_organizer = 1 AND rsvp_status != 'accepted'
		  AND EXISTS (SELECT 1 FROM bookings WHERE id = ? AND status = 'confirmed')`,
		time.Now().UTC().Format(time.RFC3339), b.ID, b.ID)
	if err != nil {
		h.logger.ErrorContext(ctx, "accept by token: record", "error", err, "booking_id", b.ID)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	changed, _ := res.RowsAffected()
	if changed == 0 {
		if b, err = h.bookingSvc.Get(ctx, b.ID); err != nil || b.Status != "confirmed" {
			h.writeError(w, http.StatusConflict, "this booking has been cancelled")
			return
		}
	}
	h.writeJSON(w, http.StatusOK, map[string]string{"rsvp_status": calendar.GuestAccepted})
	if changed > 0 {
		h.enqueueRSVPWebhook(context.WithoutCancel(ctx), b.ID, calendar.GuestAccepted)
	}
}
