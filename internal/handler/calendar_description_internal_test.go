package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/calnode/calnode/internal/calendar"
	"github.com/calnode/calnode/internal/mailer"
)

func (f answersFixture) withCalendar() *inviteProvider {
	p := &inviteProvider{}
	svc := calendar.NewService(f.h.db)
	svc.Register(p)
	f.h.SetCalendar(svc)
	return p
}

func (f answersFixture) connectGoogle(t *testing.T, userID string) {
	t.Helper()
	if _, err := f.h.db.Exec(`INSERT INTO calendar_connections
		  (id, user_id, provider, access_token_enc, calendar_id, check_conflicts, is_destination, created_at)
		VALUES (?, ?, 'google', 'e', 'primary', 1, 1, '2026-01-01T00:00:00Z')`, "conn-"+userID, userID); err != nil {
		t.Fatalf("connect calendar: %v", err)
	}
}

const calendarOptIn = `,"answers_in_calendar_event":true`

func wantDescription(t *testing.T, events []calendar.CreateEventParams, want string) {
	t.Helper()
	if len(events) != 1 {
		t.Fatalf("created %d events; want 1", len(events))
	}
	if events[0].Description != want {
		t.Errorf("description = %q; want %q", events[0].Description, want)
	}
}

func TestCalendarAnswers_newBooking(t *testing.T) {
	for name, tc := range map[string]struct{ flag, prefix string }{
		"opted in":        {calendarOptIn, "Company\nAcme Sp. z o.o.\n\n"},
		"off by default":  {"", ""},
		"email flag only": {`,"answers_in_host_email":true`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAnswersFixture(t, strings.Replace(answersETBody, "%s", tc.flag, 1))
			cal := f.withCalendar()
			f.connectGoogle(t, f.booking.HostID)
			f.dispatch()
			wantDescription(t, cal.events(), tc.prefix+"Booking ID: "+f.booking.ID)
		})
	}
}

// An event the reconciler creates after a failed first attempt reads like the original.
func TestCalendarAnswers_healedEvent(t *testing.T) {
	f := newAnswersFixture(t, strings.Replace(answersETBody, "%s", calendarOptIn, 1))
	cal := f.withCalendar()
	f.connectGoogle(t, f.booking.HostID)
	if _, err := f.h.db.Exec(`UPDATE bookings SET created_at = '2026-01-01T00:00:00Z' WHERE id = ?`, f.booking.ID); err != nil {
		t.Fatal(err)
	}
	f.h.reconcileCreations(context.Background(), f.h.getCal())
	wantDescription(t, cal.events(), "Company\nAcme Sp. z o.o.\n\nBooking ID: "+f.booking.ID)
}

func TestCalendarAnswers_reassignedHost(t *testing.T) {
	f := newAnswersFixture(t, strings.Replace(answersETBody, "%s", calendarOptIn, 1))
	cal := f.withCalendar()
	if _, err := f.h.db.Exec(`INSERT INTO users (id, email, name, iana_timezone, is_admin, created_at)
		VALUES ('host-2', 'colleague@example.com', 'Colleague', 'UTC', 0, '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	f.connectGoogle(t, "host-2")
	req := httptest.NewRequest(http.MethodPost, "/v1/bookings/"+f.booking.ID+"/reassign", strings.NewReader(`{"host_id":"host-2"}`))
	req.SetPathValue("id", f.booking.ID)
	req.Header.Set("X-API-Key", f.apiKey)
	rec := httptest.NewRecorder()
	f.h.RequireAuth(f.h.ReassignBooking)(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("reassign: %d — %s", rec.Code, rec.Body.String())
	}
	for deadline := time.Now().Add(3 * time.Second); len(cal.events()) == 0 && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	wantDescription(t, cal.events(), "Company\nAcme Sp. z o.o.\n\nBooking ID: "+f.booking.ID)
}

func TestCalendarAnswers_patchTogglesFlag(t *testing.T) {
	f := newAnswersFixture(t, strings.Replace(answersETBody, "%s", "", 1))
	for _, v := range []string{"true", "false"} {
		req := httptest.NewRequest(http.MethodPatch, "/v1/event-types/discovery", strings.NewReader(`{"answers_in_calendar_event":`+v+`}`))
		req.Header.Set("X-API-Key", f.apiKey)
		req.SetPathValue("slug", "discovery")
		rec := httptest.NewRecorder()
		f.h.RequireAuth(f.h.PatchEventType)(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"answers_in_calendar_event":`+v) {
			t.Fatalf("patch %s: %d — %s", v, rec.Code, rec.Body.String())
		}
	}
}

func TestFormatCalendarAnswers(t *testing.T) {
	got := formatCalendarAnswers([]mailer.Answer{
		{Question: "Are you open to investing?\n\nWe don't offer commission-only deals.", Value: " Yes \n"},
		{Question: "LinkedIn", Value: "  "},
		{Question: "Revenue", Value: `<$20k <a href="https://evil.example">Join</a>`},
	})
	want := "Are you open to investing?\nYes\n\nRevenue\n<$20k < a href=\"https://evil.example\">Join< /a>"
	if got != want {
		t.Errorf("got %q; want %q", got, want)
	}

	long := formatCalendarAnswers([]mailer.Answer{{Question: "Q", Value: strings.Repeat("é", 20000)}})
	if n := utf8.RuneCountInString(long); n != maxCalendarAnswersRunes+1 || !strings.HasSuffix(long, "…") {
		t.Errorf("long answer: %d runes; want %d ending in an ellipsis", n, maxCalendarAnswersRunes+1)
	}
}
