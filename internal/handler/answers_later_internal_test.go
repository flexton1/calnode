package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/calnode/calnode/internal/calendar"
	"github.com/calnode/calnode/internal/webhook"
)

const answersLaterOptIn = `,"answers_later":true,"answers_in_calendar_event":true`

// describingProvider also records description changes to existing events.
type describingProvider struct {
	*inviteProvider
	changed chan string
}

func (p describingProvider) UpdateEventDescription(_ context.Context, _, _, eventID, description string) error {
	p.changed <- eventID + ": " + description
	return nil
}

type answersLaterFixture struct {
	answersFixture
	slug string
	cal  describingProvider
}

func newAnswersLaterFixture(t *testing.T, flags string) answersLaterFixture {
	t.Helper()
	f := answersLaterFixture{answersFixture: newAnswersFixture(t, strings.Replace(answersETBody, "%s", flags, 1))}
	if err := f.h.db.QueryRow(`UPDATE event_types SET location_type = 'google_meet' WHERE id = ? RETURNING slug`, f.etID).Scan(&f.slug); err != nil {
		t.Fatal(err)
	}
	for day := 0; day < 7; day++ {
		if _, err := f.h.db.Exec(`INSERT INTO availability_rules (id, user_id, day_of_week, start_time, end_time)
			VALUES (?, ?, ?, '00:00', '23:59')`, fmt.Sprintf("rule-%d", day), f.booking.HostID, day); err != nil {
			t.Fatal(err)
		}
	}
	f.cal = describingProvider{&inviteProvider{}, make(chan string, 4)}
	svc := calendar.NewService(f.h.db)
	svc.Register(f.cal)
	f.h.SetCalendar(svc)
	f.connectGoogle(t, f.booking.HostID)
	return f
}

func (f answersLaterFixture) book(key, extra string) *httptest.ResponseRecorder {
	start := time.Now().UTC().Add(96 * time.Hour).Truncate(24 * time.Hour).Add(10 * time.Hour)
	req := httptest.NewRequest(http.MethodPost, "/v1/bookings", strings.NewReader(fmt.Sprintf(
		`{"event_type_slug":%q,"start_at":%q,"name":"Lee Lead","email":"lee@lead.example","timezone":"UTC"%s}`,
		f.slug, start.Format(time.RFC3339), extra)))
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	rec := httptest.NewRecorder()
	f.h.CreateBooking(rec, req)
	return rec
}

func (f answersLaterFixture) answers(method, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/manage/"+token+"/answers", strings.NewReader(body))
	req.SetPathValue("token", token)
	rec := httptest.NewRecorder()
	if method == http.MethodGet {
		f.h.AnswersPage(rec, req)
	} else {
		f.h.SubmitAnswers(rec, req)
	}
	return rec
}

func (f answersLaterFixture) deliveries(t *testing.T, event string) []string {
	t.Helper()
	rows, err := f.h.db.Query(`SELECT payload FROM webhook_deliveries WHERE event = ? ORDER BY rowid`, event)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

func TestAnswerLater_needsOptInAndKey(t *testing.T) {
	const later = `,"answer_later":true`
	for name, tc := range map[string]struct {
		flags, extra string
		key          bool
		want         int
	}{
		"no key":              {answersLaterOptIn, later, false, http.StatusForbidden},
		"not enabled":         {"", later, true, http.StatusBadRequest},
		"not asked for":       {answersLaterOptIn, "", true, http.StatusBadRequest},
		"bad answer":          {answersLaterOptIn, later + `,"answers":[{"question_id":"nope","value":"x"}]`, true, http.StatusBadRequest},
		"enabled":             {answersLaterOptIn, later, true, http.StatusCreated},
		"complete from start": {answersLaterOptIn, later + `,"answers":[{"question_id":"q1","value":"Acme"}]`, true, http.StatusCreated},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAnswersLaterFixture(t, tc.flags)
			key := ""
			if tc.key {
				key = f.apiKey
			}
			rec := f.book(key, tc.extra)
			if rec.Code != tc.want {
				t.Fatalf("status = %d (%s); want %d", rec.Code, rec.Body, tc.want)
			}
			if rec.Code == http.StatusCreated {
				if got, want := strings.Contains(rec.Body.String(), `"answers_pending":true`), name == "enabled"; got != want {
					t.Errorf("answers_pending = %v; want %v: %s", got, want, rec.Body)
				}
			}
		})
	}
	t.Run("another member's key", func(t *testing.T) {
		f := newAnswersLaterFixture(t, answersLaterOptIn)
		for _, q := range []string{
			`INSERT INTO users (id, email, name, iana_timezone, is_admin) VALUES ('u2', 'm@example.com', 'Member', 'UTC', 0)`,
			`INSERT INTO api_keys (id, user_id, name, key_hash) VALUES ('k2', 'u2', 't', '` + hashAPIKey("member") + `')`,
		} {
			if _, err := f.h.db.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
		if rec := f.book("member", later); rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d; want 403", rec.Code)
		}
	})
}

