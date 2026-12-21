package db_test

import (
	"os"
	"testing"

	"github.com/calnode/calnode/internal/db"
	"github.com/pressly/goose/v3"
)

func TestMigrateWebhookConfiguration(t *testing.T) {
	database, err := db.Open("sqlite://:memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	goose.SetBaseFS(os.DirFS("."))
	if err := goose.SetDialect("sqlite3"); err != nil {
		t.Fatal(err)
	}
	if err := goose.UpTo(database, "migrations", 82); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO users (id, email, name) VALUES ('owner', 'owner@example.com', 'Owner')`); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`
		INSERT INTO webhooks (id, user_id, url, events, secret_enc)
		VALUES ('legacy', 'owner', 'https://example.com/legacy', '["booking.created"]', 'fixture')`); err != nil {
		t.Fatal(err)
	}
	if err := goose.UpTo(database, "migrations", 83); err != nil {
		t.Fatal(err)
	}
	var format, filters string
	if err := database.QueryRow(`SELECT format, event_type_ids FROM webhooks WHERE id = 'legacy'`).Scan(&format, &filters); err != nil {
		t.Fatal(err)
	}
	if format != "calnode" || filters != "[]" {
		t.Fatalf("legacy webhook defaults = %q, %q", format, filters)
	}
	if _, err := database.Exec(`
		INSERT INTO webhooks (id, user_id, url, events, secret_enc, format, event_type_ids)
		VALUES ('new-format', 'owner', 'https://example.com/calendly', '["booking.created"]', 'fixture', 'calendly', '[]'),
		       ('filtered', 'owner', 'https://example.com/filtered', '["booking.created"]', 'fixture', 'calnode', '["selected"]')`); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`
		INSERT INTO webhook_deliveries (id, webhook_id, event, payload, status)
		VALUES ('legacy-pending', 'legacy', 'booking.created', '{}', 'pending'),
		       ('legacy-success', 'legacy', 'booking.created', '{}', 'success'),
		       ('calendly-pending', 'new-format', 'invitee.created', '{}', 'pending'),
		       ('calendly-success', 'new-format', 'invitee.created', '{}', 'success'),
		       ('filtered-pending', 'filtered', 'booking.created', '{}', 'pending'),
		       ('filtered-failed', 'filtered', 'booking.created', '{}', 'failed')`); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`
		INSERT INTO jobs (id, type, payload, run_at, status)
		VALUES ('legacy-job', 'webhook.deliver', '{"webhook_delivery_id":"legacy-pending"}', '2026-01-01T00:00:00Z', 'pending'),
		       ('new-format-job', 'webhook.deliver', '{"webhook_delivery_id":"calendly-pending"}', '2026-01-01T00:00:00Z', 'pending'),
		       ('retry-job', 'webhook.deliver', '{"webhook_delivery_id":"calendly-success"}', '2026-01-01T00:00:00Z', 'running'),
		       ('filtered-job', 'webhook.deliver', '{"webhook_delivery_id":"filtered-pending"}', '2026-01-01T00:00:00Z', 'pending'),
		       ('finished-job', 'webhook.deliver', '{"webhook_delivery_id":"calendly-success"}', '2026-01-01T00:00:00Z', 'done')`); err != nil {
		t.Fatal(err)
	}
	if err := goose.DownTo(database, "migrations", 82); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{"legacy": true, "new-format": false, "filtered": false} {
		var active bool
		if err := database.QueryRow(`SELECT is_active FROM webhooks WHERE id = ?`, id).Scan(&active); err != nil {
			t.Fatal(err)
		}
		if active != want {
			t.Errorf("after downgrade %s is_active = %t, want %t", id, active, want)
		}
	}
	var incompatiblePending int
	if err := database.QueryRow(`
		SELECT count(*) FROM webhook_deliveries
		WHERE webhook_id IN ('new-format', 'filtered') AND status = 'pending'`).Scan(&incompatiblePending); err != nil {
		t.Fatal(err)
	}
	if incompatiblePending != 0 {
		t.Errorf("after downgrade %d incompatible pending deliveries remain", incompatiblePending)
	}
	var legacyJob, finishedJob, incompatibleJobs int
	if err := database.QueryRow(`
		SELECT
		    count(CASE WHEN id = 'legacy-job' THEN 1 END),
		    count(CASE WHEN id = 'finished-job' THEN 1 END),
		    count(CASE WHEN id IN ('new-format-job', 'retry-job', 'filtered-job') THEN 1 END)
		FROM jobs`).Scan(&legacyJob, &finishedJob, &incompatibleJobs); err != nil {
		t.Fatal(err)
	}
	if legacyJob != 1 || finishedJob != 1 || incompatibleJobs != 0 {
		t.Errorf("after downgrade jobs: legacy = %d, finished = %d, incompatible = %d", legacyJob, finishedJob, incompatibleJobs)
	}
	for id, want := range map[string]string{
		"legacy-pending": "pending", "legacy-success": "success",
		"calendly-success": "success", "filtered-failed": "failed",
	} {
		var status string
		if err := database.QueryRow(`SELECT status FROM webhook_deliveries WHERE id = ?`, id).Scan(&status); err != nil {
			t.Fatalf("after downgrade %s: %v", id, err)
		}
		if status != want {
			t.Errorf("after downgrade %s status = %s, want %s", id, status, want)
		}
	}
}
