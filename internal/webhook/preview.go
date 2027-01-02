package webhook

// SamplePayload shows the request body using synthetic booking data and the
// same renderers as delivery. It does not perform any network requests.
func SamplePayload(format, event string, fields []string) any {
	if event == "" || (format == FormatCalendly && event == EventInviteeCreated) {
		event = EventBookingCreated
	}
	const createdAt = "2026-01-12T14:00:00Z"
	const hostID = "host-example"
	booking := enrichedBooking{
		core: BookingPayload{
			ID:                 "booking-example",
			EventTypeSlug:      "intro-call",
			HostID:             hostID,
			StartAt:            "2026-01-15T16:00:00Z",
			EndAt:              "2026-01-15T16:30:00Z",
			Status:             "confirmed",
			LocationValue:      "https://meet.example.com/intro-call",
			CreatedAt:          createdAt,
			PaymentStatus:      "paid",
			AmountPaidCents:    2500,
			AmountPaidCurrency: "usd",
			BaseURL:            "https://book.example.com",
		},
		eventTypeName:  "Intro call",
		hostName:       "Jordan Lee",
		hostEmail:      "jordan@example.com",
		attendeeID:     "invitee-example",
		attendeeName:   "Alex Rivera",
		attendeeEmail:  "alex@example.com",
		attendeeTZ:     "America/New_York",
		answers:        []calendlyAnswer{{Question: "What would you like to discuss?", Answer: "A product demo"}},
		locationType:   "google_meet",
		seatLimit:      1,
		hosts:          []bookingHost{{id: hostID, name: "Jordan Lee", email: "jordan@example.com"}},
		inviteDelivery: "calendar",
	}
	switch event {
	case "booking.cancelled":
		booking.core.Status = "cancelled"
		booking.core.CancellationReason = "Schedule conflict"
	case "booking.rescheduled":
		booking.core.PreviousStartAt = "2026-01-14T16:00:00Z"
		booking.core.PreviousEndAt = "2026-01-14T16:30:00Z"
	case "booking.rsvp":
		booking.core.RSVPStatus = "accepted"
	case "booking.reminder":
		booking.core.HoursBefore = 3
		booking.core.MinutesBefore = 180
	case "booking.acceptance_nudge":
		booking.core.RSVPStatus = "needs-action"
		booking.core.NudgeNumber = 1
	}
	_, payload := renderPayload(format, event, createdAt, hostID, booking, ValidFields(fields))
	return payload
}

func renderPayload(format, event, createdAt, creatorID string, booking enrichedBooking, fields []string) (string, any) {
	if format == FormatCalendly {
		return EventInviteeCreated, calendlyBookingCreated(booking, creatorID, createdAt)
	}
	if len(fields) == 0 {
		fields = defaultFields
	}
	return event, map[string]any{
		"event":      event,
		"created_at": createdAt,
		"data":       buildData(booking, fields),
	}
}