// The whole path: book without answers, get the link by email, answer, and only then does a
// Calendly-format receiver hear about the booking.
func TestAnswerLater_emailLinkToAnswers(t *testing.T) {
	f := newAnswersLaterFixture(t, answersLaterOptIn)
	svc, err := webhook.New(f.h.db, "")
	if err != nil {
		t.Fatal(err)
	}
	f.h.SetWebhookSvc(svc)
	for format, events := range map[string][]string{
		webhook.FormatCalendly: {webhook.EventBookingCreated},
		webhook.FormatCalnode:  {webhook.EventBookingCreated, webhook.EventBookingAnswered},
	} {
		if _, _, err := svc.CreateWithOptions(context.Background(), f.booking.HostID, "https://x.example/"+format, events,
			webhook.Options{Format: format}); err != nil {
			t.Fatal(err)
		}
	}
	rec := f.book(f.apiKey, `,"answer_later":true`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("book: %d %s", rec.Code, rec.Body)
	}
	var made struct{ ID string }
	json.Unmarshal(rec.Body.Bytes(), &made) //nolint:errcheck

	link := regexp.MustCompile(`https://calnode\.example\.com/manage/([0-9a-f]+)/answers`)
	var token string
	for i := 0; i < 200 && token == ""; i++ {
		time.Sleep(20 * time.Millisecond)
		if m := f.cap.find("lee@lead.example"); m != nil {
			if text, html := link.FindStringSubmatch(m.Text), link.FindStringSubmatch(m.HTML); text != nil && html != nil {
				token = text[1]
			}
		}
	}
	if token == "" {
		t.Fatal("the attendee's confirmation has no answers link")
	}
	if n := len(f.deliveries(t, webhook.EventInviteeCreated)); n != 0 {
		t.Fatalf("Calendly-format webhook sent %d times before the answers", n)
	}
	if got := f.deliveries(t, webhook.EventBookingCreated); len(got) != 1 || !strings.Contains(got[0], `"answers_pending":true`) {
		t.Fatalf("native booking.created = %v; want one marked answers_pending", got)
	}

	page := f.answers(http.MethodGet, token, "")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "Company") || !strings.Contains(page.Body.String(), "</html>") {
		t.Fatalf("answers page: %d %s", page.Code, page.Body)
	}
	if rec := f.answers(http.MethodPost, token, `{"answers":[{"question_id":"q2","value":"hi"}]}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing required answer: %d; want 400", rec.Code)
	}
	const full = `{"answers":[{"question_id":"q1","value":"Lead Ltd"},{"question_id":"q2","value":""}]}`
	if rec := f.answers(http.MethodPost, token, full); rec.Code != http.StatusOK {
		t.Fatalf("submit: %d %s", rec.Code, rec.Body)
	}
	if rec := f.answers(http.MethodPost, token, full); rec.Code != http.StatusConflict {
		t.Fatalf("second submit: %d; want 409", rec.Code)
	}
	if got := f.deliveries(t, webhook.EventInviteeCreated); len(got) != 1 || !strings.Contains(got[0], "Lead Ltd") {
		t.Fatalf("Calendly-format deliveries = %v; want one with the answers", got)
	}
	if n := len(f.deliveries(t, webhook.EventBookingCreated)); n != 1 {
		t.Errorf("native booking.created sent %d times; want 1", n)
	}
	if n := len(f.deliveries(t, webhook.EventBookingAnswered)); n != 1 {
		t.Errorf("booking.answered sent %d times; want 1", n)
	}
	select {
	case got := <-f.cal.changed:
		if !strings.Contains(got, "Company\nLead Ltd") || !strings.Contains(got, made.ID) {
			t.Errorf("calendar description = %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Error("the calendar event was not updated")
	}
	if body := f.answers(http.MethodGet, token, "").Body.String(); strings.Contains(body, "answers-form") {
		t.Error("the form is still shown after answering")
	}
}

func TestAnswerLater_cancelledBooking(t *testing.T) {
	f := newAnswersLaterFixture(t, answersLaterOptIn)
	if _, err := f.h.db.Exec(`UPDATE bookings SET answers_pending = 1, status = 'cancelled' WHERE id = ?`, f.booking.ID); err != nil {
		t.Fatal(err)
	}
	token, err := f.h.bookingSvc.IssueManageToken(context.Background(), f.booking.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rec := f.answers(http.MethodPost, token, `{"answers":[{"question_id":"q1","value":"x"}]}`); rec.Code != http.StatusConflict {
		t.Fatalf("submit: %d; want 409", rec.Code)
	}
}
