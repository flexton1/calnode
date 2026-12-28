package handler_test

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/calnode/calnode/internal/handler"
)

type contactItem struct {
	ID         string `json:"id"`
	HostID     string `json:"host_id"`
	HostEmail  string `json:"host_email"`
	StartAt    string `json:"start_at"`
	Status     string `json:"status"`
	RSVPStatus string `json:"rsvp_status"`
	Attendees  []struct {
		Email    string `json:"email"`
		Timezone string `json:"timezone"`
	} `json:"attendees"`
	Answers []struct {
		QuestionID string `json:"question_id"`
		Label      string `json:"label"`
		Value      string `json:"value"`
	} `json:"answers"`
}

func listContacts(t *testing.T, h *handler.Handler, apiKey, query string) map[string]contactItem {
	t.Helper()
	rec := httptest.NewRecorder()
	h.RequireAuth(h.ListBookings)(rec, authReq(http.MethodGet, "/v1/bookings"+query, "", apiKey))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/bookings%s: %d - %s", query, rec.Code, rec.Body.String())
	}
	var out struct {
		Items []contactItem `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	byID := make(map[string]contactItem, len(out.Items))
	for _, it := range out.Items {
		byID[it.ID] = it
	}
	return byID
}

const contactMemberKey = "member-contact-key"

// seedContactBookings gives the admin one booking and a member (u2) another, both with
// a timezone and one intake answer.
func seedContactBookings(t *testing.T) (h *handler.Handler, database *sql.DB, key, ownerID string) {
	t.Helper()
	h, database, key, ownerID = setupWorkspaceWithDB(t)
	_, etID := seedEventTypeHTTP(t, h, key)
	mustExec(t, database, `INSERT INTO users (id,email,name,iana_timezone,is_admin) VALUES ('u2','u2@example.com','Two','UTC',0)`)
	mustExec(t, database, `INSERT INTO api_keys (id,user_id,name,key_hash,created_at) VALUES ('k2','u2','t',?,'2024-01-01')`,
		sha256HexForTest(contactMemberKey))
	mustExec(t, database, `INSERT INTO event_type_questions (id,event_type_id,label,type,position) VALUES ('q2',?,'Notes','text',2), ('q1',?,'LinkedIn profile URL','text',1)`, etID, etID)
	seedBooking(t, database, "b-owner", etID, ownerID, "2027-07-01T10:00:00Z", "2027-07-01T10:30:00Z", "confirmed")
	seedBooking(t, database, "b-member", etID, "u2", "2027-07-02T10:00:00Z", "2027-07-02T10:30:00Z", "confirmed")
	mustExec(t, database, `INSERT INTO booking_attendees (id,booking_id,name,email,iana_timezone,is_organizer) VALUES
		('a1','b-owner','Ann','ann@example.com','America/New_York',1),
		('a2','b-member','Bob','bob@example.com','Asia/Tokyo',1)`)
	mustExec(t, database, `INSERT INTO booking_answers (id,booking_id,question_id,value) VALUES
		('n1','b-owner','q2','Private note'),
		('n2','b-owner','q1','https://www.linkedin.com/in/ann'),
		('n3','b-member','q1','https://www.linkedin.com/in/bob')`)
	return h, database, key, ownerID
}

func TestListBookings_adminSeesContactFields(t *testing.T) {
	h, _, key, _ := seedContactBookings(t)

	got := listContacts(t, h, key, "?scope=all&include=answers")
	owner, member := got["b-owner"], got["b-member"]
	if len(owner.Attendees) != 1 || owner.Attendees[0].Timezone != "America/New_York" {
		t.Errorf("attendees = %+v; want the booker's timezone", owner.Attendees)
	}
	if owner.HostEmail != "host@example.com" || member.HostEmail != "u2@example.com" {
		t.Errorf("host emails = %q, %q", owner.HostEmail, member.HostEmail)
	}
	if len(owner.Answers) != 2 || owner.Answers[0].QuestionID != "q1" || owner.Answers[1].Value != "Private note" {
		t.Errorf("answers = %+v; want both, in question order", owner.Answers)
	}
	if len(member.Answers) != 1 || member.Answers[0].Value != "https://www.linkedin.com/in/bob" {
		t.Errorf("answers went to the wrong booking: %+v", member.Answers)
	}

	// Answers are opt-in, and only the workspace view carries them.
	for _, q := range []string{"?scope=all", "?include=answers", "?scope=all&include=other"} {
		if it := listContacts(t, h, key, q)["b-owner"]; it.ID == "" || it.Answers != nil {
			t.Errorf("%s: got %+v; want the booking without answers", q, it)
		}
	}
}

func TestListBookings_memberGetsOwnBookingsWithoutAnswers(t *testing.T) {
	h, _, _, _ := seedContactBookings(t)

	got := listContacts(t, h, contactMemberKey, "?scope=all&include=answers")
	it, ok := got["b-member"]
	if len(got) != 1 || !ok {
		t.Fatalf("member saw %v; want only their own booking", got)
	}
	if it.Answers != nil || it.HostEmail != "" {
		t.Errorf("member got admin-only fields: %+v", it)
	}
	if len(it.Attendees) != 1 || it.Attendees[0].Timezone != "Asia/Tokyo" {
		t.Errorf("attendees = %+v; want their own booker's timezone", it.Attendees)
	}
}

// The bookings page lists every host's bookings for an admin, so opening one must show
// its answers. A member still gets a 404 for a booking someone else hosts.
func TestGetBookingAnswers_adminReadsAnyHostsBooking(t *testing.T) {
	h, _, key, _ := seedContactBookings(t)

	for _, tc := range []struct {
		name, apiKey, bookingID string
		wantCode, wantItems     int
	}{
		{"admin, own booking", key, "b-owner", http.StatusOK, 2},
		{"admin, member's booking", key, "b-member", http.StatusOK, 1},
		{"member, own booking", contactMemberKey, "b-member", http.StatusOK, 1},
		{"member, admin's booking", contactMemberKey, "b-owner", http.StatusNotFound, 0},
	} {
		req := authReq(http.MethodGet, "/v1/bookings/"+tc.bookingID+"/answers", "", tc.apiKey)
		req.SetPathValue("id", tc.bookingID)
		rec := httptest.NewRecorder()
		h.RequireAuth(h.GetBookingAnswers)(rec, req)
		var out struct {
			Items []json.RawMessage `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: decode: %v", tc.name, err)
		}
		if rec.Code != tc.wantCode || len(out.Items) != tc.wantItems {
			t.Errorf("%s: got %d with %d answers; want %d with %d", tc.name, rec.Code, len(out.Items), tc.wantCode, tc.wantItems)
		}
	}
}

