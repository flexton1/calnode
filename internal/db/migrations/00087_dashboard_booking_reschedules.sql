-- +goose Up
CREATE TABLE booking_reschedules (
    id INTEGER PRIMARY KEY,
    booking_id TEXT NOT NULL REFERENCES bookings(id) ON DELETE CASCADE,
    moved_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);
CREATE INDEX idx_booking_reschedules_time ON booking_reschedules (moved_at, booking_id);
CREATE INDEX idx_booking_reschedules_booking ON booking_reschedules (booking_id);

-- A move and its history commit or roll back together across every booking surface.
-- Store only genuine changes to the slot. An ordinary edit, RSVP, or no-op reschedule
-- still updates bookings.updated_at and must not appear in this history.
-- +goose StatementBegin
CREATE TRIGGER bookings_track_reschedule AFTER UPDATE OF start_at, end_at ON bookings
FOR EACH ROW
WHEN OLD.start_at IS NOT NEW.start_at OR OLD.end_at IS NOT NEW.end_at
BEGIN
    INSERT INTO booking_reschedules (booking_id) VALUES (NEW.id);
END;
-- +goose StatementEnd

CREATE INDEX idx_bookings_created_analytics ON bookings (created_at);
CREATE INDEX idx_bookings_end_analytics ON bookings (end_at);
CREATE INDEX idx_booking_attendees_organizer ON booking_attendees (booking_id) WHERE is_organizer = 1;
CREATE INDEX idx_booking_answers_booking ON booking_answers (booking_id);

-- +goose Down
DROP INDEX idx_booking_answers_booking;
DROP INDEX idx_booking_attendees_organizer;
DROP INDEX idx_bookings_end_analytics;
DROP INDEX idx_bookings_created_analytics;
DROP TRIGGER bookings_track_reschedule;
DROP TABLE booking_reschedules;
