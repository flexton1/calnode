package handler

import (
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/calnode/calnode/internal/db"
)

const dashboardTestRange = "from=2026-03-08&to=2026-03-10&timezone=America%2FNew_York"

func setupDashboardTest(t testing.TB) (*Handler, *sql.DB) {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "dashboard.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := db.Migrate(database); err != nil {
		t.Fatal(err)
	}
	statements := []string{
		`INSERT INTO users (id,email,name) VALUES
			('owner','owner@example.test','Owner'),
			('member','member@example.test','Team host'),
			('other','other@example.test','Other host')`,
		`INSERT INTO teams (id,name,slug) VALUES ('team','Sales','sales-team'),('team-other','Other','other-team')`,
		`INSERT INTO team_members (id,team_id,user_id) VALUES ('tm','team','member'),('tm2','team-other','other')`,
		`INSERT INTO event_type_categories (id,name) VALUES ('sales','Sales')`,
		`INSERT INTO event_types (id,user_id,slug,name,duration_minutes,category_id) VALUES
			('demo','owner','demo','=2+2',30,'sales'),('intro','other','intro','Introduction',60,NULL)`,
		`INSERT INTO bookings (id,event_type_id,host_id,start_at,end_at,created_at,status,payment_status) VALUES
			('b-complete','demo','owner','2026-03-08T14:00:00Z','2026-03-08T14:30:00Z','2026-03-08T05:00:00.000Z','confirmed','none'),
			('b-prior','demo','owner','2026-03-07T16:00:00Z','2026-03-07T16:30:00Z','2026-03-06T14:00:00Z','confirmed','none'),
			('b-other','intro','other','2026-03-09T16:00:00Z','2026-03-09T17:00:00Z','2026-03-08T06:00:00Z','confirmed','none'),
			('b-future','demo','owner','2050-01-01T12:00:00Z','2050-01-01T12:30:00Z','2026-03-09T06:00:00Z','confirmed','none'),
			('b-canceled','demo','owner','2026-03-08T05:00:00.500Z','2026-03-08T05:30:00.500Z','2026-03-08T04:59:59.999Z','cancelled','none'),
			('b-pending','demo','owner','2026-03-08T18:00:00Z','2026-03-08T18:30:00Z','2026-03-08T08:00:00Z','cancelled','pending'),
			('b-after','demo','owner','2026-03-11T05:00:00Z','2026-03-11T05:30:00Z','2026-03-11T04:00:00Z','confirmed','none')`,
		`INSERT INTO bookings (id,event_type_id,host_id,start_at,end_at,created_at,status,cancellation_reason) VALUES
			('b-checkout','demo','owner','2026-03-09T15:00:00Z','2026-03-09T15:30:00Z','2026-03-08T08:00:00Z','cancelled','checkout failed'),
			('b-unavailable','demo','owner','2026-03-09T16:00:00Z','2026-03-09T16:30:00Z','2026-03-08T08:00:00Z','cancelled','payments unavailable')`,
		`INSERT INTO booking_hosts (id,booking_id,user_id) VALUES ('seat','b-complete','member')`,
		`INSERT INTO booking_attendees (id,booking_id,name,email,iana_timezone,is_organizer,rsvp_status) VALUES
			('a-us','b-complete','Test','us@example.test','America/New_York',1,'accepted'),
			('a-gb','b-other','Test','uk@example.test','GB',1,'tentative'),
			('a-cancel','b-canceled','Test','declined@example.test','Etc/UTC',1,'declined'),
			('a-secondary','b-complete','Secondary','secondary@example.test','Asia/Dubai',0,'declined')`,
		`INSERT INTO event_type_questions (id,event_type_id,label,type,position,options) VALUES
			('q-select','demo','Company size','select',0,'["Small", "Large"]'),
			('q-text','demo','Tell us more','text',1,NULL),
			('q-phone','demo','Contact number','phone',2,NULL),
			('q-other','intro','Department','select',0,'["Sales", "Marketing"]')`,
		`INSERT INTO booking_answers (id,booking_id,question_id,value) VALUES
			('ans1','b-complete','q-select','Small'), ('ans2','b-future','q-select','Small'),
			('ans3','b-complete','q-text','A private note'), ('ans4','b-complete','q-phone','+15555555555'),
			('ans5','b-other','q-other','Sales'), ('ans6','b-canceled','q-select','Large')`,
		`INSERT INTO booking_reschedules (booking_id,moved_at) VALUES
			('b-complete','2026-03-08T05:00:00Z'),('b-complete','2026-03-10T17:00:00Z'),
			('b-complete','2026-03-06T16:00:00Z'),('b-prior','2026-03-06T16:00:00Z'),
			('b-complete','2026-03-11T04:00:00Z')`,
	}
	for _, query := range statements {
		if _, err := database.Exec(query); err != nil {
			t.Fatalf("fixture failed: %v\n%s", err, query)
		}
	}
	return New(database, slog.New(slog.NewTextHandler(io.Discard, nil))), database
}

