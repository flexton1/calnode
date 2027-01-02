package booking_test

import (
	"testing"
	"time"

	"github.com/calnode/calnode/internal/booking"
)

func TestCreateRollsBackWhenReminderInsertFails(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	host := seedHost(t, database)
	start := time.Now().UTC().Add(4 * time.Hour)
	params := booking.CreateParams{
		EventTypeID: seedEventType(t, database, host),
		HostIDs:     []string{host},
		StartAt:     start,
		EndAt:       start.Add(30 * time.Minute),
		Organizer:   booking.Attendee{Name: "Alice", Email: "alice@example.com"},
	}
	if _, err := database.Exec(`
		CREATE TRIGGER reject_second_reminder BEFORE INSERT ON jobs
		WHEN new.type = 'reminder.send' AND json_extract(new.payload, '$.minutes_before') = 30
		BEGIN SELECT RAISE(ABORT, 'reminder insert failed'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(t.Context(), params); err == nil {
		t.Fatal("create booking succeeded after a reminder insert failed")
	}
	var bookings, jobs int
	if err := database.QueryRow(`SELECT (SELECT COUNT(*) FROM bookings), (SELECT COUNT(*) FROM jobs)`).Scan(&bookings, &jobs); err != nil {
		t.Fatal(err)
	}
	if bookings != 0 || jobs != 0 {
		t.Fatalf("after rollback: %d bookings and %d jobs, want 0 of each", bookings, jobs)
	}
	if _, err := database.Exec(`DROP TRIGGER reject_second_reminder`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(t.Context(), params); err != nil {
		t.Fatalf("retry create booking: %v", err)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM jobs WHERE type = 'reminder.send'`).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	if jobs != 2 {
		t.Errorf("retry created %d reminder jobs, want 2", jobs)
	}
}
