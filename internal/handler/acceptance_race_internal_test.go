package handler

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/calnode/calnode/internal/booking"
	"github.com/calnode/calnode/internal/calendar"
)

func TestAcceptance_confirmedDuringCalendarLookupSkipsNudge(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	f.guest.answer = calendar.GuestTentative
	f.guest.onAsk = func() {
		if rec := f.accept(f.token()); rec.Code != http.StatusOK {
			t.Fatalf("confirm: %d — %s", rec.Code, rec.Body.String())
		}
	}

	f.step()
	f.wantBookerMail(0)
	f.wantStatus("confirmed")
	f.wantEnded()
	if got := f.rsvpStatus(t, f.bookingID); got != calendar.GuestAccepted {
		t.Fatalf("RSVP = %q, want %q", got, calendar.GuestAccepted)
	}
}

func TestAcceptance_positiveCalendarReplyWinsOverStoredNonAcceptance(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	f.guest.answer = calendar.GuestAccepted
	f.guest.onAsk = func() {
		if _, err := f.h.db.Exec(`UPDATE booking_attendees SET rsvp_status = 'tentative'
			WHERE booking_id = ? AND is_organizer = 1`, f.bookingID); err != nil {
			t.Fatal(err)
		}
	}

	f.step()
	f.wantBookerMail(0)
	f.wantEnded()
	if got := f.rsvpStatus(t, f.bookingID); got != calendar.GuestAccepted {
		t.Fatalf("RSVP = %q, want %q", got, calendar.GuestAccepted)
	}
}

func TestAcceptance_reassignedDuringCalendarLookupRestartsChain(t *testing.T) {
	for _, tt := range []struct {
		name       string
		priorSteps int
	}{
		{name: "nudge"},
		{name: "final check", priorSteps: 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
			for range tt.priorSteps {
				f.step()
			}
			f.guest.answer = calendar.GuestTentative
			f.guest.onAsk = func() {
				reassignAcceptanceHost(t, f)
			}

			f.step()
			f.wantStatus("confirmed")
			f.wantBookerMail(tt.priorSteps)
			f.wantNext(0, 30*time.Minute)
			if job, _, _ := f.next(); job.HostID != "replacement-host" {
				t.Fatalf("restarted job host = %q, want replacement-host", job.HostID)
			}
			if got := f.rsvpStatus(t, f.bookingID); got != calendar.GuestNeedsAction {
				t.Fatalf("RSVP = %q, want %q for the new invite", got, calendar.GuestNeedsAction)
			}
		})
	}
}

func TestAcceptance_rescheduledDuringCalendarLookupSkipsOldNudge(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	ctx := context.Background()
	old, err := f.h.bookingSvc.Get(ctx, f.bookingID)
	if err != nil {
		t.Fatal(err)
	}
	start := old.StartAt.Add(24 * time.Hour)
	f.guest.answer = calendar.GuestTentative
	f.guest.onAsk = func() {
		moved, err := f.h.bookingSvc.Reschedule(ctx, old.ID, start, old.EndAt.Add(24*time.Hour), "")
		if err != nil {
			t.Fatal(err)
		}
		if err := f.h.restartAcceptanceChecks(ctx, moved); err != nil {
			t.Fatal(err)
		}
	}

	f.step()
	f.wantBookerMail(0)
	f.wantNext(0, 30*time.Minute)
	if job, _, _ := f.next(); job.StartAt != start.UTC().Format(time.RFC3339) {
		t.Fatalf("restarted job start = %q, want %s", job.StartAt, start)
	}
	if got := f.rsvpStatus(t, f.bookingID); got != calendar.GuestNeedsAction {
		t.Fatalf("RSVP = %q, want %q for the new time", got, calendar.GuestNeedsAction)
	}
}

func TestAcceptance_cancelUnacceptedChecksHost(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	ctx := context.Background()
	old, err := f.h.bookingSvc.Get(ctx, f.bookingID)
	if err != nil {
		t.Fatal(err)
	}
	reassignAcceptanceHost(t, f)

	cancelled, err := f.h.bookingSvc.CancelUnaccepted(ctx, old.ID, old.HostID, old.StartAt, "Test reason")
	if err != nil || cancelled {
		t.Fatalf("cancel with old host = (%t, %v), want (false, nil)", cancelled, err)
	}
	f.wantStatus("confirmed")
}

func TestAcceptance_cancelSwitchedOffDuringCalendarLookup(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	f.step()
	f.step()
	f.guest.onAsk = func() {
		f.patch(`{"acceptance_cancel_after_minutes":0}`, http.StatusOK)
	}

	f.step()
	f.wantStatus("confirmed")
	f.wantBookerMail(2)
	f.wantEnded()
}

func TestAcceptance_cancelUnacceptedChecksPayment(t *testing.T) {
	f := newAcceptanceFixture(t, booking.InviteByCalendar, acceptanceOn)
	ctx := context.Background()
	old, err := f.h.bookingSvc.Get(ctx, f.bookingID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.h.db.Exec(`UPDATE bookings SET payment_status = 'paid' WHERE id = ?`, old.ID); err != nil {
		t.Fatal(err)
	}

	cancelled, err := f.h.bookingSvc.CancelUnaccepted(ctx, old.ID, old.HostID, old.StartAt, "Test reason")
	if err != nil || cancelled {
		t.Fatalf("cancel paid booking = (%t, %v), want (false, nil)", cancelled, err)
	}
	f.wantStatus("confirmed")
}

func reassignAcceptanceHost(t *testing.T, f *acceptanceFixture) {
	t.Helper()
	if _, err := f.h.db.Exec(`INSERT INTO users (id, email, name, iana_timezone, is_admin, created_at)
		VALUES ('replacement-host', 'replacement@host.example', 'Replacement Host', 'UTC', 0, '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, changed, err := f.h.bookingSvc.ReassignHost(context.Background(), f.bookingID, "replacement-host"); err != nil || !changed {
		t.Fatalf("reassign changed = %t, error = %v", changed, err)
	}
}