func dashboardRequest(user AuthUser, path, query string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, path+"?"+query, nil)
	return req.WithContext(context.WithValue(req.Context(), ctxKeyUser, user))
}

func TestDashboardStopsWhenCallerCancels(t *testing.T) {
	h, _ := setupDashboardTest(t)
	for _, endpoint := range []struct {
		path  string
		serve http.HandlerFunc
	}{
		{"/v1/analytics/dashboard", h.GetDashboard},
		{"/v1/analytics/dashboard/export", h.ExportDashboard},
	} {
		t.Run(endpoint.path, func(t *testing.T) {
			req := dashboardRequest(AuthUser{ID: "owner", IsAdmin: true}, endpoint.path, dashboardTestRange)
			ctx, cancel := context.WithCancel(req.Context())
			cancel()
			response := httptest.NewRecorder()
			endpoint.serve(response, req.WithContext(ctx))
			if response.Result().StatusCode >= 400 || response.Body.Len() != 0 {
				t.Fatalf("canceled request wrote status %d and body %q", response.Code, response.Body.String())
			}
		})
	}
}

func loadDashboardTest(t *testing.T, h *Handler, user AuthUser, extra string) dashboardReport {
	t.Helper()
	w := httptest.NewRecorder()
	h.GetDashboard(w, dashboardRequest(user, "/v1/analytics/dashboard", dashboardTestRange+extra))
	if w.Code != http.StatusOK {
		t.Fatalf("dashboard failed: %d %s", w.Code, w.Body.String())
	}
	var report dashboardReport
	if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	return report
}

func TestDashboardReportsMetricsAndBreakdowns(t *testing.T) {
	h, _ := setupDashboardTest(t)
	report := loadDashboardTest(t, h, AuthUser{ID: "owner", IsAdmin: true}, "")
	want := dashboardMetrics{
		Created: dashboardMetric{3, 2}, Completed: dashboardMetric{2, 1},
		Rescheduled: dashboardMetric{1, 2}, Canceled: dashboardMetric{1, 0}, Accepted: dashboardMetric{1, 0},
	}
	if report.Metrics != want || report.PriorFrom != "2026-03-05" || report.PriorTo != "2026-03-07" || report.RescheduleTrackingSince == "" {
		t.Errorf("metrics or dates: got %+v, range %s to %s, tracking %s", report.Metrics, report.PriorFrom, report.PriorTo, report.RescheduleTrackingSince)
	}
	wantTrend := []dashboardTrendPoint{{"2026-03-08", 1}, {"2026-03-09", 1}, {"2026-03-10", 0}}
	if !slices.Equal(report.CompletedTrend, wantTrend) {
		t.Errorf("trend = %+v, want %+v", report.CompletedTrend, wantTrend)
	}
	if !slices.Equal(report.Durations, []dashboardDuration{{30, 1}, {60, 1}}) || len(report.EventTypes) != 2 {
		t.Errorf("durations or events: %+v %+v", report.Durations, report.EventTypes)
	}
	if len(report.Weekdays) != 7 || report.Weekdays[6].Hours[10].Count != 1 || report.Weekdays[0].Hours[12].Count != 1 {
		t.Errorf("weekdays should reflect New York wall time: %+v", report.Weekdays)
	}
	if len(report.HostsMost) != 3 || len(report.HostsLeast) != 3 || report.HostsMost[0].Count != 1 {
		t.Errorf("host rankings should include the collective host once: %+v %+v", report.HostsMost, report.HostsLeast)
	}
	wantCountries := []dashboardCountry{{"", 1}, {"GB", 1}, {"US", 1}}
	wantRSVP := []dashboardRSVP{{"accepted", 1}, {"tentative", 1}, {"declined", 0}, {"needs-action", 1}}
	if !slices.Equal(report.Countries, wantCountries) || !slices.Equal(report.RSVP, wantRSVP) {
		t.Errorf("organizer data: %+v %+v", report.Countries, report.RSVP)
	}
	var foundSelect, foundPrivate bool
	for _, q := range report.Questions {
		switch q.ID {
		case "q-select":
			foundSelect = q.Count == 2 && slices.Equal(q.Answers, []dashboardAnswerCount{{"Small", 2}})
		case "q-text":
			foundPrivate = q.Count == 1 && len(q.Answers) == 0
		case "q-phone":
			if q.Count != 1 || len(q.Answers) > 0 {
				t.Errorf("phone answer tally exposed a value: %+v", q)
			}
		}
	}
	if !foundSelect || !foundPrivate {
		t.Errorf("question tallies: %+v", report.Questions)
	}
}

