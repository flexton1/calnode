-- +goose Up
-- Member filter options query a member's own history and host assignments.
-- Keep the lookup indexed for legacy primary bookings without booking_hosts rows.
CREATE INDEX idx_bookings_host_event_type ON bookings (host_id, event_type_id);
CREATE INDEX idx_event_type_hosts_user_event ON event_type_hosts (user_id, event_type_id);

-- +goose Down
DROP INDEX idx_event_type_hosts_user_event;
DROP INDEX idx_bookings_host_event_type;
