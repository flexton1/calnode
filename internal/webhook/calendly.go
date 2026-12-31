package webhook

import (
	"net/url"
	"strings"
)

const (
	FormatCalnode       = "calnode"
	FormatCalendly      = "calendly"
	EventBookingCreated = "booking.created"
	EventInviteeCreated = "invitee.created"
	// EventBookingAnswered fires when an attendee answers the intake questions after booking.
	EventBookingAnswered = "booking.answered"
)

// These types describe the invitee.created body, including the nullable fields
// in the Calendly trigger's sample. Resource identifiers use the CalNode origin.
type calendlyEnvelope struct {
	CreatedAt string          `json:"created_at"`
	CreatedBy string          `json:"created_by"`
	Event     string          `json:"event"`
	Payload   calendlyInvitee `json:"payload"`
}

type calendlyInvitee struct {
	CancelURL             *string                `json:"cancel_url"`
	CreatedAt             string                 `json:"created_at"`
	Email                 string                 `json:"email"`
	Event                 string                 `json:"event"`
	FirstName             *string                `json:"first_name"`
	InviteeScheduledBy    *string                `json:"invitee_scheduled_by"`
	LastName              *string                `json:"last_name"`
	Name                  string                 `json:"name"`
	NewInvitee            *string                `json:"new_invitee"`
	NoShow                any                    `json:"no_show"`
	OldInvitee            *string                `json:"old_invitee"`
	Payment               any                    `json:"payment"`
	QuestionsAndAnswers   []calendlyAnswer       `json:"questions_and_answers"`
	Reconfirmation        any                    `json:"reconfirmation"`
	RescheduleURL         *string                `json:"reschedule_url"`
	Rescheduled           bool                   `json:"rescheduled"`
	RoutingFormSubmission *string                `json:"routing_form_submission"`
	ScheduledEvent        calendlyScheduledEvent `json:"scheduled_event"`
	SchedulingMethod      *string                `json:"scheduling_method"`
	Status                string                 `json:"status"`
	TextReminderNumber    *string                `json:"text_reminder_number"`
	Timezone              string                 `json:"timezone"`
	Tracking              calendlyTracking       `json:"tracking"`
	UpdatedAt             string                 `json:"updated_at"`
	URI                   string                 `json:"uri"`
}

type calendlyScheduledEvent struct {
	CreatedAt         string                    `json:"created_at"`
	EndTime           string                    `json:"end_time"`
	EventGuests       []calendlyGuest           `json:"event_guests"`
	EventMemberships  []calendlyEventMembership `json:"event_memberships"`
	EventType         string                    `json:"event_type"`
	InviteesCounter   calendlyInviteesCounter   `json:"invitees_counter"`
	Location          *calendlyLocation         `json:"location"`
	MeetingNotesHTML  *string                   `json:"meeting_notes_html"`
	MeetingNotesPlain *string                   `json:"meeting_notes_plain"`
	Name              string                    `json:"name"`
	StartTime         string                    `json:"start_time"`
	Status            string                    `json:"status"`
	UpdatedAt         string                    `json:"updated_at"`
	URI               string                    `json:"uri"`
}

type calendlyAnswer struct {
	Answer   string `json:"answer"`
	Position int    `json:"position"`
	Question string `json:"question"`
}

type calendlyGuest struct {
	CreatedAt string `json:"created_at"`
	Email     string `json:"email"`
	UpdatedAt string `json:"updated_at"`
}

type calendlyEventMembership struct {
	User      string `json:"user"`
	UserEmail string `json:"user_email"`
	UserName  string `json:"user_name"`
}

type calendlyInviteesCounter struct {
	Total  int `json:"total"`
	Active int `json:"active"`
	Limit  int `json:"limit"`
}

type calendlyLocation struct {
	Type     string  `json:"type"`
	Status   string  `json:"status,omitempty"`
	JoinURL  *string `json:"join_url,omitempty"`
	Location *string `json:"location,omitempty"`
}

