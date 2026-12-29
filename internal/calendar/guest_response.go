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

// GuestResponder is implemented by a provider that can say how a guest answered the invite
// for an event it holds. Google and Microsoft do. CalDAV does not: it sends no invites, so
// its copy of the event never learns the guest's answer.
type GuestResponder interface {
	// GuestResponse returns one of the Guest* values, or "" when the event holds no answer
	// for that guest to read: the event is gone, or the guest is not on it. An error means
	// the provider could not be asked, which says nothing about the guest.
	GuestResponse(ctx context.Context, userID, calendarID, eventID, guestEmail string) (string, error)
}

// GuestResponse reports how guestEmail answered the invite for an event. calendarID and
// provider are the ones recorded at creation, as for UpdateEvent. "" with a nil error means
// the answer is not knowable from here. Callers must never read that as "not accepted".
func (s *Service) GuestResponse(ctx context.Context, userID, calendarID, eventID, provider, guestEmail string) (string, error) {
	if eventID == "" || guestEmail == "" {
		return "", nil
	}
	if r, ok := s.providerForEvent(ctx, userID, eventID, provider).(GuestResponder); ok {
		return r.GuestResponse(ctx, userID, calendarID, eventID, guestEmail)
	}
	return "", nil
}
