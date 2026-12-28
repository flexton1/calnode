-- +goose Up
-- Whether the calendar event Calnode creates on each host's calendar lists the attendee's
-- intake answers in its description. Separate from answers_in_host_email (00076) because
-- the audience differs: when the calendar sends the invite, the attendee is a guest on the
-- event and sees the description too. Default 0, so no existing event type starts copying
-- answers into calendars by upgrading.
ALTER TABLE event_types ADD COLUMN answers_in_calendar_event INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE event_types DROP COLUMN answers_in_calendar_event;
