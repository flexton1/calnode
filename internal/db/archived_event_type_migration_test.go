package db_test

import (
	"os"
	"testing"

	"github.com/calnode/calnode/internal/db"
	"github.com/pressly/goose/v3"
)

func TestMigrateDeactivatesArchivedEventTypes(t *testing.T) {
	database, err := db.Open("sqlite://:memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	goose.SetBaseFS(os.DirFS("."))
	if err := goose.SetDialect("sqlite3"); err != nil {
		t.Fatal(err)
	}
	if err := goose.UpTo(database, "migrations", 81); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO users (id, email, name) VALUES ('owner', 'owner@example.com', 'Owner')`); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO event_types (id, user_id, slug, name, duration_minutes, is_active, archived_at)
		VALUES ('archived', 'owner', 'archived', 'Archived', 30, 1, '2026-01-01T00:00:00Z'),
		       ('active', 'owner', 'active', 'Active', 30, 1, NULL)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(database); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{"archived": false, "active": true} {
		var active bool
		if err := database.QueryRow(`SELECT is_active FROM event_types WHERE id = ?`, id).Scan(&active); err != nil {
			t.Fatal(err)
		}
		if active != want {
			t.Errorf("%s is_active = %t, want %t", id, active, want)
		}
	}
}
