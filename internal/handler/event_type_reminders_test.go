package handler_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

func TestEventTypeReminderSettingsUpdateUpcomingBookings(t *testing.T) {
	h, database, key, _ := setupWorkspaceWithDB(t)
	slug, _ := seedEventTypeHTTP(t, h, key)
	start := futureAt(2, 10, 0)
	bookingID := createBookingViaHTTP(t, h, slug, start.Format(time.RFC3339))

	request := func(method, body string, handler http.HandlerFunc) *httptest.ResponseRecorder {
		t.Helper()
		req := authReq(method, "/v1/event-types/"+slug, body, key)
		req.SetPathValue("slug", slug)
		rec := httptest.NewRecorder()
		h.RequireAuth(handler)(rec, req)
		return rec
	}
	assertSchedule := func(rec *httptest.ResponseRecorder, want []int) {
		t.Helper()
		if rec.Code != http.StatusOK {
			t.Fatalf("event type response: %d %s", rec.Code, rec.Body.String())
		}
		var response struct {
			Minutes []int `json:"reminder_minutes"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if response.Minutes == nil || !slices.Equal(response.Minutes, want) {
			t.Errorf("event type reminder minutes = %v, want %v", response.Minutes, want)
		}

		rows, err := database.Query(`
			SELECT json_extract(payload, '$.minutes_before'), run_at FROM jobs
			WHERE type = 'reminder.send' AND status = 'pending'
			  AND json_valid(payload) AND json_extract(payload, '$.booking_id') = ?
			ORDER BY run_at`, bookingID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var queued []int
		for rows.Next() {
			var minutes int
			var runAt string
			if err := rows.Scan(&minutes, &runAt); err != nil {
				t.Fatal(err)
			}
			queued = append(queued, minutes)
			if wantTime := start.Add(-time.Duration(minutes) * time.Minute).Format(time.RFC3339); runAt != wantTime {
				t.Errorf("reminder %d runs at %s, want %s", minutes, runAt, wantTime)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(queued, want) {
			t.Errorf("queued reminders = %v, want %v", queued, want)
		}
	}

	assertSchedule(request(http.MethodGet, "", h.GetEventType), []int{180, 30})
	assertSchedule(request(http.MethodPatch, `{"reminder_minutes":[45,180]}`, h.PatchEventType), []int{180, 45})
	assertSchedule(request(http.MethodPatch, `{"name":"Renamed"}`, h.PatchEventType), []int{180, 45})
	assertSchedule(request(http.MethodPatch, `{"name":"Legacy editor","reminders":[3]}`, h.PatchEventType), []int{180, 45})

	for _, invalid := range []string{
		`{"reminder_minutes":[30,30]}`,
		`{"reminder_minutes":[0]}`,
		`{"reminder_minutes":[10081]}`,
		`{"reminder_minutes":[1,2,3,4,5,6]}`,
		`{"reminder_minutes":[30],"reminders":[2]}`,
	} {
		rec := request(http.MethodPatch, invalid, h.PatchEventType)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("PATCH %s: got %d, want 400", invalid, rec.Code)
		}
	}
	assertSchedule(request(http.MethodGet, "", h.GetEventType), []int{180, 45})
	assertSchedule(request(http.MethodPatch, `{"reminder_minutes":[]}`, h.PatchEventType), []int{})
	assertSchedule(request(http.MethodPatch, `{"name":"Legacy editor again","reminders":[]}`, h.PatchEventType), []int{})
	assertSchedule(request(http.MethodPatch, `{"reminder_minutes":[180,30]}`, h.PatchEventType), []int{180, 30})
	assertSchedule(request(http.MethodPatch, `{"reminders":[2]}`, h.PatchEventType), []int{120})
	assertSchedule(request(http.MethodPatch, `{"reminders":[]}`, h.PatchEventType), []int{180, 30})
}
