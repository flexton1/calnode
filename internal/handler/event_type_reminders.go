package handler

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/calnode/calnode/internal/reminder"
	"github.com/calnode/calnode/internal/uid"
)

const maxReminderMinutes = 7 * 24 * 60

// A nil schedule with update=true restores defaults. A non-nil empty schedule
// disables reminders. For the legacy hours field an empty list restores defaults.
func parseReminderUpdate(minutes, hours *[]int) (schedule []int, update bool, err error) {
	if minutes != nil && hours != nil {
		return nil, false, errors.New("send either reminder_minutes or reminders")
	}
	if minutes == nil && hours == nil {
		return nil, false, nil
	}
	if hours != nil && len(*hours) == 0 {
		return nil, true, nil
	}

	offsets, unit, maxOffset, unitName := minutes, 1, maxReminderMinutes, "minutes"
	if hours != nil {
		offsets, unit, maxOffset, unitName = hours, 60, maxReminderMinutes/60, "hours"
	}
	if len(*offsets) > 5 {
		return nil, false, errors.New("at most 5 reminders per event type")
	}
	schedule = make([]int, 0, len(*offsets))
	for _, offset := range *offsets {
		if offset < 1 || offset > maxOffset {
			return nil, false, fmt.Errorf("reminder lead times must be between 1 and %d %s", maxOffset, unitName)
		}
		schedule = append(schedule, offset*unit)
	}
	slices.SortFunc(schedule, func(a, b int) int { return b - a })
	if len(slices.Compact(schedule)) != len(schedule) {
		return nil, false, errors.New("reminder lead times must be unique")
	}
	if slices.Equal(schedule, reminder.DefaultSchedule()) {
		return nil, true, nil
	}
	return schedule, true, nil
}

func wholeHourReminders(minutes []int) []int {
	hours := []int{}
	for _, offset := range minutes {
		if offset%60 == 0 {
			hours = append(hours, offset/60)
		}
	}
	return hours
}

// Update the settings and queued reminders in the same transaction as the rest
// of the event type patch.
func updateEventTypeReminders(ctx context.Context, tx *sql.Tx, etID string, schedule []int, legacy bool, now time.Time) error {
	current, err := reminder.LoadSchedule(ctx, tx, etID)
	if err != nil {
		return err
	}
	// Older editors submit the hours from GET on every save. An unchanged hours
	// list must preserve any minute-level settings or explicit opt-out.
	defaults := reminder.DefaultSchedule()
	if legacy && !slices.Equal(current, defaults) && slices.Equal(wholeHourReminders(schedule), wholeHourReminders(current)) {
		return nil
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE event_types SET reminders_configured = ? WHERE id = ?`, schedule != nil, etID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM event_type_reminders WHERE event_type_id = ?`, etID); err != nil {
		return err
	}
	for _, minutes := range schedule {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO event_type_reminders (id, event_type_id, minutes_before) VALUES (?, ?, ?)`,
			uid.New(), etID, minutes); err != nil {
			return err
		}
	}
	if schedule == nil {
		schedule = defaults
	}
	if slices.Equal(current, schedule) {
		return nil
	}
	return reminder.ReconcileEventType(ctx, tx, etID, schedule, now)
}
