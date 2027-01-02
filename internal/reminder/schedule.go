// Package reminder schedules durable booking reminders.
package reminder

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

const (
	grace         = 5 * time.Minute
	minutesInHour = 60
)

type scheduleReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// DefaultSchedule returns the reminder offsets, in minutes, for an event type
// using the instance defaults.
func DefaultSchedule() []int {
	return []int{180, 30}
}

// LoadSchedule returns the event type's effective reminder offsets, from
// earliest to latest. An explicitly empty schedule disables reminders.
func LoadSchedule(ctx context.Context, db scheduleReader, eventTypeID string) ([]int, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT et.reminders_configured, r.minutes_before
		FROM event_types et LEFT JOIN event_type_reminders r ON r.event_type_id = et.id
		WHERE et.id = ? ORDER BY r.minutes_before DESC`, eventTypeID)
	if err != nil {
		return nil, fmt.Errorf("load reminder schedule: %w", err)
	}
	defer rows.Close()

	var configured bool
	minutes := []int{}
	for rows.Next() {
		var offset sql.NullInt64
		if err := rows.Scan(&configured, &offset); err != nil {
			return nil, fmt.Errorf("scan reminder schedule: %w", err)
		}
		if offset.Valid {
			minutes = append(minutes, int(offset.Int64))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read reminder schedule: %w", err)
	}
	if !configured {
		return DefaultSchedule(), nil
	}
	return minutes, nil
}

// JobPayload identifies a reminder and its booking time. HoursBefore is retained
// for jobs created before reminders started using minute offsets.
type JobPayload struct {
	BookingID     string `json:"booking_id"`
	MinutesBefore int    `json:"minutes_before,omitempty"`
	StartAt       string `json:"start_at,omitempty"`
	HoursBefore   int    `json:"hours_before,omitempty"`
}

// OffsetMinutes returns the reminder offset in minutes, including legacy jobs.
func (p JobPayload) OffsetMinutes() int {
	if p.MinutesBefore > 0 {
		return p.MinutesBefore
	}
	return p.HoursBefore * minutesInHour
}

// MatchesStart reports whether the job belongs to the booking's current time.
// Older jobs without a stored slot are treated as belonging to the current time.
func (p JobPayload) MatchesStart(start time.Time) bool {
	if p.StartAt == "" || p.StartAt == start.UTC().Format(time.RFC3339Nano) {
		return true
	}
	jobStart, err := time.Parse(time.RFC3339Nano, p.StartAt)
	return err == nil && jobStart.Equal(start)
}

// runAt skips elapsed offsets beyond the grace window, and all reminders for a
// booking that already started. A reminder just inside the grace window runs now.
func runAt(start time.Time, minutesBefore int, now time.Time) (time.Time, bool) {
	when := start.Add(-time.Duration(minutesBefore) * time.Minute)
	if !start.After(now) || when.Before(now.Add(-grace)) {
		return time.Time{}, false
	}
	if when.Before(now) {
		return now, true
	}
	return when, true
}

// ScheduleBooking queues eligible reminders in the same transaction as the booking.
func ScheduleBooking(ctx context.Context, tx *sql.Tx, eventTypeID, bookingID string, start, now time.Time) error {
	minutes, err := LoadSchedule(ctx, tx, eventTypeID)
	if err != nil {
		return err
	}
	return insertJobs(ctx, tx, bookingID, start, now, minutes)
}

// MoveBooking replaces pending jobs for a booking that moved to a different time.
// Running jobs with the old start in their payload are discarded by the worker.
func MoveBooking(ctx context.Context, tx *sql.Tx, eventTypeID, bookingID string, start, now time.Time) error {
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM jobs WHERE type = 'reminder.send' AND json_valid(payload) AND status = 'pending'
		  AND json_extract(payload, '$.booking_id') = ?`, bookingID); err != nil {
		return fmt.Errorf("remove reminders from previous time: %w", err)
	}
	return ScheduleBooking(ctx, tx, eventTypeID, bookingID, start, now)
}

