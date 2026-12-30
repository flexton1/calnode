package calendar

import "context"

// A guest's answer to a calendar invite, in the lower-case iCalendar PARTSTAT values that
// booking_attendees.rsvp_status stores.
const (
	GuestNeedsAction = "needs-action"
	GuestAccepted    = "accepted"
	GuestDeclined    = "declined"
	GuestTentative   = "tentative"
)

// GuestInvite is the provider's view of a calendar invitation for one guest.
type GuestInvite struct {
	Response string // one of the Guest* values, or empty if unknown
	Title    string // exact event title, when available
	EventURL string // provider web link to the existing event, when suitable for a guest
}

// GuestInviteReader is implemented by providers that send guests invitations and can read
// their replies. CalDAV sends no invitations and never learns the guest's answer.
type GuestInviteReader interface {
	GuestInvite(ctx context.Context, userID, calendarID, eventID, guestEmail string) (GuestInvite, error)
}

// GuestInvite looks up the invitation using the calendar and provider recorded when the
// event was created. An empty response with a nil error means the guest's answer is unknown.
func (s *Service) GuestInvite(ctx context.Context, userID, calendarID, eventID, provider, guestEmail string) (GuestInvite, error) {
	if eventID == "" || guestEmail == "" {
		return GuestInvite{}, nil
	}
	if r, ok := s.providerForEvent(ctx, userID, eventID, provider).(GuestInviteReader); ok {
		return r.GuestInvite(ctx, userID, calendarID, eventID, guestEmail)
	}
	return GuestInvite{}, nil
}
