package handler

import (
	"cmp"
	"context"
	"database/sql"
	"net/http"
	"slices"
	"strings"
	"time"
)

type dashboardMetric struct {
	Count    int `json:"count"`
	Previous int `json:"previous"`
}

type dashboardMetrics struct {
	Created     dashboardMetric `json:"created"`
	Completed   dashboardMetric `json:"completed"`
	Rescheduled dashboardMetric `json:"rescheduled"`
	Canceled    dashboardMetric `json:"canceled"`
	Accepted    dashboardMetric `json:"accepted"`
}

type dashboardCount struct {
	dashboardOption
	Count int `json:"count"`
}

type dashboardTrendPoint struct {
	Date  string `json:"date"`
	Count int    `json:"count"`
}

type dashboardDuration struct {
	Minutes int `json:"minutes"`
	Count   int `json:"count"`
}

type dashboardHour struct {
	Hour  int `json:"hour"`
	Count int `json:"count"`
}

type dashboardWeekday struct {
	Day   int             `json:"day"`
	Count int             `json:"count"`
	Hours []dashboardHour `json:"hours"`
}

type dashboardRSVP struct {
	Status string `json:"status"`
	Count  int    `json:"count"`
}

type dashboardCountry struct {
	Code  string `json:"code"`
	Count int    `json:"count"`
}

type dashboardReport struct {
	From                    string                 `json:"from"`
	To                      string                 `json:"to"`
	PriorFrom               string                 `json:"prior_from"`
	PriorTo                 string                 `json:"prior_to"`
	Timezone                string                 `json:"timezone"`
	RescheduleTrackingSince string                 `json:"reschedule_tracking_since"`
	Metrics                 dashboardMetrics       `json:"metrics"`
	CompletedTrend          []dashboardTrendPoint  `json:"completed_trend"`
	Durations               []dashboardDuration    `json:"durations"`
	EventTypes              []dashboardCount       `json:"event_types"`
	Weekdays                []dashboardWeekday     `json:"weekdays"`
	HostsMost               []dashboardCount       `json:"hosts_most"`
	HostsLeast              []dashboardCount       `json:"hosts_least"`
	RSVP                    []dashboardRSVP        `json:"rsvp"`
	Countries               []dashboardCountry     `json:"countries"`
	Questions               []dashboardQuestion    `json:"questions"`
	FilterOptions           dashboardFilterOptions `json:"filter_options"`
}

type dashboardActivity struct {
	created, completed, rescheduled, canceled, accepted bool
}

func (b dashboardBooking) activity(w dashboardWindow, now time.Time, moves int) dashboardActivity {
	created := w.includes(b.created)
	return dashboardActivity{
		created:     created,
		completed:   b.status == "confirmed" && !b.end.After(now) && w.includes(b.end),
		rescheduled: moves > 0,
		canceled:    b.status == "cancelled" && w.includes(b.start),
		accepted:    created && b.rsvp == "accepted",
	}
}

func (a dashboardActivity) any() bool {
	return a.created || a.completed || a.rescheduled || a.canceled
}

type dashboardTotals struct {
	created, completed, rescheduled, canceled, accepted int
}

func (t *dashboardTotals) add(a dashboardActivity) {
	if a.created {
		t.created++
	}
	if a.completed {
		t.completed++
	}
	if a.rescheduled {
		t.rescheduled++
	}
	if a.canceled {
		t.canceled++
	}
	if a.accepted {
		t.accepted++
	}
}

func (t dashboardTotals) compare(prior dashboardTotals) dashboardMetrics {
	return dashboardMetrics{
		Created:     dashboardMetric{t.created, prior.created},
		Completed:   dashboardMetric{t.completed, prior.completed},
		Rescheduled: dashboardMetric{t.rescheduled, prior.rescheduled},
		Canceled:    dashboardMetric{t.canceled, prior.canceled},
		Accepted:    dashboardMetric{t.accepted, prior.accepted},
	}
}

type dashboardUserTotals struct {
	dashboardOption
	dashboardTotals
}

func countDashboardUsers(users map[string]dashboardUserTotals, hosts []dashboardOption, activity dashboardActivity) {
	for _, host := range hosts {
		total := users[host.ID]
		total.dashboardOption = host
		total.add(activity)
		users[host.ID] = total
	}
}

func sortDashboardCounts(counts []dashboardCount, descending bool) {
	slices.SortFunc(counts, func(a, b dashboardCount) int {
		if a.Count != b.Count {
			if descending {
				return cmp.Compare(b.Count, a.Count)
			}
			return cmp.Compare(a.Count, b.Count)
		}
		return sortDashboardOptions(a.dashboardOption, b.dashboardOption)
	})
}

func sortDashboardOptions(a, b dashboardOption) int {
	if names := cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); names != 0 {
		return names
	}
	return cmp.Compare(a.ID, b.ID)
}

