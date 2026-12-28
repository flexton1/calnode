package handler

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"

	"github.com/calnode/calnode/internal/i18n"
	"github.com/calnode/calnode/internal/mailer"
)

// maxCalendarAnswersRunes bounds the answers in a calendar event description. Google
// refuses a description over 8192 characters, and a refused event also loses its Meet
// link, so a long answer is cut rather than risked. Half the limit, because a rune
// outside the BMP may count as two characters.
const maxCalendarAnswersRunes = 4000

// htmlTagOpen matches a "<" that would start a tag.
var htmlTagOpen = regexp.MustCompile(`<([A-Za-z/!])`)

// calendarEventDescription is the description of a booking's event on a host's calendar:
// the booking ID, preceded by the attendee's intake answers when the event type opts in
// (answers_in_calendar_event). Every path that creates an event uses it, so a healed or
// reassigned event reads like the original. A failed lookup is logged and leaves the
// answers out: they must not hold up the event itself.
func (h *Handler) calendarEventDescription(ctx context.Context, loc *i18n.Locale, bookingID string) string {
	ref := loc.Tf("calendar_event_booking_id", bookingID)
	var optedIn bool
	if err := h.db.QueryRowContext(ctx, `
		SELECT et.answers_in_calendar_event
		FROM bookings b JOIN event_types et ON et.id = b.event_type_id
		WHERE b.id = ?`, bookingID).Scan(&optedIn); err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			h.logger.Error("calendar event answers: load opt-in", "error", err, "booking_id", bookingID)
		}
		return ref
	}
	if !optedIn {
		return ref
	}
	answers, err := h.bookingAnswers(ctx, bookingID)
	if err != nil {
		h.logger.Error("calendar event answers: load", "error", err, "booking_id", bookingID)
		return ref
	}
	if text := formatCalendarAnswers(answers); text != "" {
		return text + "\n\n" + ref
	}
	return ref
}

// formatCalendarAnswers renders answers as plain text, one "question, then answer" block
// each. Only the first line of a question is used: operators put instructions for the
// attendee on the lines below it, which are noise to a host scanning the event.
func formatCalendarAnswers(answers []mailer.Answer) string {
	blocks := make([]string, 0, len(answers))
	for _, a := range answers {
		value := strings.TrimSpace(a.Value)
		if value == "" {
			continue
		}
		question, _, _ := strings.Cut(strings.TrimSpace(a.Question), "\n")
		blocks = append(blocks, strings.TrimSpace(question)+"\n"+value)
	}
	text := strings.Join(blocks, "\n\n")
	// Google renders tags in a description, so an attendee could otherwise plant a
	// disguised link in the host's calendar.
	text = htmlTagOpen.ReplaceAllString(text, "< $1")
	if r := []rune(text); len(r) > maxCalendarAnswersRunes {
		text = strings.TrimSpace(string(r[:maxCalendarAnswersRunes])) + "…"
	}
	return text
}
