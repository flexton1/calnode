package microsoft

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
// calendarID is unused for the same reason as in UpdateEvent.
func (c *Client) GuestResponse(ctx context.Context, userID, calendarID, eventID, guestEmail string) (string, error) {
	hc, err := c.httpClient(ctx, userID, -1, 1)
	if err != nil || hc == nil {
		return "", err
	}
	apiURL := c.apiBase + "/me/events/" + url.PathEscape(eventID) + "?$select=attendees,isCancelled"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return "", fmt.Errorf("microsoft: guest response request: %w", err)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("microsoft: guest response call: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return "", nil
	default:
		return "", fmt.Errorf("microsoft: guest response status %d: %s", resp.StatusCode, graphErrBody(resp))
	}

	var ev struct {
		IsCancelled bool `json:"isCancelled"`
		Attendees   []struct {
			Status struct {
				Response string `json:"response"`
			} `json:"status"`
			EmailAddress struct {
				Address string `json:"address"`
			} `json:"emailAddress"`
		} `json:"attendees"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&ev); err != nil {
		return "", fmt.Errorf("microsoft: guest response decode: %w", err)
	}
	if ev.IsCancelled {
		return "", nil
	}
	for _, a := range ev.Attendees {
		if !strings.EqualFold(a.EmailAddress.Address, guestEmail) {
			continue
		}
		switch a.Status.Response {
		case "accepted":
			return calendar.GuestAccepted, nil
		case "declined":
			return calendar.GuestDeclined, nil
		case "tentativelyAccepted":
			return calendar.GuestTentative, nil
		case "none", "notResponded":
			return calendar.GuestNeedsAction, nil
		}
	}
	return "", nil
}
