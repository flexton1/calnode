package webhook_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/calnode/calnode/internal/webhook"
)

func TestBookingWebhookRecipientsAndPayload(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	const (
		cohost     = "cohost"
		unassigned = "unassigned"
		createdAt  = "2026-01-12T14:00:00Z"
		startAt    = "2026-01-15T16:00:00Z"
		endAt      = "2026-01-15T16:30:00Z"
		origin     = "https://book.example.com"
		joinURL    = "https://meet.example.com/demo"
	)
	exec := func(statement string, args ...any) {
		t.Helper()
		if _, err := e.db.ExecContext(ctx, statement, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO users (id, email, name) VALUES
		(?, 'cohost@example.com', 'Cohost'), (?, 'unassigned@example.com', 'Unassigned')`, cohost, unassigned)
	exec(`UPDATE users SET is_admin = 1 WHERE id = ?`, testUserID)
	exec(`INSERT INTO event_types (id, user_id, slug, name, duration_minutes) VALUES
		('demo', ?, 'demo', 'Product Demo', 30), ('other', ?, 'other', 'Other', 30)`, testUserID, testUserID)
	exec(`INSERT INTO event_type_hosts (id, event_type_id, user_id, role)
		VALUES ('unassigned-pool-seat', 'demo', ?, 'required')`, unassigned)
	exec(`INSERT INTO bookings (id, event_type_id, host_id, start_at, end_at, location_type, location_value, created_at, updated_at)
		VALUES ('booking', 'demo', ?, ?, ?, 'google_meet', ?, ?, ?)`, otherUser, startAt, endAt, joinURL, createdAt, createdAt)
	exec(`INSERT INTO booking_hosts (id, booking_id, user_id, is_primary)
		VALUES ('primary-seat', 'booking', ?, 1), ('cohost-seat', 'booking', ?, 0)`, otherUser, cohost)
	exec(`INSERT INTO booking_attendees (id, booking_id, name, email, iana_timezone, is_organizer) VALUES
		('attendee', 'booking', 'Alex Rivera', 'alex@example.com', 'America/New_York', 1),
		('guest', 'booking', 'Guest', 'guest@example.com', 'UTC', 0)`)
	exec(`INSERT INTO event_type_questions (id, event_type_id, label, type, position) VALUES
		('q2', 'demo', 'Phone', 'text', 2), ('q0', 'demo', 'Company', 'text', 0)`)
	exec(`INSERT INTO booking_answers (id, booking_id, question_id, value) VALUES
		('a2', 'booking', 'q2', '+15550101000'), ('a0', 'booking', 'q0', 'Example Company')`)

	add := func(user, format string, eventTypeIDs ...string) string {
		t.Helper()
		wh, _, err := e.svc.CreateWithOptions(ctx, user, "https://example.com/hook",
			[]string{webhook.EventBookingCreated}, webhook.Options{Format: format, EventTypeIDs: eventTypeIDs})
		if err != nil {
			t.Fatal(err)
		}
		return wh.ID
	}
	ownerSelected := add(testUserID, webhook.FormatCalendly, "demo")
	hostAll := add(otherUser, webhook.FormatCalendly)
	cohostAll := add(cohost, webhook.FormatCalendly)
	nativeHost := add(otherUser, webhook.FormatCalnode, "demo")
	nativeOwner := add(testUserID, webhook.FormatCalnode)
	unassignedHook := add(unassigned, webhook.FormatCalendly, "demo")
	unmatched := add(testUserID, webhook.FormatCalendly, "other")
	nativeUnmatched := add(otherUser, webhook.FormatCalnode, "other")
	inactive := add(testUserID, webhook.FormatCalendly, "demo")
	exec(`UPDATE webhooks SET is_active = 0 WHERE id = ?`, inactive)

	payload := webhook.BookingPayload{
		ID: "booking", EventTypeSlug: "demo", HostID: otherUser,
		StartAt: startAt, EndAt: endAt, Status: "confirmed", LocationValue: joinURL,
		CreatedAt: createdAt, BaseURL: origin,
	}
	for _, event := range []string{webhook.EventBookingCreated, "booking.cancelled"} {
		if err := e.svc.Enqueue(ctx, event, payload); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{nativeOwner, unassignedHook, unmatched, nativeUnmatched, inactive} {
		var count int
		if err := e.db.QueryRowContext(ctx, `SELECT count(*) FROM webhook_deliveries WHERE webhook_id = ?`, id).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Errorf("unexpected delivery for webhook %s", id)
		}
	}
	deliveryIDs := make(map[string]string)
	for id, creator := range map[string]string{ownerSelected: testUserID, hostAll: otherUser, cohostAll: cohost} {
		var count int
		var deliveryID, event, body string
		err := e.db.QueryRowContext(ctx, `SELECT count(*), d.id, d.event, d.payload
			FROM webhook_deliveries d JOIN jobs j ON j.type = 'webhook.deliver'
				AND json_extract(j.payload, '$.webhook_delivery_id') = d.id
			WHERE d.webhook_id = ?`, id).Scan(&count, &deliveryID, &event, &body)
		if err != nil {
			t.Fatal(err)
		}
		if count != 1 || event != webhook.EventInviteeCreated {
			t.Fatalf("expected one queued invitee.created delivery for %s, got %d %q", creator, count, event)
		}
		deliveryIDs[id] = deliveryID
		var got struct {
			Event     string `json:"event"`
			CreatedBy string `json:"created_by"`
			Payload   struct {
				CancelURL           json.RawMessage `json:"cancel_url"`
				RescheduleURL       json.RawMessage `json:"reschedule_url"`
				Email               string          `json:"email"`
				Name                string          `json:"name"`
				Timezone            string          `json:"timezone"`
				QuestionsAndAnswers []struct {
					Question string `json:"question"`
					Answer   string `json:"answer"`
					Position int    `json:"position"`
				} `json:"questions_and_answers"`
				ScheduledEvent struct {
					Name             string `json:"name"`
					StartTime        string `json:"start_time"`
					URI              string `json:"uri"`
					EventMemberships []struct {
						Name string `json:"user_name"`
					} `json:"event_memberships"`
					EventGuests []struct {
						Email string `json:"email"`
					} `json:"event_guests"`
					Location struct {
						JoinURL string `json:"join_url"`
					} `json:"location"`
				} `json:"scheduled_event"`
			} `json:"payload"`
		}
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatal(err)
		}
		if got.Event != event || got.CreatedBy != origin+"/v1/users/"+creator {
			t.Errorf("incorrect event or creator: %q, %q", got.Event, got.CreatedBy)
		}
		p := got.Payload
		if p.Name != "Alex Rivera" || p.Email != "alex@example.com" || p.Timezone != "America/New_York" {
			t.Errorf("incorrect invitee: %s, %s, %s", p.Name, p.Email, p.Timezone)
		}
		if string(p.CancelURL) != "null" || string(p.RescheduleURL) != "null" {
			t.Error("expected null management URLs in webhook payload")
		}
		answers := p.QuestionsAndAnswers
		if id == cohostAll {
			if answers == nil || len(answers) != 0 {
				t.Error("cohost should receive an empty answer array unless the event type opts in")
			}
		} else if len(answers) != 2 || answers[0].Position != 0 || answers[0].Question != "Company" ||
			answers[1].Position != 2 || answers[1].Answer != "+15550101000" {
			t.Errorf("expected ordered answers with original positions, got %+v", answers)
		}
		booking := p.ScheduledEvent
		if booking.URI != origin+"/v1/bookings/booking" || booking.Name != "Product Demo" ||
			booking.StartTime != startAt || booking.Location.JoinURL != joinURL {
			t.Errorf("incorrect scheduled event: %+v", booking)
		}
		members := booking.EventMemberships
		if len(members) != 2 || members[0].Name != "Other User" || members[1].Name != "Cohost" {
			t.Errorf("expected primary host before cohost, got %+v", members)
		}
		if len(booking.EventGuests) != 1 || booking.EventGuests[0].Email != "guest@example.com" {
			t.Errorf("expected booking guest, got %+v", booking.EventGuests)
		}
	}

	var nativeEvent, nativeBody string
	if err := e.db.QueryRowContext(ctx, `SELECT event, payload FROM webhook_deliveries WHERE webhook_id = ?`, nativeHost).
		Scan(&nativeEvent, &nativeBody); err != nil {
		t.Fatal(err)
	}
	var legacy map[string]json.RawMessage
	if err := json.Unmarshal([]byte(nativeBody), &legacy); err != nil {
		t.Fatal(err)
	}
	if nativeEvent != webhook.EventBookingCreated || legacy["data"] == nil || legacy["payload"] != nil ||
		strings.Contains(nativeBody, "alex@example.com") {
		t.Error("native delivery envelope and default field privacy changed")
	}

	t.Run("Calendly enrichment error preserves native deliveries", func(t *testing.T) {
		exec(`ALTER TABLE users RENAME COLUMN name TO unavailable_name`)
		err := e.svc.Enqueue(ctx, webhook.EventBookingCreated, payload)
		if err == nil || !strings.Contains(err.Error(), "load Calendly booking data") {
			t.Fatalf("expected a Calendly enrichment error, got %v", err)
		}
		for webhookID, want := range map[string]int{nativeHost: 2, ownerSelected: 1} {
			var count int
			if err := e.db.QueryRowContext(ctx, `SELECT count(*) FROM webhook_deliveries WHERE webhook_id = ?`,
				webhookID).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if count != want {
				t.Errorf("webhook %s has %d deliveries, want %d", webhookID, count, want)
			}
		}
		exec(`ALTER TABLE users RENAME COLUMN unavailable_name TO name`)
	})

	t.Run("admin access is checked at delivery and enqueue", func(t *testing.T) {
		exec(`UPDATE users SET is_admin = 0 WHERE id = ?`, testUserID)
		d, err := e.svc.GetPendingDelivery(ctx, deliveryIDs[ownerSelected])
		if err != nil || d == nil || d.CanSend {
			t.Fatalf("expected delivery to be ineligible after admin access was removed, got %v, %v", d != nil, err)
		}
		if err := e.svc.Enqueue(ctx, webhook.EventBookingCreated, payload); err != nil {
			t.Fatal(err)
		}
		var count int
		if err := e.db.QueryRowContext(ctx, `SELECT count(*) FROM webhook_deliveries WHERE webhook_id = ?`, ownerSelected).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 1 {
			t.Fatalf("unassigned member received a booking on their event type after demotion, count = %d", count)
		}
	})

	t.Run("event type opt-in and archived cohost", func(t *testing.T) {
		exec(`UPDATE event_types SET answers_in_host_email = 1 WHERE id = 'demo'`)
		if err := e.svc.Enqueue(ctx, webhook.EventBookingCreated, payload); err != nil {
			t.Fatal(err)
		}
		var deliveryID string
		var answers int
		if err := e.db.QueryRowContext(ctx, `SELECT id, json_array_length(payload, '$.payload.questions_and_answers')
			FROM webhook_deliveries WHERE webhook_id = ? ORDER BY rowid DESC LIMIT 1`, cohostAll).Scan(&deliveryID, &answers); err != nil {
			t.Fatal(err)
		}
		if answers != 2 {
			t.Fatalf("expected opted-in cohost to receive the answers, got %d", answers)
		}
		exec(`UPDATE event_types SET answers_in_host_email = 0 WHERE id = 'demo'`)
		d, err := e.svc.GetPendingDelivery(ctx, deliveryID)
		if err != nil || d == nil || d.CanSend {
			t.Fatalf("expected delivery with answers to be ineligible after opt-out, got %v, %v", d != nil, err)
		}

		exec(`UPDATE users SET archived_at = ? WHERE id = ?`, createdAt, cohost)
		d, err = e.svc.GetPendingDelivery(ctx, deliveryIDs[cohostAll])
		if err != nil || d == nil || d.CanSend {
			t.Fatalf("expected delivery to be ineligible after archiving the cohost, got %v, %v", d != nil, err)
		}
	})
}