func TestDashboardFiltersAndMemberVisibility(t *testing.T) {
	h, _ := setupDashboardTest(t)
	admin := AuthUser{ID: "owner", IsAdmin: true}
	member := AuthUser{ID: "member"}
	for _, test := range []struct {
		extra                     string
		viewer                    AuthUser
		wantCreated, wantComplete int
	}{
		{"&category_id=sales", admin, 2, 1},
		{"&category_id=uncategorized", admin, 1, 1},
		{"&category_id=sales&category_id=uncategorized", admin, 3, 2},
		{"&event_type_id=intro", admin, 1, 1},
		{"&host_id=member", admin, 1, 1},
		{"&team_id=team", admin, 1, 1},
		{"&team_id=team&host_id=owner", admin, 0, 0},
		{"", member, 1, 1},
		{"&host_id=other&team_id=team-other", member, 0, 0},
	} {
		t.Run(test.viewer.ID+test.extra, func(t *testing.T) {
			report := loadDashboardTest(t, h, test.viewer, test.extra)
			if report.Metrics.Created.Count != test.wantCreated || report.Metrics.Completed.Count != test.wantComplete {
				t.Errorf("counts = %+v, want %d created, %d completed", report.Metrics, test.wantCreated, test.wantComplete)
			}
			if !test.viewer.IsAdmin {
				if len(report.FilterOptions.Hosts) != 1 || report.FilterOptions.Hosts[0].ID != "member" ||
					len(report.FilterOptions.EventTypes) != 1 || report.FilterOptions.EventTypes[0].ID != "demo" ||
					len(report.FilterOptions.Teams) != 1 || report.FilterOptions.Teams[0].ID != "team" {
					t.Errorf("out-of-scope filter options: %+v", report.FilterOptions)
				}
				for _, host := range report.HostsMost {
					if host.ID != "member" {
						t.Errorf("out-of-scope host: %+v", host)
					}
				}
			}
		})
	}
}

