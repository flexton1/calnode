package microsoft

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGuestResponse(t *testing.T) {
	attendee := func(email, response string) string {
		return `{"isCancelled":false,"attendees":[{"status":{"response":"` + response + `"},"emailAddress":{"address":"` + email + `"}}]}`
	}
	for name, tc := range map[string]struct {
		code       int
		body, want string
		wantErr    bool
	}{
		"accepted":         {200, attendee("Guest@booker.example", "accepted"), "accepted", false},
		"declined":         {200, attendee("guest@booker.example", "declined"), "declined", false},
		"maybe":            {200, attendee("guest@booker.example", "tentativelyAccepted"), "tentative", false},
		"none":             {200, attendee("guest@booker.example", "none"), "needs-action", false},
		"not responded":    {200, attendee("guest@booker.example", "notResponded"), "needs-action", false},
		"guest not on it":  {200, attendee("other@booker.example", "none"), "", false},
		"event cancelled":  {200, `{"isCancelled":true}`, "", false},
		"event not found":  {404, `{}`, "", false},
		"provider failure": {503, `{}`, "", true},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/me/events/evt-1" || r.URL.Query().Get("$select") != "attendees,isCancelled" {
					t.Errorf("asked %s", r.URL)
				}
				w.WriteHeader(tc.code)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c := newTestClient(t)
			c.apiBase = srv.URL
			connect(t, c, "user-1")
			got, err := c.GuestResponse(context.Background(), "user-1", "", "evt-1", "guest@booker.example")
			if got != tc.want || (err != nil) != tc.wantErr {
				t.Errorf("got %q, %v; want %q, error %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}
