-- +goose Up
ALTER TABLE oauth_auth_codes ADD COLUMN management_granted INTEGER NOT NULL DEFAULT 0;
ALTER TABLE oauth_access_tokens ADD COLUMN management_granted INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE oauth_access_tokens DROP COLUMN management_granted;
ALTER TABLE oauth_auth_codes DROP COLUMN management_granted;
