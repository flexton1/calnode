-- +goose Up
ALTER TABLE event_types ADD COLUMN msg_acceptance_html TEXT;

-- +goose Down
ALTER TABLE event_types DROP COLUMN msg_acceptance_html;
