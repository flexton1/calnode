package gcal

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/calnode/calnode/internal/calendar"
)

// GuestInvite implements calendar.GuestInviteReader by reading the existing event and its
// attendee list together.
func (c *Client) GuestInvite(ctx context.Context, userID, calendarID, eventID, guestEmail string) (calendar.GuestInvite, error) {
	hc, calID, err := c.DestinationClient(ctx, userID)
	if err != nil || hc == nil {
		return calendar.GuestInvite{}, err
	}
	if calendarID != "" {
		calID = calendarID // where the event was written, as for UpdateEvent
	}
	apiURL := c.apiBase + "/calendars/" + url.PathEscape(calID) + "/events/" + url.PathEscape(eventID) +
		"?fields=status,summary,htmlLink,attendees(email,responseStatus)"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return calendar.GuestInvite{}, fmt.Errorf("gcal: guest invite request: %w", err)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return calendar.GuestInvite{}, fmt.Errorf("gcal: guest invite call: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusGone:
		return calendar.GuestInvite{}, nil
	default:
		return calendar.GuestInvite{}, fmt.Errorf("gcal: guest invite status %d", resp.StatusCode)
	}

	var ev struct {
		Status    string `json:"status"`
		Summary   string `json:"summary"`
		HTMLLink  string `json:"htmlLink"`
		Attendees []struct {
			Email          string `json:"email"`
			ResponseStatus string `json:"responseStatus"`
		} `json:"attendees"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&ev); err != nil {
		return calendar.GuestInvite{}, fmt.Errorf("gcal: guest invite decode: %w", err)
	}
	if ev.Status == "cancelled" { // Google still serves a deleted event, marked cancelled
		return calendar.GuestInvite{}, nil
	}
	for _, a := range ev.Attendees {
		if !strings.EqualFold(a.Email, guestEmail) {
			continue
		}
		invite := calendar.GuestInvite{Title: ev.Summary, EventURL: calendarWebURL(ev.HTMLLink)}
		switch a.ResponseStatus {
		case "accepted":
			invite.Response = calendar.GuestAccepted
		case "declined":
			invite.Response = calendar.GuestDeclined
		case "tentative":
			invite.Response = calendar.GuestTentative
		case "needsAction":
			invite.Response = calendar.GuestNeedsAction
		}
		return invite, nil
	}
	return calendar.GuestInvite{}, nil
}

// calendarWebURL keeps the provider's exact event link when it points to Google Calendar.
func calendarWebURL(raw string) string {
	link, err := url.Parse(raw)
	if err != nil || link.Scheme != "https" || link.User != nil || !strings.HasPrefix(path.Clean(link.Path), "/calendar/") {
		return ""
	}
	switch strings.ToLower(link.Host) {
	case "calendar.google.com", "www.google.com":
		return raw
	default:
		return ""
	}
}
