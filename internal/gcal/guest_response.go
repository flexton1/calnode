package gcal

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/calnode/calnode/internal/calendar"
)

// GuestResponse implements calendar.GuestResponder by reading the event's attendee list.
func (c *Client) GuestResponse(ctx context.Context, userID, calendarID, eventID, guestEmail string) (string, error) {
	hc, calID, err := c.DestinationClient(ctx, userID)
	if err != nil || hc == nil {
		return "", err
	}
	if calendarID != "" {
		calID = calendarID // where the event was written, as for UpdateEvent
	}
	apiURL := c.apiBase + "/calendars/" + url.PathEscape(calID) + "/events/" + url.PathEscape(eventID) +
		"?fields=status,attendees(email,responseStatus)"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return "", fmt.Errorf("gcal: guest response request: %w", err)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("gcal: guest response call: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusGone:
		return "", nil
	default:
		return "", fmt.Errorf("gcal: guest response status %d", resp.StatusCode)
	}

	var ev struct {
		Status    string `json:"status"`
		Attendees []struct {
			Email          string `json:"email"`
			ResponseStatus string `json:"responseStatus"`
		} `json:"attendees"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&ev); err != nil {
		return "", fmt.Errorf("gcal: guest response decode: %w", err)
	}
	if ev.Status == "cancelled" { // Google still serves a deleted event, marked cancelled
		return "", nil
	}
	for _, a := range ev.Attendees {
		if !strings.EqualFold(a.Email, guestEmail) {
			continue
		}
		switch a.ResponseStatus {
		case "accepted":
			return calendar.GuestAccepted, nil
		case "declined":
			return calendar.GuestDeclined, nil
		case "tentative":
			return calendar.GuestTentative, nil
		case "needsAction":
			return calendar.GuestNeedsAction, nil
		}
	}
	return "", nil
}