// GET /v1/bookings/{id} needs no login, so nothing added to the list may appear there.
func TestGetBooking_publicRouteHasNoContactFields(t *testing.T) {
	h, _, _, _ := seedContactBookings(t)

	req := httptest.NewRequest(http.MethodGet, "/v1/bookings/b-owner?scope=all&include=answers", nil)
	req.SetPathValue("id", "b-owner")
	rec := httptest.NewRecorder()
	h.GetBooking(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("get booking: %d - %s", rec.Code, rec.Body.String())
	}
	for _, leak := range []string{"timezone", "New_York", "host_email", "host@example.com", "answers", "linkedin", "Private note", "ann@example.com"} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Errorf("public booking exposes %q: %s", leak, rec.Body.String())
		}
	}
}

// Unibox polls the feed instead of using webhooks, so every kind of change must move a
// booking past the reader's cursor.
func TestListBookings_feedReportsEveryKindOfChange(t *testing.T) {
	h, database, key, _ := seedContactBookings(t)
	mustExec(t, database, `UPDATE bookings SET updated_at = '2026-01-01T00:00:00Z'`)

	steps := []struct {
		name, stmt string
		check      func(contactItem) bool
	}{
		{"moved", `UPDATE bookings SET start_at = '2027-07-05T10:00:00Z', end_at = '2027-07-05T10:30:00Z' WHERE id = 'b-owner'`,
			func(b contactItem) bool { return b.StartAt == "2027-07-05T10:00:00Z" }},
		{"reassigned", `UPDATE bookings SET host_id = 'u2' WHERE id = 'b-owner'`,
			func(b contactItem) bool { return b.HostID == "u2" && b.HostEmail == "u2@example.com" }},
		{"invite reply", `UPDATE booking_attendees SET rsvp_status = 'declined' WHERE booking_id = 'b-owner'`,
			func(b contactItem) bool { return b.RSVPStatus == "declined" }},
		{"cancelled", `UPDATE bookings SET status = 'cancelled' WHERE id = 'b-owner'`,
			func(b contactItem) bool { return b.Status == "cancelled" }},
	}
	for _, step := range steps {
		since := time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)
		mustExec(t, database, step.stmt)
		time.Sleep(1100 * time.Millisecond) // the feed holds back the current second
		got := listContacts(t, h, key, "?scope=all&include=answers&updated_since="+url.QueryEscape(since))
		if it, ok := got["b-owner"]; !ok || !step.check(it) {
			t.Errorf("%s: feed returned %+v", step.name, got)
		}
	}
}