func getDashboardReport(ctx context.Context, tx *sql.Tx, f dashboardFilter) (dashboardReport, error) {
	var report dashboardReport
	report.From, report.To = f.current.days()
	report.PriorFrom, report.PriorTo = f.prior.days()
	report.Timezone = f.location.String()
	var current, prior dashboardTotals
	users := make(map[string]dashboardUserTotals)
	events := make(map[string]dashboardCount)
	rsvp := make(map[string]int)
	countries := make(map[string]int)
	trend := make(map[string]int)
	durations := make(map[int]int)
	var weekdays [7][24]int
	err := readDashboardBookings(ctx, tx, f, true, func(b dashboardBooking) error {
		a := b.activity(f.current, f.now, b.moves)
		current.add(a)
		prior.add(b.activity(f.prior, f.now, b.priorMoves))
		if a.created {
			rsvp[b.rsvp]++
			countries[dashboardTimezoneCountries[b.bookerTimezone]]++
		}
		if a.completed {
			countDashboardUsers(users, b.hosts, a)
			trend[b.end.In(f.location).Format(time.DateOnly)]++
			durations[int(b.end.Sub(b.start).Minutes())]++
			counter := events[b.eventType.ID]
			counter.dashboardOption = b.eventType
			counter.Count++
			events[b.eventType.ID] = counter
			slot := b.start.In(f.location)
			weekday := (int(slot.Weekday()) + 6) % 7 // Monday first.
			weekdays[weekday][slot.Hour()]++
		}
		return nil
	})
	if err != nil {
		return report, err
	}
	report.Metrics = current.compare(prior)
	for day := f.current.fromDay; day.Before(f.current.untilDay); day = day.AddDate(0, 0, 1) {
		date := day.Format(time.DateOnly)
		report.CompletedTrend = append(report.CompletedTrend, dashboardTrendPoint{Date: date, Count: trend[date]})
	}
	report.Durations = make([]dashboardDuration, 0, len(durations))
	for minutes, count := range durations {
		report.Durations = append(report.Durations, dashboardDuration{Minutes: minutes, Count: count})
	}
	slices.SortFunc(report.Durations, func(a, b dashboardDuration) int { return cmp.Compare(a.Minutes, b.Minutes) })
	report.EventTypes = make([]dashboardCount, 0, len(events))
	for _, e := range events {
		report.EventTypes = append(report.EventTypes, e)
	}
	sortDashboardCounts(report.EventTypes, true)

	for day, hours := range weekdays {
		weekday := dashboardWeekday{Day: day + 1, Hours: make([]dashboardHour, 0, len(hours))}
		for hour, count := range hours {
			weekday.Count += count
			weekday.Hours = append(weekday.Hours, dashboardHour{Hour: hour, Count: count})
		}
		report.Weekdays = append(report.Weekdays, weekday)
	}
	report.HostsMost = make([]dashboardCount, 0, len(users))
	report.HostsLeast = make([]dashboardCount, 0, len(users))
	for _, user := range users {
		count := dashboardCount{dashboardOption: user.dashboardOption, Count: user.completed}
		report.HostsMost = append(report.HostsMost, count)
		report.HostsLeast = append(report.HostsLeast, count)
	}
	sortDashboardCounts(report.HostsMost, true)
	sortDashboardCounts(report.HostsLeast, false)
	report.HostsMost = report.HostsMost[:min(10, len(report.HostsMost))]
	report.HostsLeast = report.HostsLeast[:min(10, len(report.HostsLeast))]
	for _, status := range []string{"accepted", "tentative", "declined", "needs-action"} {
		report.RSVP = append(report.RSVP, dashboardRSVP{Status: status, Count: rsvp[status]})
	}
	report.Countries = make([]dashboardCountry, 0, len(countries))
	for code, count := range countries {
		report.Countries = append(report.Countries, dashboardCountry{Code: code, Count: count})
	}
	slices.SortFunc(report.Countries, func(a, b dashboardCountry) int {
		if a.Count != b.Count {
			return cmp.Compare(b.Count, a.Count)
		}
		return cmp.Compare(a.Code, b.Code)
	})
	if report.Questions, err = readDashboardQuestions(ctx, tx, f); err != nil {
		return report, err
	}
	if report.FilterOptions, err = readDashboardOptions(ctx, tx, f.viewerID); err != nil {
		return report, err
	}
	report.RescheduleTrackingSince, err = dashboardRescheduleTrackingSince(ctx, tx, f.location)
	return report, err
}

// GetDashboard returns scheduling analytics for the current and preceding periods.
func (h *Handler) GetDashboard(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || user.ID == "" {
		h.writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	f, err := parseDashboardFilter(r.URL.Query(), user, time.Now())
	if err != nil {
		h.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		h.dashboardError(w, ctx, err)
		return
	}
	defer tx.Rollback() //nolint:errcheck
	report, err := getDashboardReport(ctx, tx, f)
	if err != nil {
		h.dashboardError(w, ctx, err)
		return
	}
	if err := tx.Commit(); err != nil {
		h.dashboardError(w, ctx, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	h.writeJSON(w, http.StatusOK, report)
}

func (h *Handler) dashboardError(w http.ResponseWriter, ctx context.Context, err error) {
	if ctx.Err() == context.Canceled {
		return
	}
	h.logger.ErrorContext(ctx, "dashboard analytics", "error", err)
	h.writeError(w, http.StatusInternalServerError, "could not load analytics")
}
