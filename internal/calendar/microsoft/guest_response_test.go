package microsoft

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/calnode/calnode/internal/calendar"
)

func TestGuestInvite(t *testing.T) {
	const eventTitle = "Intro call with Jordan"
	attendee := func(email, response string) string {
		return `{"isCancelled":false,"subject":"` + eventTitle + `","webLink":"https://outlook.office365.com/calendar/item/host-item","attendees":[{"status":{"response":"` + response + `"},"emailAddress":{"address":"` + email + `"}}]}`
	}
	invite := func(response string) calendar.GuestInvite {
		return calendar.GuestInvite{Response: response, Title: eventTitle}
	}
	for name, tc := range map[string]struct {
		code    int
		body    string
		want    calendar.GuestInvite
		wantErr bool
	}{
		"accepted":         {200, attendee("Guest@booker.example", "accepted"), invite(calendar.GuestAccepted), false},
		"declined":         {200, attendee("guest@booker.example", "declined"), invite(calendar.GuestDeclined), false},
		"maybe":            {200, attendee("guest@booker.example", "tentativelyAccepted"), invite(calendar.GuestTentative), false},
		"none":             {200, attendee("guest@booker.example", "none"), invite(calendar.GuestNeedsAction), false},
		"not responded":    {200, attendee("guest@booker.example", "notResponded"), invite(calendar.GuestNeedsAction), false},
		"guest not on it":  {200, attendee("other@booker.example", "none"), calendar.GuestInvite{}, false},
		"event cancelled":  {200, `{"isCancelled":true}`, calendar.GuestInvite{}, false},
		"event not found":  {404, `{}`, calendar.GuestInvite{}, false},
		"provider failure": {503, `{}`, calendar.GuestInvite{}, true},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/me/events/evt-1" || r.URL.Query().Get("$select") != "attendees,isCancelled,subject" {
					t.Errorf("asked %s", r.URL)
				}
				w.WriteHeader(tc.code)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c := newTestClient(t)
			c.apiBase = srv.URL
			connect(t, c, "user-1")
			got, err := c.GuestInvite(context.Background(), "user-1", "", "evt-1", "guest@booker.example")
			if got != tc.want || (err != nil) != tc.wantErr {
				t.Errorf("got %+v, %v; want %+v, error %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}
