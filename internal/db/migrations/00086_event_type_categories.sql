-- +goose Up
CREATE TABLE event_type_categories (
    id   TEXT PRIMARY KEY NOT NULL,
    name TEXT NOT NULL COLLATE NOCASE UNIQUE
);

ALTER TABLE event_types ADD COLUMN category_id TEXT REFERENCES event_type_categories(id) ON DELETE SET NULL;
CREATE INDEX idx_event_types_category ON event_types(category_id) WHERE category_id IS NOT NULL;

-- +goose Down
DROP INDEX idx_event_types_category;
ALTER TABLE event_types DROP COLUMN category_id;
DROP TABLE event_type_categories;