func TestDashboardMemberFilterOptionsIncludeLegacyPrimaryBookings(t *testing.T) {
	h, database := setupDashboardTest(t)
	for _, query := range []string{
		`INSERT INTO event_types (id, user_id, slug, name, duration_minutes) VALUES
		 ('legacy', 'other', 'legacy', 'Legacy booking', 30),
		 ('assigned', 'other', 'assigned', 'Configured host only', 30),
		 ('owned', 'member', 'owned', 'Owned event type only', 30)`,
		`INSERT INTO bookings (id, event_type_id, host_id, start_at, end_at, created_at, status)
		 VALUES ('legacy-booking', 'legacy', 'member', '2020-01-01T10:00:00Z', '2020-01-01T10:30:00Z', '2020-01-01T09:00:00Z', 'cancelled')`,
		`INSERT INTO event_type_hosts (id, event_type_id, user_id) VALUES ('assignment', 'assigned', 'member')`,
	} {
		if _, err := database.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	report := loadDashboardTest(t, h, AuthUser{ID: "member"}, "")
	want := []dashboardOption{
		{ID: "demo", Name: "=2+2"},
		{ID: "assigned", Name: "Configured host only"},
		{ID: "legacy", Name: "Legacy booking"},
		{ID: "owned", Name: "Owned event type only"},
	}
	if !slices.Equal(report.FilterOptions.EventTypes, want) {
		t.Fatalf("event type options = %+v, want %+v", report.FilterOptions.EventTypes, want)
	}
}

func TestDashboardRequiresAuthenticatedUser(t *testing.T) {
	h, _ := setupDashboardTest(t)
	for _, endpoint := range []struct {
		path   string
		handle http.HandlerFunc
	}{
		{"/v1/analytics/dashboard", h.GetDashboard},
		{"/v1/analytics/dashboard/export", h.ExportDashboard},
	} {
		for _, request := range []*http.Request{
			httptest.NewRequest(http.MethodGet, endpoint.path, nil),
			dashboardRequest(AuthUser{IsAdmin: true}, endpoint.path, ""),
		} {
			res := httptest.NewRecorder()
			endpoint.handle(res, request)
			if res.Code != http.StatusUnauthorized {
				t.Errorf("%s without a valid caller = %d, want %d", endpoint.path, res.Code, http.StatusUnauthorized)
			}
		}
	}
}

func TestDashboardQuestionTypeChangesKeepExistingAnswersPrivate(t *testing.T) {
	h, database := setupDashboardTest(t)
	for _, edit := range []string{
		`UPDATE event_type_questions SET type = 'select', options = '["Expected choice"]' WHERE id = 'q-text'`,
		`UPDATE event_type_questions SET type = 'checkbox' WHERE id = 'q-phone'`,
		`INSERT INTO booking_answers (id,booking_id,question_id,value) VALUES ('ans-ticked','b-future','q-phone','TRUE')`,
	} {
		if _, err := database.Exec(edit); err != nil {
			t.Fatal(err)
		}
	}
	report := loadDashboardTest(t, h, AuthUser{ID: "owner", IsAdmin: true}, "")
	for _, q := range report.Questions {
		switch q.ID {
		case "q-text":
			if q.Count != 1 || len(q.Answers) != 0 {
				t.Errorf("old text answer should only affect the tally: %+v", q)
			}
		case "q-phone":
			if q.Count != 2 || !slices.Equal(q.Answers, []dashboardAnswerCount{{"yes", 1}}) {
				t.Errorf("only the known checkbox value should be displayed: %+v", q)
			}
		}
	}
}

func TestDashboardExportsScopedEventsAndUsers(t *testing.T) {
	h, _ := setupDashboardTest(t)
	member := AuthUser{ID: "member"}
	for _, scope := range []string{"events", "users"} {
		t.Run(scope, func(t *testing.T) {
			w := httptest.NewRecorder()
			query := dashboardTestRange + "&scope=" + scope + "&category_id=sales"
			h.ExportDashboard(w, dashboardRequest(member, "/v1/analytics/dashboard/export", query))
			if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Disposition"), "calnode-"+scope) {
				t.Fatalf("CSV response: %d %s", w.Code, w.Body.String())
			}
			records, err := csv.NewReader(w.Body).ReadAll()
			if err != nil || len(records) != 2 {
				t.Fatalf("want header and one data row: %+v %v", records, err)
			}
			if scope == "events" {
				if row := records[1]; row[0] != "b-complete" || row[2] != "'=2+2" || row[4] != "Team host" || row[15] != "2" || row[17] != "true" {
					t.Fatalf("unexpected event CSV row: %+v", row)
				}
			} else if want := []string{"member", "Team host", "1", "1", "1", "0", "1"}; !slices.Equal(records[1], want) {
				t.Fatalf("user CSV row = %+v, want %+v", records[1], want)
			}
		})
	}
}

func TestDashboardDateDefaultsAndValidation(t *testing.T) {
	now := time.Date(2026, 3, 8, 2, 0, 0, 0, time.UTC)
	f, err := parseDashboardFilter(url.Values{}, AuthUser{ID: "member", IANATZ: "America/New_York"}, now)
	if from, to := f.current.days(); err != nil || from != "2026-02-06" || to != "2026-03-07" || f.viewerID != "member" {
		t.Fatalf("default window = %s to %s, viewer %q, error %v", from, to, f.viewerID, err)
	}
	f, err = parseDashboardFilter(url.Values{"from": {"2026-03-08"}, "to": {"2026-03-08"}, "timezone": {"America/New_York"}}, AuthUser{IsAdmin: true}, now)
	if err != nil || f.current.until.Sub(f.current.from) != 23*time.Hour || f.prior.until.Sub(f.prior.from) != 24*time.Hour {
		t.Fatalf("DST windows are not calendar days: %+v (%v)", f, err)
	}
	f, err = parseDashboardFilter(url.Values{"from": {"2011-12-30"}, "to": {"2011-12-30"}, "timezone": {"Pacific/Apia"}}, AuthUser{IsAdmin: true}, now)
	from, to := f.current.days()
	if err != nil || from != "2011-12-30" || to != from || !f.current.from.Equal(f.current.until) {
		t.Fatalf("skipped civil date should retain its label and contain no instants: %+v (%v)", f, err)
	}
	for _, query := range []string{
		"from=2026-03-01",
		"from=2026-02-30&to=2026-03-01",
		"from=2026-03-02&to=2026-03-01",
		"from=2025-01-01&to=2026-03-01",
		"timezone=Local",
		"timezone=Invalid/Timezone",
	} {
		q, err := url.ParseQuery(query)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parseDashboardFilter(q, AuthUser{}, now); err == nil {
			t.Errorf("invalid query accepted: %s", query)
		}
	}
}