type calendlyTracking struct {
	UTMCampaign    *string `json:"utm_campaign"`
	UTMSource      *string `json:"utm_source"`
	UTMMedium      *string `json:"utm_medium"`
	UTMContent     *string `json:"utm_content"`
	UTMTerm        *string `json:"utm_term"`
	SalesforceUUID *string `json:"salesforce_uuid"`
}

func calendlyBookingCreated(bd enrichedBooking, creatorID, createdAt string) calendlyEnvelope {
	core := bd.core
	origin := strings.TrimRight(core.BaseURL, "/")
	bookingURI := origin + "/v1/bookings/" + url.PathEscape(core.ID)
	updatedAt := bd.updatedAt
	if updatedAt == "" {
		updatedAt = core.CreatedAt
	}
	hosts := make([]calendlyEventMembership, 0, len(bd.hosts))
	for _, host := range bd.hosts {
		hosts = append(hosts, calendlyEventMembership{
			User: origin + "/v1/users/" + url.PathEscape(host.id), UserEmail: host.email, UserName: host.name,
		})
	}
	guests := make([]calendlyGuest, 0, len(bd.guestEmails))
	for _, email := range bd.guestEmails {
		guests = append(guests, calendlyGuest{Email: email, CreatedAt: core.CreatedAt, UpdatedAt: updatedAt})
	}
	answers := bd.answers
	if answers == nil {
		answers = []calendlyAnswer{}
	}
	return calendlyEnvelope{
		CreatedAt: createdAt,
		CreatedBy: origin + "/v1/users/" + url.PathEscape(creatorID),
		Event:     EventInviteeCreated,
		Payload: calendlyInvitee{
			CreatedAt:           core.CreatedAt,
			Email:               bd.attendeeEmail,
			Event:               bookingURI,
			Name:                bd.attendeeName,
			QuestionsAndAnswers: answers,
			Status:              "active",
			Timezone:            bd.attendeeTZ,
			UpdatedAt:           updatedAt,
			URI:                 bookingURI + "/invitees/" + url.PathEscape(bd.attendeeID),
			ScheduledEvent: calendlyScheduledEvent{
				CreatedAt:        core.CreatedAt,
				EndTime:          core.EndAt,
				EventGuests:      guests,
				EventMemberships: hosts,
				EventType:        origin + "/v1/event-types/" + url.PathEscape(core.EventTypeSlug),
				// Each CalNode booking has one organizer. Additional attendees are guests.
				InviteesCounter: calendlyInviteesCounter{Total: 1, Active: 1, Limit: bd.seatLimit},
				Location:        bookingLocation(bd.locationType, core.LocationValue),
				Name:            bd.eventTypeName,
				StartTime:       core.StartAt,
				Status:          "active",
				UpdatedAt:       updatedAt,
				URI:             bookingURI,
			},
		},
	}
}

func nullableString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func bookingLocation(kind, value string) *calendlyLocation {
	var conferencingType string
	switch kind {
	case "google_meet":
		conferencingType = "google_conference"
	case "teams":
		conferencingType = "microsoft_teams_conference"
	case "zoom":
		conferencingType = "zoom"
	case "in_person":
		return &calendlyLocation{Type: "physical", Location: nullableString(value)}
	case "phone":
		number, callsInvitee := strings.CutPrefix(value, "tel:")
		if callsInvitee {
			return &calendlyLocation{Type: "outbound_call", Location: nullableString(number)}
		}
		return &calendlyLocation{Type: "inbound_call", Location: nullableString(number)}
	default:
		if value == "" {
			return nil
		}
		return &calendlyLocation{Type: "custom", Location: &value}
	}
	if value == "" {
		return &calendlyLocation{Type: conferencingType, Status: "processing"}
	}
	return &calendlyLocation{Type: conferencingType, Status: "pushed", JoinURL: &value}
}
