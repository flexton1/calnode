package db_test

import (
	"os"
	"testing"
	"time"

	"github.com/calnode/calnode/internal/db"
	"github.com/pressly/goose/v3"
)

func TestMinuteReminderMigrationBackfillsUpcomingBookings(t *testing.T) {
	database, err := db.Open("sqlite://:memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	goose.SetBaseFS(os.DirFS("."))
	if err := goose.SetDialect("sqlite3"); err != nil {
		t.Fatal(err)
	}
	if err := goose.UpTo(database, "migrations", 90); err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := database.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO users (id, email, name) VALUES ('owner', 'owner@example.com', 'Owner')`)
	exec(`INSERT INTO event_types (id, user_id, slug, name, duration_minutes, routing_mode)
		VALUES ('group', 'owner', 'group', 'Group', 30, 'collective'),
		       ('custom', 'owner', 'custom', 'Custom', 30, 'fixed')`)
	exec(`INSERT INTO event_type_reminders (id, event_type_id, hours_before) VALUES ('r1', 'custom', 2)`)

	now := time.Now().UTC().Truncate(time.Second)
	type bookingFixture struct {
		id, eventType, status, payment string
		start                          time.Time
	}
	bookings := []bookingFixture{
		{"upcoming", "group", "confirmed", "paid", now.Add(26 * time.Hour)},
		{"close", "group", "confirmed", "none", now.Add(time.Hour)},
		{"cancelled", "group", "cancelled", "none", now.Add(6 * time.Hour)},
		{"unpaid", "group", "confirmed", "pending", now.Add(8 * time.Hour)},
		{"past", "group", "confirmed", "none", now.Add(-time.Hour)},
		{"custom-booking", "custom", "confirmed", "none", now.Add(10 * time.Hour)},
		{"custom-missing", "custom", "confirmed", "none", now.Add(11 * time.Hour)},
		{"custom-moved", "custom", "confirmed", "none", now.Add(5 * time.Hour)},
		{"custom-done", "custom", "confirmed", "none", now.Add(7 * time.Hour)},
	}
	for _, b := range bookings {
		exec(`INSERT INTO bookings (id, event_type_id, host_id, start_at, end_at, status, payment_status)
			VALUES (?, ?, 'owner', ?, ?, ?, ?)`, b.id, b.eventType, b.start.Format(time.RFC3339),
			b.start.Add(30*time.Minute).Format(time.RFC3339), b.status, b.payment)
	}
	exec(`INSERT INTO jobs (id, type, payload, run_at) VALUES
		('old-default', 'reminder.send', '{"booking_id":"upcoming","hours_before":24}', ?),
		('custom-job', 'reminder.send', '{"booking_id":"custom-booking","hours_before":2}', ?),
		('stale-job', 'reminder.send', '{"booking_id":"custom-moved","hours_before":2}', ?),
		('invalid-job', 'reminder.send', 'invalid', ?)`,
		now.Add(2*time.Hour).Format(time.RFC3339), now.Add(8*time.Hour).Format(time.RFC3339),
		now.Add(6*time.Hour).Format(time.RFC3339), now.Format(time.RFC3339))
	exec(`INSERT INTO jobs (id, type, payload, run_at, status) VALUES
		('old-done', 'reminder.send', '{"booking_id":"custom-done","hours_before":2}', ?, 'done')`,
		now.Add(-time.Hour).Format(time.RFC3339))

	if err := db.Migrate(database); err != nil {
		t.Fatal(err)
	}
	var configured, minutes int
	if err := database.QueryRow(`SELECT et.reminders_configured, r.minutes_before
		FROM event_types et JOIN event_type_reminders r ON r.event_type_id = et.id
		WHERE et.id = 'custom'`).Scan(&configured, &minutes); err != nil {
		t.Fatal(err)
	}
	if configured != 1 || minutes != 120 {
		t.Fatalf("migrated custom settings = %d, %d minutes", configured, minutes)
	}

	rows, err := database.Query(`SELECT id, json_extract(payload, '$.booking_id'),
		COALESCE(json_extract(payload, '$.minutes_before'), json_extract(payload, '$.hours_before') * 60),
		json_extract(payload, '$.start_at'), run_at
		FROM jobs WHERE type = 'reminder.send' AND json_valid(payload) AND status = 'pending'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type scheduledReminder struct {
		booking string
		minutes int
	}
	want := map[scheduledReminder]time.Time{
		{"upcoming", 180}:       bookings[0].start,
		{"upcoming", 30}:        bookings[0].start,
		{"close", 30}:           bookings[1].start,
		{"custom-booking", 120}: bookings[5].start,
		{"custom-missing", 120}: bookings[6].start,
		{"custom-moved", 120}:   bookings[7].start,
		{"custom-done", 120}:    bookings[8].start,
	}
	for rows.Next() {
		var reminder scheduledReminder
		var id, start, runAt string
		if err := rows.Scan(&id, &reminder.booking, &reminder.minutes, &start, &runAt); err != nil {
			t.Fatal(err)
		}
		wantStart, ok := want[reminder]
		if !ok {
			t.Errorf("unexpected reminder job %q: %+v", id, reminder)
			continue
		}
		delete(want, reminder)
		wantRun := wantStart.Add(-time.Duration(reminder.minutes) * time.Minute).Format(time.RFC3339)
		if start != wantStart.Format(time.RFC3339) || runAt != wantRun {
			t.Errorf("job %q has start %q and run_at %q, want %v and %s", id, start, runAt, wantStart, wantRun)
		}
		if reminder.booking == "custom-booking" && id != "custom-job" {
			t.Errorf("custom job ID = %q, want the original job", id)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(want) != 0 {
		t.Errorf("missing reminder jobs: %+v", want)
	}
}

func TestMinuteReminderMigrationRollsBackOverlappingOffsets(t *testing.T) {
	database, err := db.Open("sqlite://:memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	if err := db.Migrate(database); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`
		INSERT INTO users (id, email, name) VALUES ('owner', 'owner@example.com', 'Owner');
		INSERT INTO event_types (id, user_id, slug, name, duration_minutes, reminders_configured)
		VALUES ('custom', 'owner', 'custom', 'Custom', 30, 1);
		INSERT INTO event_type_reminders (id, event_type_id, minutes_before)
		VALUES ('r1', 'custom', 3600), ('r2', 'custom', 60), ('r3', 'custom', 30)`); err != nil {
		t.Fatal(err)
	}
	if err := goose.DownTo(database, "migrations", 90); err != nil {
		t.Fatal(err)
	}
	var hours string
	if err := database.QueryRow(`SELECT group_concat(hours_before, ',' ORDER BY hours_before)
		FROM event_type_reminders WHERE event_type_id = 'custom'`).Scan(&hours); err != nil {
		t.Fatal(err)
	}
	if hours != "1,60" {
		t.Fatalf("downgraded lead times = %q, want 1,60", hours)
	}
}
