-- +goose Up
-- Older event type updates could reactivate an event while leaving it archived.
UPDATE event_types SET is_active = 0 WHERE archived_at IS NOT NULL AND is_active = 1;

-- +goose Down
-- Archived events stay inactive on downgrade.
SELECT 1;
