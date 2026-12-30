package db_test

import (
	"database/sql"
	"os"
	"testing"

	"github.com/calnode/calnode/internal/db"
	"github.com/pressly/goose/v3"
)

func TestEventTypeCategoryMigrationPreservesEventTypes(t *testing.T) {
	database, err := db.Open("sqlite://:memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	goose.SetBaseFS(os.DirFS("."))
	if err := goose.SetDialect("sqlite3"); err != nil {
		t.Fatal(err)
	}
	if err := goose.UpTo(database, "migrations", 85); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO users (id, email, name) VALUES ('owner', 'owner@example.com', 'Owner')`); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO event_types (id, user_id, slug, name, duration_minutes)
		VALUES ('existing', 'owner', 'existing', 'Existing event type', 30)`); err != nil {
		t.Fatal(err)
	}

	if err := goose.UpTo(database, "migrations", 86); err != nil {
		t.Fatal(err)
	}
	var category sql.NullString
	if err := database.QueryRow(`SELECT category_id FROM event_types WHERE id = 'existing'`).Scan(&category); err != nil || category.Valid {
		t.Fatalf("existing event type category: got %v with error %v, want NULL", category, err)
	}
	if _, err := database.Exec(`INSERT INTO event_type_categories (id, name) VALUES ('category', 'Sales')`); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`UPDATE event_types SET category_id = 'category' WHERE id = 'existing'`); err != nil {
		t.Fatal(err)
	}
	if err := goose.DownTo(database, "migrations", 85); err != nil {
		t.Fatal(err)
	}
	var name string
	if err := database.QueryRow(`SELECT name FROM event_types WHERE id = 'existing'`).Scan(&name); err != nil || name != "Existing event type" {
		t.Fatalf("event type after rollback: got %q with error %v", name, err)
	}
}
