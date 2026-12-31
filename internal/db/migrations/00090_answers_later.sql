-- +goose Up
-- Lets an integration book first and have the attendee answer the intake questions later,
-- from a link in the confirmation email. Only an authenticated API request can ask for it;
-- the booking page always collects the answers. Off by default.
ALTER TABLE event_types ADD COLUMN answers_later INTEGER NOT NULL DEFAULT 0;
-- 1 while a booking made that way still lacks required answers.
ALTER TABLE bookings ADD COLUMN answers_pending INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE bookings DROP COLUMN answers_pending;
ALTER TABLE event_types DROP COLUMN answers_later;
