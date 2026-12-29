package gcal

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGuestResponse(t *testing.T) {
	const guest = "Guest@Booker.example"
	attendee := func(email, status string) string {
		return `{"status":"confirmed","attendees":[{"email":"host@x.example","responseStatus":"accepted"},{"email":"` + email + `","responseStatus":"` + status + `"}]}`
	}
	for name, tc := range map[string]struct {
		code       int
		body, want string
		wantErr    bool
	}{
		"accepted":          {200, attendee("guest@booker.example", "accepted"), "accepted", false},
		"declined":          {200, attendee("guest@booker.example", "declined"), "declined", false},
		"maybe":             {200, attendee("guest@booker.example", "tentative"), "tentative", false},
		"no answer yet":     {200, attendee("guest@booker.example", "needsAction"), "needs-action", false},
		"guest not on it":   {200, attendee("other@booker.example", "needsAction"), "", false},
		"no attendees":      {200, `{"status":"confirmed"}`, "", false},
		"event deleted":     {200, `{"status":"cancelled","attendees":[{"email":"guest@booker.example","responseStatus":"needsAction"}]}`, "", false},
		"event not found":   {404, `{}`, "", false},
		"provider failure":  {500, `{}`, "", true},
		"permission denied": {403, `{}`, "", true},
	} {
		t.Run(name, func(t *testing.T) {
			var path string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path = r.Method + " " + r.URL.Path
				w.WriteHeader(tc.code)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c := newTestClient(t)
			c.apiBase = srv.URL
			saveDestinationConnection(t, c, "user-1", "primary")
			got, err := c.GuestResponse(context.Background(), "user-1", "team-cal", "evt-1", guest)
			if got != tc.want || (err != nil) != tc.wantErr {
				t.Errorf("got %q, %v; want %q, error %v", got, err, tc.want, tc.wantErr)
			}
			if path != "GET /calendars/team-cal/events/evt-1" {
				t.Errorf("asked %s; want the calendar the event was written to", path)
			}
		})
	}
}
