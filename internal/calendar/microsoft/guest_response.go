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

// GuestInvite implements calendar.GuestInviteReader by reading the existing event and its
// attendee list. Graph's webLink points to the host's mailbox item, so it is not sent to guests.
// calendarID is unused for the same reason as in UpdateEvent.
func (c *Client) GuestInvite(ctx context.Context, userID, calendarID, eventID, guestEmail string) (calendar.GuestInvite, error) {
	hc, err := c.httpClient(ctx, userID, -1, 1)
	if err != nil || hc == nil {
		return calendar.GuestInvite{}, err
	}
	apiURL := c.apiBase + "/me/events/" + url.PathEscape(eventID) + "?$select=attendees,isCancelled,subject"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return calendar.GuestInvite{}, fmt.Errorf("microsoft: guest invite request: %w", err)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return calendar.GuestInvite{}, fmt.Errorf("microsoft: guest invite call: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return calendar.GuestInvite{}, nil
	default:
		return calendar.GuestInvite{}, fmt.Errorf("microsoft: guest invite status %d: %s", resp.StatusCode, graphErrBody(resp))
	}

	var ev struct {
		IsCancelled bool   `json:"isCancelled"`
		Subject     string `json:"subject"`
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
		return calendar.GuestInvite{}, fmt.Errorf("microsoft: guest invite decode: %w", err)
	}
	if ev.IsCancelled {
		return calendar.GuestInvite{}, nil
	}
	for _, a := range ev.Attendees {
		if !strings.EqualFold(a.EmailAddress.Address, guestEmail) {
			continue
		}
		invite := calendar.GuestInvite{Title: ev.Subject}
		switch a.Status.Response {
		case "accepted":
			invite.Response = calendar.GuestAccepted
		case "declined":
			invite.Response = calendar.GuestDeclined
		case "tentativelyAccepted":
			invite.Response = calendar.GuestTentative
		case "none", "notResponded":
			invite.Response = calendar.GuestNeedsAction
		}
		return invite, nil
	}
	return calendar.GuestInvite{}, nil
}