func insertJobs(ctx context.Context, tx *sql.Tx, bookingID string, start, now time.Time, minutes []int) error {
	startStr := start.UTC().Format(time.RFC3339Nano)
	for _, offset := range minutes {
		when, ok := runAt(start, offset, now)
		if !ok {
			continue
		}
		payload, err := json.Marshal(JobPayload{BookingID: bookingID, MinutesBefore: offset, StartAt: startStr})
		if err != nil {
			return fmt.Errorf("encode reminder job: %w", err)
		}
		id := fmt.Sprintf("reminder.send|%s|%d|%s", bookingID, offset, startStr)
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO jobs (id, type, payload, run_at) VALUES (?, 'reminder.send', ?, ?)
			ON CONFLICT(id) DO NOTHING`, id, string(payload), when.UTC().Format(time.RFC3339)); err != nil {
			return fmt.Errorf("insert reminder job: %w", err)
		}
	}
	return nil
}

// ReconcileEventType applies changed reminder settings to upcoming confirmed
// bookings. Existing jobs for timings kept on the schedule retain their delivery
// state. A completed reminder also stays on record when its timing is removed.
func ReconcileEventType(ctx context.Context, tx *sql.Tx, eventTypeID string, minutes []int, now time.Time) error {
	// A UTC timestamp prefix keeps subsecond bookings from the current second in
	// the index range. Compare parsed times to enforce the precise cutoff.
	rows, err := tx.QueryContext(ctx, `
		SELECT id, start_at FROM bookings WHERE event_type_id = ? AND start_at >= ?
		  AND status = 'confirmed' AND payment_status IN ('none', 'paid')`,
		eventTypeID, now.UTC().Format("2006-01-02T15:04:05"))
	if err != nil {
		return fmt.Errorf("load upcoming bookings for reminders: %w", err)
	}
	defer rows.Close()

	type slot struct {
		id    string
		start time.Time
	}
	var upcoming []slot
	for rows.Next() {
		var bookingID, startStr string
		if err := rows.Scan(&bookingID, &startStr); err != nil {
			return fmt.Errorf("scan upcoming booking for reminders: %w", err)
		}
		start, err := time.Parse(time.RFC3339Nano, startStr)
		if err != nil {
			return fmt.Errorf("parse upcoming booking %q start: %w", bookingID, err)
		}
		if start.After(now) {
			upcoming = append(upcoming, slot{bookingID, start})
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read upcoming bookings for reminders: %w", err)
	}
	for _, b := range upcoming {
		if err := reconcileBooking(ctx, tx, b.id, b.start, now, minutes); err != nil {
			return fmt.Errorf("reconcile reminders for booking %q: %w", b.id, err)
		}
	}
	return nil
}

func reconcileBooking(ctx context.Context, tx *sql.Tx, bookingID string, start, now time.Time, minutes []int) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT id, status, payload FROM jobs
		WHERE type = 'reminder.send' AND json_valid(payload) AND json_extract(payload, '$.booking_id') = ?`, bookingID)
	if err != nil {
		return err
	}
	defer rows.Close()

	var removed []string
	existing := make(map[int]bool, len(minutes))
	for rows.Next() {
		var id, status, raw string
		if err := rows.Scan(&id, &status, &raw); err != nil {
			return err
		}
		var p JobPayload
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			return fmt.Errorf("decode reminder job %q: %w", id, err)
		}
		offset := p.OffsetMinutes()
		if p.MatchesStart(start) && slices.Contains(minutes, offset) {
			existing[offset] = true
		} else if status == "pending" {
			removed = append(removed, id)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range removed {
		if _, err := tx.ExecContext(ctx, `DELETE FROM jobs WHERE id = ?`, id); err != nil {
			return err
		}
	}
	var missing []int
	for _, offset := range minutes {
		if !existing[offset] {
			missing = append(missing, offset)
		}
	}
	return insertJobs(ctx, tx, bookingID, start, now, missing)
}
