package worker

import (
	"database/sql"
	"testing"
	"time"

	"github.com/calnode/calnode/internal/db"
)

func TestFinishObsoleteReminderReleasesRestoredClaim(t *testing.T) {
	database, err := db.Open("sqlite://:memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	if err := db.Migrate(database); err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := database.ExecContext(t.Context(), query, args...); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Truncate(time.Second)
	start := now.Add(30 * time.Minute).Format(time.RFC3339)
	runAt := now.Format(time.RFC3339)
	lockedUntil := now.Add(time.Minute).Format(time.RFC3339)
	exec(`INSERT INTO users (id, name, email) VALUES ('host', 'Host', 'host@example.com')`)
	exec(`INSERT INTO event_types (id, user_id, slug, name, duration_minutes)
		VALUES ('event', 'host', 'call', 'Call', 30)`)
	exec(`INSERT INTO bookings (id, event_type_id, host_id, start_at, end_at)
		VALUES ('booking', 'event', 'host', ?, ?)`, start, now.Add(time.Hour).Format(time.RFC3339))
	exec(`INSERT INTO jobs (id, type, payload, run_at, status, attempts, locked_until)
		VALUES ('reminder', 'reminder.send', json_object('booking_id', 'booking', 'minutes_before', 30, 'start_at', ?),
			?, 'running', 1, ?)`, start, runAt, lockedUntil)
	var payload string
	if err := database.QueryRow(`SELECT payload FROM jobs WHERE id = 'reminder'`).Scan(&payload); err != nil {
		t.Fatal(err)
	}

	w := &Worker{db: database}
	checkClaim := func(wantStatus string, wantAttempts int, wantLock sql.NullString) {
		t.Helper()
		var status, scheduledAt string
		var attempts int
		var lock sql.NullString
		if err := database.QueryRow(`SELECT status, attempts, locked_until, run_at FROM jobs WHERE id = 'reminder'`).
			Scan(&status, &attempts, &lock, &scheduledAt); err != nil {
			t.Fatal(err)
		}
		if status != wantStatus || attempts != wantAttempts || lock != wantLock || scheduledAt != runAt {
			t.Fatalf("reminder has status %s, attempts %d, lock %v, due %s; want %s, %d, %v, %s",
				status, attempts, lock, scheduledAt, wantStatus, wantAttempts, wantLock, runAt)
		}
	}
	if err := w.finishObsoleteReminder(t.Context(), "reminder", now.Format(time.RFC3339), payload); err != nil {
		t.Fatal(err)
	}
	checkClaim("running", 1, sql.NullString{String: lockedUntil, Valid: true})
	// The booking matches again by the time the worker finalizes the obsolete claim.
	if err := w.finishObsoleteReminder(t.Context(), "reminder", lockedUntil, payload); err != nil {
		t.Fatal(err)
	}
	checkClaim("pending", 0, sql.NullString{})
}
