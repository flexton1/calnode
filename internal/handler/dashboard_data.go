package handler

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

//go:embed assets/timezone-countries.tsv
var dashboardTimezoneData string

var dashboardTimezoneCountries = func() map[string]string {
	countries := make(map[string]string)
	for line := range strings.SplitSeq(dashboardTimezoneData, "\n") {
		zone, country, ok := strings.Cut(line, "\t")
		if ok && !strings.HasPrefix(zone, "#") {
			countries[zone] = strings.TrimSpace(country)
		}
	}
	return countries
}()

type dashboardOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type dashboardFilterOptions struct {
	EventTypes []dashboardOption `json:"event_types"`
	Hosts      []dashboardOption `json:"hosts"`
	Teams      []dashboardOption `json:"teams"`
}

type dashboardBooking struct {
	id, status, category, rsvp, bookerTimezone string
	eventType                                  dashboardOption
	hosts                                      []dashboardOption
	start, end, created                        time.Time
	moves, priorMoves                          int
}

// readDashboardBookings visits only the bookings with activity in either reporting
// period. Separate indexed searches keep older irrelevant history out of this query.
// It visits each booking once even if it appears in more than one activity.
func readDashboardBookings(ctx context.Context, tx *sql.Tx, f dashboardFilter, compare bool, visit func(dashboardBooking) error) error {
	reportFrom := f.current.from
	if compare {
		reportFrom = f.prior.from
	}
	from, current, until := dashboardSQLBoundary(reportFrom), dashboardSQLBoundary(f.current.from), dashboardSQLBoundary(f.current.until)
	hostWhere, hostArgs := f.hostWhere()
	bookingWhere, bookingArgs := f.bookingWhere()
	args := []any{current, current, from, until, from, until, from, until, from, until}
	hostsSQL := `(SELECT json_group_array(json_object('id', u.id, 'name', u.name))
		FROM users u WHERE u.id IN (` + dashboardBookedHosts + `) AND ` + hostWhere + `)`
	order := ` ORDER BY b.start_at, b.id`
	if compare {
		// Only current completed bookings contribute to the Dashboard host charts.
		// CSV exports still need all matching hosts and a consistent row order.
		hostsSQL = `CASE WHEN b.status = 'confirmed' AND b.end_at >= ? AND b.end_at < ? THEN ` + hostsSQL + ` END`
		args = append(args, current, until)
		order = ""
	}
	args = append(args, hostArgs...)
	args = append(args, bookingArgs...)
	rows, err := tx.QueryContext(ctx, `
		WITH moves AS (
			SELECT booking_id, SUM(moved_at >= ?) AS selected, SUM(moved_at < ?) AS prior
			FROM booking_reschedules WHERE moved_at >= ? AND moved_at < ?
			GROUP BY booking_id
		), candidate AS (
			SELECT id FROM bookings WHERE created_at >= ? AND created_at < ?
			UNION SELECT id FROM bookings WHERE end_at >= ? AND end_at < ? AND status = 'confirmed'
			UNION SELECT id FROM bookings WHERE start_at >= ? AND start_at < ? AND status = 'cancelled'
			UNION SELECT booking_id FROM moves
		)
		SELECT b.id, et.id, et.name, COALESCE(cat.name, ''), b.status, b.start_at, b.end_at, b.created_at,
		       COALESCE(a.rsvp_status, 'needs-action'), COALESCE(a.iana_timezone, ''),
		       COALESCE(m.selected, 0), COALESCE(m.prior, 0), `+hostsSQL+`
		FROM candidate c
		JOIN bookings b ON b.id = c.id
		JOIN event_types et ON et.id = b.event_type_id
		LEFT JOIN event_type_categories cat ON cat.id = et.category_id
		LEFT JOIN moves m ON m.booking_id = b.id
		LEFT JOIN booking_attendees a ON a.rowid = (
			SELECT organizer.rowid FROM booking_attendees organizer
			WHERE organizer.booking_id = b.id AND organizer.is_organizer = 1 ORDER BY organizer.rowid LIMIT 1)
		WHERE `+bookingWhere+order, args...) // #nosec G202 G701 -- only fixed clauses and generated placeholders are interpolated; all input values are bound.
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var b dashboardBooking
		var start, end, created string
		var hosts sql.NullString
		if err := rows.Scan(&b.id, &b.eventType.ID, &b.eventType.Name, &b.category, &b.status, &start, &end, &created,
			&b.rsvp, &b.bookerTimezone, &b.moves, &b.priorMoves, &hosts); err != nil {
			return err
		}
		for _, stamp := range []struct {
			value string
			dest  *time.Time
		}{{start, &b.start}, {end, &b.end}, {created, &b.created}} {
			value, err := time.Parse(time.RFC3339Nano, stamp.value)
			if err != nil {
				return fmt.Errorf("dashboard booking %s timestamp: %w", b.id, err)
			}
			*stamp.dest = value
		}
		if hosts.Valid {
			if err := json.Unmarshal([]byte(hosts.String), &b.hosts); err != nil {
				return err
			}
		}
		if err := visit(b); err != nil {
			return err
		}
	}
	return rows.Err()
}

