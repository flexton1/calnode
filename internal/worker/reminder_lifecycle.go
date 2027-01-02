package worker

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/calnode/calnode/internal/reminder"
)

var errObsoleteReminder = errors.New("booking reminder timing changed")

// Resolve obsolete claims alongside schedule edits. Discarding a skipped job frees
// its ID so restoring that timing can schedule it again. If it was already restored
// while the job was claimed, release the claim so the worker can send it.
func (w *Worker) finishObsoleteReminder(ctx context.Context, jobID, lockedUntil, payload string) error {
	var p reminder.JobPayload
	if err := json.Unmarshal([]byte(payload), &p); err != nil {
		return err
	}
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	var eventTypeID, startAt string
	err = tx.QueryRowContext(ctx, `SELECT event_type_id, start_at FROM bookings
		WHERE id = ? AND status = 'confirmed' AND payment_status IN ('none', 'paid')`, p.BookingID).
		Scan(&eventTypeID, &startAt)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	var restored bool
	if err == nil {
		start, err := time.Parse(time.RFC3339Nano, startAt)
		if err != nil {
			return fmt.Errorf("parse booking start: %w", err)
		}
		if p.MatchesStart(start) && start.After(time.Now()) {
			minutes, err := reminder.LoadSchedule(ctx, tx, eventTypeID)
			if err != nil {
				return err
			}
			restored = slices.Contains(minutes, p.OffsetMinutes())
		}
	}
	if restored {
		_, err = tx.ExecContext(ctx, `UPDATE jobs SET status = 'pending', attempts = attempts - 1, locked_until = NULL
			WHERE id = ? AND status = 'running' AND locked_until = ?`, jobID, lockedUntil)
	} else {
		_, err = tx.ExecContext(ctx, `DELETE FROM jobs WHERE id = ? AND status = 'running' AND locked_until = ?`, jobID, lockedUntil)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