func TestDashboardRescheduleTrackingIsTransactional(t *testing.T) {
	_, database := setupDashboardTest(t)
	count := func(want int) {
		t.Helper()
		var n int
		if err := database.QueryRow(`SELECT COUNT(*) FROM booking_reschedules WHERE booking_id = 'b-future'`).Scan(&n); err != nil || n != want {
			t.Fatalf("booking history = %d, want %d (%v)", n, want, err)
		}
	}
	for _, query := range []string{
		`UPDATE bookings SET status = 'confirmed' WHERE id = 'b-future'`,
		`UPDATE bookings SET start_at = start_at, end_at = end_at WHERE id = 'b-future'`,
	} {
		if _, err := database.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	count(0)
	move := `UPDATE bookings SET start_at = '2050-01-01T13:00:00Z', end_at = '2050-01-01T13:30:00Z' WHERE id = 'b-future'`
	tx, err := database.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(move); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	count(0)
	if _, err := database.Exec(move); err != nil {
		t.Fatal(err)
	}
	count(1)
	if _, err := database.Exec(`DELETE FROM bookings WHERE id = 'b-future'`); err != nil {
		t.Fatal(err)
	}
	count(0)
}

func BenchmarkDashboardMemberFilterOptions(b *testing.B) {
	_, database := setupDashboardTest(b)
	for _, query := range []string{
		`WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i < 40)
		 INSERT INTO event_types (id, user_id, slug, name, duration_minutes)
		 SELECT 'history-et-' || i, 'other', 'history-et-' || i, 'Historical event type ' || i, 30 FROM seq`,
		`WITH RECURSIVE seq(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM seq WHERE i < 39999)
		 INSERT INTO bookings (id, event_type_id, host_id, start_at, end_at, created_at, status)
		 SELECT 'history-b-' || i, 'history-et-' || (i % 40 + 1), 'other',
		        '2020-01-01T10:00:00Z', '2020-01-01T10:30:00Z', '2020-01-01T09:00:00Z', 'cancelled' FROM seq`,
	} {
		if _, err := database.Exec(query); err != nil {
			b.Fatal(err)
		}
	}
	tx, err := database.Begin()
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = tx.Rollback() })
	for b.Loop() {
		options, err := readDashboardOptions(b.Context(), tx, "member")
		if err != nil || len(options.EventTypes) != 1 || options.EventTypes[0].ID != "demo" {
			b.Fatalf("wrong event types for member: %+v, %v", options.EventTypes, err)
		}
	}
}

func BenchmarkDashboardWideReport(b *testing.B) {
	_, database := setupDashboardTest(b)
	if _, err := database.Exec(`
		WITH RECURSIVE seq(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM seq WHERE i < 11999)
		INSERT INTO bookings (id, event_type_id, host_id, start_at, end_at, created_at, status)
		SELECT 'activity-b-' || i, 'demo', 'owner',
		       strftime('%Y-%m-%dT%H:%M:%SZ', '2026-01-01', (i * 600 + 1) || ' seconds'),
		       strftime('%Y-%m-%dT%H:%M:%SZ', '2026-01-01', (i * 600 + 301) || ' seconds'),
		       strftime('%Y-%m-%dT%H:%M:%SZ', '2026-01-01', (i * 600) || ' seconds'), 'confirmed' FROM seq`); err != nil {
		b.Fatal(err)
	}
	f, err := parseDashboardFilter(url.Values{"from": {"2026-03-01"}, "to": {"2026-04-30"}}, AuthUser{ID: "owner", IsAdmin: true},
		time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		b.Fatal(err)
	}
	tx, err := database.Begin()
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = tx.Rollback() })
	for b.Loop() {
		report, err := getDashboardReport(b.Context(), tx, f)
		if err != nil || report.Metrics.Completed.Count < 3000 || report.Metrics.Completed.Previous < 8000 {
			b.Fatalf("unexpected report totals: %+v, %v", report.Metrics, err)
		}
	}
}