func readDashboardOptions(ctx context.Context, tx *sql.Tx, viewerID string) (dashboardFilterOptions, error) {
	var opt dashboardFilterOptions
	eventTypes := `SELECT et.id, et.name FROM event_types et`
	hosts := `SELECT id, name FROM users`
	teams := `SELECT id, name FROM teams`
	var eventArgs, viewerArgs []any
	if viewerID != "" {
		// Look up the member's own rows in each source before joining event types.
		// Checking every event type against every historical booking made this
		// catalog grow more expensive even when no reporting-period data changed.
		eventTypes += ` WHERE et.id IN (
			SELECT id FROM event_types WHERE user_id = ?
			UNION SELECT event_type_id FROM event_type_hosts WHERE user_id = ?
			UNION SELECT event_type_id FROM bookings WHERE host_id = ?
			UNION SELECT b.event_type_id FROM booking_hosts bh JOIN bookings b ON b.id = bh.booking_id WHERE bh.user_id = ?
		)`
		hosts += ` WHERE id = ?`
		teams += ` WHERE id IN (SELECT team_id FROM team_members WHERE user_id = ?)`
		eventArgs = []any{viewerID, viewerID, viewerID, viewerID}
		viewerArgs = []any{viewerID}
	}
	for _, catalog := range []struct {
		query string
		args  []any
		dest  *[]dashboardOption
	}{
		{eventTypes, eventArgs, &opt.EventTypes},
		{hosts, viewerArgs, &opt.Hosts},
		{teams, viewerArgs, &opt.Teams},
	} {
		rows, err := tx.QueryContext(ctx, catalog.query+` ORDER BY name COLLATE NOCASE, id`, catalog.args...) // #nosec G202 G701 -- only SQL constants are interpolated.
		if err != nil {
			return opt, err
		}
		values := []dashboardOption{}
		for rows.Next() {
			var value dashboardOption
			if err := rows.Scan(&value.ID, &value.Name); err != nil {
				_ = rows.Close()
				return opt, err
			}
			values = append(values, value)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return opt, err
		}
		_ = rows.Close()
		*catalog.dest = values
	}
	return opt, nil
}

type dashboardAnswerCount struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

type dashboardQuestion struct {
	ID            string                 `json:"id"`
	Label         string                 `json:"label"`
	EventTypeID   string                 `json:"event_type_id"`
	EventTypeName string                 `json:"event_type_name"`
	Type          string                 `json:"type"`
	Count         int                    `json:"count"`
	Answers       []dashboardAnswerCount `json:"answers"`
}

func readDashboardQuestions(ctx context.Context, tx *sql.Tx, f dashboardFilter) ([]dashboardQuestion, error) {
	where, args := f.bookingWhere()
	args = append([]any{dashboardSQLBoundary(f.current.from), dashboardSQLBoundary(f.current.until)}, args...)
	// A question can change type after someone answers it. Display only configured
	// choices and known checkbox values so a former text or phone answer stays private.
	rows, err := tx.QueryContext(ctx, `
		SELECT q.id, q.label, et.id, et.name, q.type,
		       CASE
		           WHEN q.type = 'select' AND EXISTS (
		               SELECT 1 FROM json_each(CASE WHEN json_valid(q.options) THEN q.options ELSE '[]' END) opt
		               WHERE opt.type = 'text' AND opt.value = a.value) THEN a.value
		           WHEN q.type = 'checkbox' AND LOWER(TRIM(a.value)) IN ('yes', 'true', '1', 'on', 'checked') THEN 'yes'
		           WHEN q.type = 'checkbox' AND LOWER(TRIM(a.value)) IN ('no', 'false', '0', 'off', 'unchecked') THEN 'no'
		           ELSE ''
		       END AS answer,
		       COUNT(DISTINCT b.id) AS total
		FROM bookings b
		JOIN event_types et ON et.id = b.event_type_id
		JOIN booking_answers a ON a.booking_id = b.id
		JOIN event_type_questions q ON q.id = a.question_id AND q.event_type_id = et.id
		WHERE b.created_at >= ? AND b.created_at < ? AND TRIM(a.value) != '' AND `+where+`
		GROUP BY q.id, answer
		ORDER BY et.name COLLATE NOCASE, et.id, q.position, q.id, total DESC, answer`, args...) // #nosec G202 G701 -- interpolation only uses constants and generated placeholders.
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	questions := []dashboardQuestion{}
	for rows.Next() {
		var q dashboardQuestion
		var a dashboardAnswerCount
		if err := rows.Scan(&q.ID, &q.Label, &q.EventTypeID, &q.EventTypeName, &q.Type, &a.Value, &a.Count); err != nil {
			return nil, err
		}
		if len(questions) == 0 || questions[len(questions)-1].ID != q.ID {
			q.Answers = []dashboardAnswerCount{}
			questions = append(questions, q)
		}
		last := &questions[len(questions)-1]
		last.Count += a.Count
		if a.Value != "" {
			last.Answers = append(last.Answers, a)
		}
	}
	return questions, rows.Err()
}

func dashboardRescheduleTrackingSince(ctx context.Context, tx *sql.Tx, loc *time.Location) (string, error) {
	var stamp string
	if err := tx.QueryRowContext(ctx, `
		SELECT strftime('%Y-%m-%dT%H:%M:%SZ', tstamp)
		FROM goose_db_version WHERE version_id = ? AND is_applied = 1 ORDER BY id DESC LIMIT 1`,
		dashboardDataVersion).Scan(&stamp); err != nil {
		return "", err
	}
	at, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return "", err
	}
	return at.In(loc).Format(time.DateOnly), nil
}
