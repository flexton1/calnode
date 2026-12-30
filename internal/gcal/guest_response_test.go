package gcal

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/calnode/calnode/internal/calendar"
)

func TestGuestInvite(t *testing.T) {
	const guest = "Guest@Booker.example"
	const eventTitle = "Discovery call with Amina"
	const eventURL = "https://www.google.com/calendar/event?eid=evt-1"
	attendee := func(email, status, link string) string {
		return `{"status":"confirmed","summary":"` + eventTitle + `","htmlLink":"` + link + `","attendees":[{"email":"host@x.example","responseStatus":"accepted"},{"email":"` + email + `","responseStatus":"` + status + `"}]}`
	}
	invite := func(response string) calendar.GuestInvite {
		return calendar.GuestInvite{Response: response, Title: eventTitle, EventURL: eventURL}
	}
	for name, tc := range map[string]struct {
		code    int
		body    string
		want    calendar.GuestInvite
		wantErr bool
	}{
		"accepted":          {200, attendee(guest, "accepted", eventURL), invite(calendar.GuestAccepted), false},
		"declined":          {200, attendee(guest, "declined", eventURL), invite(calendar.GuestDeclined), false},
		"maybe":             {200, attendee(guest, "tentative", eventURL), invite(calendar.GuestTentative), false},
		"no answer yet":     {200, attendee("guest@booker.example", "needsAction", eventURL), invite(calendar.GuestNeedsAction), false},
		"unknown answer":    {200, attendee(guest, "unknown", eventURL), invite(""), false},
		"relative link":     {200, attendee(guest, "needsAction", "/calendar/event?eid=evt-1"), calendar.GuestInvite{Response: calendar.GuestNeedsAction, Title: eventTitle}, false},
		"guest not on it":   {200, attendee("other@booker.example", "needsAction", eventURL), calendar.GuestInvite{}, false},
		"no attendees":      {200, `{"status":"confirmed"}`, calendar.GuestInvite{}, false},
		"event deleted":     {200, `{"status":"cancelled","attendees":[{"email":"guest@booker.example","responseStatus":"needsAction"}]}`, calendar.GuestInvite{}, false},
		"event not found":   {404, `{}`, calendar.GuestInvite{}, false},
		"provider failure":  {500, `{}`, calendar.GuestInvite{}, true},
		"permission denied": {403, `{}`, calendar.GuestInvite{}, true},
	} {
		t.Run(name, func(t *testing.T) {
			var path string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path = r.Method + " " + r.URL.Path
				if got := r.URL.Query().Get("fields"); got != "status,summary,htmlLink,attendees(email,responseStatus)" {
					t.Errorf("fields = %q", got)
				}
				w.WriteHeader(tc.code)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c := newTestClient(t)
			c.apiBase = srv.URL
			saveDestinationConnection(t, c, "user-1", "primary")
			got, err := c.GuestInvite(context.Background(), "user-1", "team-cal", "evt-1", guest)
			if got != tc.want || (err != nil) != tc.wantErr {
				t.Errorf("got %+v, %v; want %+v, error %v", got, err, tc.want, tc.wantErr)
			}
			if path != "GET /calendars/team-cal/events/evt-1" {
				t.Errorf("asked %s; want the calendar the event was written to", path)
			}
		})
	}
}

func TestCalendarWebURL(t *testing.T) {
	for _, raw := range []string{
		"https://www.google.com/calendar/event?eid=evt-1",
		"https://calendar.google.com/calendar/u/0/r/eventedit/evt-1",
	} {
		if got := calendarWebURL(raw); got != raw {
			t.Errorf("calendarWebURL(%q) = %q, want the original URL", raw, got)
		}
	}
	for _, raw := range []string{
		"http://calendar.google.com/calendar/event?eid=evt-1",
		"https://calendar.google.com.example.com/calendar/event?eid=evt-1",
		"https://example.com@calendar.google.com/calendar/event?eid=evt-1",
		"https://www.google.com/calendar/../url",
		"https://calendar.google.com/calendar/%zz",
		"//calendar.google.com/calendar/event?eid=evt-1",
	} {
		if got := calendarWebURL(raw); got != "" {
			t.Errorf("calendarWebURL(%q) = %q, want no URL", raw, got)
		}
	}
}
