package handler

import (
	"context"
	"database/sql"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// ExportDashboard sends a CSV for the current range and the same scope and filters
// as the Dashboard. The report is assembled before the response so a failed query or
// a slow download cannot leave a partial CSV or block Calnode's SQLite connection.
func (h *Handler) ExportDashboard(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || user.ID == "" {
		h.writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	q := r.URL.Query()
	scope := q.Get("scope")
	if scope == "" {
		scope = "events"
	}
	if scope != "events" && scope != "users" {
		h.writeError(w, http.StatusBadRequest, "scope must be events or users")
		return
	}
	f, err := parseDashboardFilter(q, user, time.Now())
	if err != nil {
		h.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	if ctx.Err() == context.Canceled {
		return
	}
	file, err := os.CreateTemp("", "calnode-analytics-*.csv")
	if err != nil {
		h.dashboardError(w, ctx, err)
		return
	}
	defer func() {
		_ = file.Close()
		_ = os.Remove(file.Name())
	}()
	if err := h.writeDashboardCSV(ctx, file, f, scope); err != nil {
		h.dashboardError(w, ctx, err)
		return
	}
	size, err := file.Seek(0, io.SeekCurrent)
	if err != nil {
		h.dashboardError(w, ctx, err)
		return
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		h.dashboardError(w, ctx, err)
		return
	}
	from, to := f.current.days()
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="calnode-%s-%s-to-%s.csv"`, scope, from, to))
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.Header().Set("Cache-Control", "no-store")
	if _, err := io.Copy(w, file); err != nil && ctx.Err() != context.Canceled {
		h.logger.WarnContext(ctx, "send dashboard export", "error", err)
	}
}

func (h *Handler) writeDashboardCSV(ctx context.Context, dst io.Writer, f dashboardFilter, scope string) error {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	out := csv.NewWriter(dst)
	out.UseCRLF = true
	if scope == "users" {
		err = exportDashboardUsers(ctx, tx, out, f)
	} else {
		err = exportDashboardEvents(ctx, tx, out, f)
	}
	if err != nil {
		return err
	}
	out.Flush()
	if err := out.Error(); err != nil {
		return err
	}
	return tx.Commit()
}

func exportDashboardEvents(ctx context.Context, tx *sql.Tx, out *csv.Writer, f dashboardFilter) error {
	if err := out.Write([]string{
		"Booking ID", "Event type ID", "Event type", "Category", "Hosts", "Status",
		"Created at", "Scheduled start", "Scheduled end", "Duration (minutes)", "Invite response", "Invitee country estimate",
		"Created in range", "Completed in range", "Rescheduled in range", "Reschedule moves in range",
		"Canceled in range", "Accepted in range",
	}); err != nil {
		return err
	}
	return readDashboardBookings(ctx, tx, f, false, func(b dashboardBooking) error {
		a := b.activity(f.current, f.now, b.moves)
		if !a.any() {
			return nil
		}
		slices.SortFunc(b.hosts, sortDashboardOptions)
		hosts := make([]string, 0, len(b.hosts))
		for _, host := range b.hosts {
			hosts = append(hosts, host.Name)
		}
		return out.Write([]string{
			safeDashboardCSVCell(b.id), safeDashboardCSVCell(b.eventType.ID), safeDashboardCSVCell(b.eventType.Name),
			safeDashboardCSVCell(b.category), safeDashboardCSVCell(strings.Join(hosts, ", ")), b.status,
			b.created.In(f.location).Format(time.RFC3339), b.start.In(f.location).Format(time.RFC3339),
			b.end.In(f.location).Format(time.RFC3339), strconv.Itoa(int(b.end.Sub(b.start).Minutes())),
			b.rsvp, dashboardTimezoneCountries[b.bookerTimezone],
			strconv.FormatBool(a.created), strconv.FormatBool(a.completed), strconv.FormatBool(a.rescheduled),
			strconv.Itoa(b.moves), strconv.FormatBool(a.canceled), strconv.FormatBool(a.accepted),
		})
	})
}

func exportDashboardUsers(ctx context.Context, tx *sql.Tx, out *csv.Writer, f dashboardFilter) error {
	users := make(map[string]dashboardUserTotals)
	err := readDashboardBookings(ctx, tx, f, false, func(b dashboardBooking) error {
		a := b.activity(f.current, f.now, b.moves)
		if a.any() {
			countDashboardUsers(users, b.hosts, a)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := out.Write([]string{"User ID", "Host", "Created events", "Completed events", "Rescheduled events", "Canceled events", "Accepted invites"}); err != nil {
		return err
	}
	all := make([]dashboardUserTotals, 0, len(users))
	for _, total := range users {
		all = append(all, total)
	}
	slices.SortFunc(all, func(a, b dashboardUserTotals) int {
		return sortDashboardOptions(a.dashboardOption, b.dashboardOption)
	})
	for _, u := range all {
		if err := out.Write([]string{
			safeDashboardCSVCell(u.ID), safeDashboardCSVCell(u.Name),
			strconv.Itoa(u.created), strconv.Itoa(u.completed), strconv.Itoa(u.rescheduled),
			strconv.Itoa(u.canceled), strconv.Itoa(u.accepted),
		}); err != nil {
			return err
		}
	}
	return nil
}

// Spreadsheet applications evaluate formula-like input even in CSV-quoted cells.
// Prefix user-controlled cells with an apostrophe when they could be treated as one.
func safeDashboardCSVCell(raw string) string {
	trimmed := strings.TrimLeftFunc(raw, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || r == '\uFEFF'
	})
	if trimmed != "" && strings.ContainsRune("=+-@＝＋－＠", []rune(trimmed)[0]) ||
		strings.HasPrefix(raw, "\t") || strings.HasPrefix(raw, "\r") || strings.HasPrefix(raw, "\n") {
		return "'" + raw
	}
	return raw
}
