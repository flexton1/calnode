package handler

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	dashboardDefaultDays = 30
	dashboardMaxDays     = 366
	dashboardDataVersion = 87
)

type dashboardWindow struct {
	from, until       time.Time
	fromDay, untilDay time.Time // Civil date labels and calendar arithmetic in UTC.
}

func (w dashboardWindow) includes(t time.Time) bool {
	return !t.Before(w.from) && t.Before(w.until)
}

func (w dashboardWindow) days() (string, string) {
	return w.fromDay.Format(time.DateOnly), w.untilDay.AddDate(0, 0, -1).Format(time.DateOnly)
}

func newDashboardWindow(fromDay, untilDay time.Time, loc *time.Location) dashboardWindow {
	return dashboardWindow{
		from: dashboardLocalBoundary(fromDay, loc), until: dashboardLocalBoundary(untilDay, loc),
		fromDay: fromDay, untilDay: untilDay,
	}
}

// dashboardLocalBoundary finds the first real instant on or after the requested
// civil date. Constructing midnight directly in loc can land on the previous date
// when the clocks jump forward at midnight, or stall date iteration on a skipped day.
func dashboardLocalBoundary(day time.Time, loc *time.Location) time.Time {
	// Start outside the range of UTC offsets. Within each time zone interval,
	// translating the civil midnight by its offset produces that interval's bound.
	for lower := day.Add(-48 * time.Hour); ; {
		local := lower.In(loc)
		_, offset := local.Zone()
		_, end := local.ZoneBounds()
		boundary := day.Add(-time.Duration(offset) * time.Second)
		if boundary.Before(lower) {
			boundary = lower
		}
		if end.IsZero() || boundary.Before(end) {
			return boundary
		}
		lower = end
	}
}

type dashboardFilter struct {
	current, prior                   dashboardWindow
	now                              time.Time
	location                         *time.Location
	viewerID                         string // Empty only for admins.
	categories, events, hosts, teams []string
}

func parseDashboardFilter(q url.Values, user AuthUser, now time.Time) (dashboardFilter, error) {
	f := dashboardFilter{now: now}
	if !user.IsAdmin {
		f.viewerID = user.ID
	}
	loc := time.UTC
	if user.IANATZ != "" && user.IANATZ != "Local" {
		if viewerLoc, err := time.LoadLocation(user.IANATZ); err == nil {
			loc = viewerLoc
		}
	}
	if tz := q.Get("timezone"); tz != "" {
		requested, err := time.LoadLocation(tz)
		if err != nil || tz == "Local" {
			return f, fmt.Errorf("timezone must be an IANA time zone")
		}
		loc = requested
	}
	f.location = loc
	year, month, day := now.In(loc).Date()
	today := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	count := dashboardDefaultDays
	from := today.AddDate(0, 0, -(count - 1))
	last := today
	if rawFrom, rawTo := q.Get("from"), q.Get("to"); rawFrom != "" || rawTo != "" {
		fromUTC, fromErr := time.Parse(time.DateOnly, rawFrom)
		toUTC, toErr := time.Parse(time.DateOnly, rawTo)
		if fromErr != nil || toErr != nil {
			return f, fmt.Errorf("from and to must both be YYYY-MM-DD")
		}
		count = int(toUTC.Sub(fromUTC)/(24*time.Hour)) + 1
		if count < 1 || count > dashboardMaxDays {
			return f, fmt.Errorf("date range must be between 1 and %d days", dashboardMaxDays)
		}
		from = fromUTC
		last = toUTC
	}
	f.current = newDashboardWindow(from, last.AddDate(0, 0, 1), loc)
	f.prior = newDashboardWindow(from.AddDate(0, 0, -count), from, loc)

	for _, filter := range []struct {
		name string
		dest *[]string
	}{
		{"category_id", &f.categories},
		{"event_type_id", &f.events},
		{"host_id", &f.hosts},
		{"team_id", &f.teams},
	} {
		values := q[filter.name]
		if len(values) > 100 {
			return f, fmt.Errorf("%s supports up to 100 selections", filter.name)
		}
		for _, value := range values {
			if len(value) > 128 {
				return f, fmt.Errorf("invalid %s", filter.name)
			}
			if value != "" && !slices.Contains(*filter.dest, value) {
				*filter.dest = append(*filter.dest, value)
			}
		}
	}
	return f, nil
}

const dashboardBookedHosts = `SELECT b.host_id UNION SELECT user_id FROM booking_hosts WHERE booking_id = b.id`

// hostWhere applies user and team selections to the same host. Calnode teams group
// users, so memberships reflect the current team assignment of a booked host.
// Members can only see their own analytics, including within a collective booking.
func (f dashboardFilter) hostWhere() (string, []any) {
	parts := []string{"1 = 1"}
	var args []any
	if f.viewerID != "" {
		parts = append(parts, "u.id = ?")
		args = append(args, f.viewerID)
	}
	if len(f.hosts) != 0 {
		parts = append(parts, "u.id IN ("+placeholders(len(f.hosts))+")")
		args = appendDashboardIDs(args, f.hosts)
	}
	if len(f.teams) != 0 {
		parts = append(parts, `EXISTS (SELECT 1 FROM team_members tm WHERE tm.user_id = u.id AND tm.team_id IN (`+placeholders(len(f.teams))+`))`)
		args = appendDashboardIDs(args, f.teams)
	}
	return strings.Join(parts, " AND "), args
}

func appendDashboardIDs(args []any, ids []string) []any {
	for _, id := range ids {
		args = append(args, id)
	}
	return args
}

func (f dashboardFilter) bookingWhere() (string, []any) {
	// Count only successful bookings. Checkout can fail before the provider stamps
	// the hold as pending. A manage token distinguishes a booker cancellation that
	// used the same wording after a confirmation.
	parts := []string{`b.payment_status != 'pending'`,
		`(b.status != 'cancelled' OR b.payment_status != 'none'
		  OR COALESCE(b.cancellation_reason, '') NOT IN (?, ?)
		  OR EXISTS (SELECT 1 FROM booking_manage_tokens tok WHERE tok.booking_id = b.id))`,
	}
	args := []any{cancelPaymentUnavailable, cancelCheckoutFailed}
	if len(f.categories) != 0 {
		parts = append(parts, "COALESCE(et.category_id, 'uncategorized') IN ("+placeholders(len(f.categories))+")")
		args = appendDashboardIDs(args, f.categories)
	}
	if len(f.events) != 0 {
		parts = append(parts, "b.event_type_id IN ("+placeholders(len(f.events))+")")
		args = appendDashboardIDs(args, f.events)
	}
	if f.viewerID != "" || len(f.hosts) != 0 || len(f.teams) != 0 {
		hostWhere, hostArgs := f.hostWhere()
		parts = append(parts, "EXISTS (SELECT 1 FROM users u WHERE u.id IN ("+dashboardBookedHosts+") AND "+hostWhere+")")
		args = append(args, hostArgs...)
	}
	return strings.Join(parts, " AND "), args
}

// The stored UTC RFC3339 stamps may include fractions. Their whole-second prefix
// sorts before both forms at the same instant ("...:00Z" and "...:00.5Z"), so an
// inclusive lower and exclusive upper bound on the prefix handle either form.
func dashboardSQLBoundary(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05")
}
