package handler_test

import (
	"database/sql"
	"net/http"
	"testing"
	"time"
)

func assertReminderJobs(t *testing.T, database *sql.DB, bookingID string, start time.Time, want ...int) {
	t.Helper()
	rows, err := database.Query(`
		SELECT json_extract(payload, '$.minutes_before'), json_extract(payload, '$.start_at'), run_at
		FROM jobs WHERE type = 'reminder.send' AND status = 'pending'
		  AND json_extract(payload, '$.booking_id') = ? ORDER BY run_at`, bookingID)
	if err != nil {
		t.Fatalf("query reminder jobs: %v", err)
	}
	defer rows.Close()
	i := 0
	for rows.Next() {
		var minutes int
		var jobStart, runAt string
		if err := rows.Scan(&minutes, &jobStart, &runAt); err != nil {
			t.Fatalf("scan reminder job: %v", err)
		}
		if i >= len(want) {
			t.Fatalf("unexpected %d-minute reminder at %s", minutes, runAt)
		}
		wantRunAt := start.Add(-time.Duration(want[i]) * time.Minute).Format(time.RFC3339)
		if minutes != want[i] || jobStart != start.Format(time.RFC3339Nano) || runAt != wantRunAt {
			t.Errorf("reminder %d: got (%d minutes, start %s, run at %s), want (%d minutes, start %s, run at %s)",
				i, minutes, jobStart, runAt, want[i], start, wantRunAt)
		}
		i++
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read reminder jobs: %v", err)
	}
	if i != len(want) {
		t.Errorf("got %d reminder jobs, want %d with offsets %v", i, len(want), want)
	}
}

func setCustomReminders(t *testing.T, database *sql.DB, eventTypeID string) {
	t.Helper()
	mustExec(t, database, `UPDATE event_types SET reminders_configured = 1 WHERE id = ?`, eventTypeID)
	mustExec(t, database, `INSERT INTO event_type_reminders (id, event_type_id, minutes_before)
		VALUES ('rem-day', ?, 1440), ('rem-45m', ?, 45)`, eventTypeID, eventTypeID)
}

func TestCreateBooking_schedulesDefaultReminders(t *testing.T) {
	h, database, key, _ := setupWorkspaceWithDB(t)
	slug, _ := seedEventTypeHTTP(t, h, key)
	start := time.Now().UTC().Truncate(time.Hour).Add(5 * time.Hour)
	bookingID := createBookingViaHTTP(t, h, slug, start.Format(time.RFC3339))
	assertReminderJobs(t, database, bookingID, start, 180, 30)
}

func TestCreateBooking_skipsReminderAlreadyPast(t *testing.T) {
	h, database, key, _ := setupWorkspaceWithDB(t)
	slug, eventTypeID := seedEventTypeHTTP(t, h, key)
	setCustomReminders(t, database, eventTypeID)

	start := time.Now().UTC().Truncate(time.Hour).Add(6 * time.Hour)
	bookingID := createBookingViaHTTP(t, h, slug, start.Format(time.RFC3339))
	assertReminderJobs(t, database, bookingID, start, 45)
}

func TestRescheduleBooking_skipsReminderAlreadyPast(t *testing.T) {
	h, database, key, _ := setupWorkspaceWithDB(t)
	slug, eventTypeID := seedEventTypeHTTP(t, h, key)
	setCustomReminders(t, database, eventTypeID)

	start := futureAt(10, 10, 0)
	bookingID := createBookingViaHTTP(t, h, slug, start.Format(time.RFC3339))
	assertReminderJobs(t, database, bookingID, start, 1440, 45)

	newStart := time.Now().UTC().Truncate(time.Hour).Add(6 * time.Hour)
	rec := patchReschedule(t, h, bookingID, newStart.Format(time.RFC3339), key)
	if rec.Code != http.StatusOK {
		t.Fatalf("reschedule: got %d — %s", rec.Code, rec.Body.String())
	}
	assertReminderJobs(t, database, bookingID, newStart, 45)
}
