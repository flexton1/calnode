package handler

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/calnode/calnode/internal/worker"
)

func TestBookingConfirmationPostsCalendlyWebhook(t *testing.T) {
	f := newAnswersFixture(t, fmt.Sprintf(answersETBody, ""))
	type requestBody struct {
		Event   string `json:"event"`
		Payload struct {
			Email               string          `json:"email"`
			CancelURL           json.RawMessage `json:"cancel_url"`
			QuestionsAndAnswers []struct {
				Question string `json:"question"`
				Answer   string `json:"answer"`
			} `json:"questions_and_answers"`
			ScheduledEvent struct {
				Name string `json:"name"`
				URI  string `json:"uri"`
			} `json:"scheduled_event"`
		} `json:"payload"`
	}
	got := make(chan requestBody, 1)
	endpoint := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/unexpected", http.StatusTemporaryRedirect)
			return
		case "/unexpected":
			t.Error("the Calendly webhook followed a redirect")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" ||
			r.Header.Get("X-Calnode-Event") != "invitee.created" || r.Header.Get("X-Calnode-Delivery") == "" {
			t.Errorf("unexpected webhook request method or headers")
		}
		var body requestBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode webhook request: %v", err)
		}
		got <- body
		w.WriteHeader(http.StatusNoContent)
	}))
	defer endpoint.Close()
	_, loopback, err := net.ParseCIDR("127.0.0.0/8")
	if err != nil {
		t.Fatal(err)
	}
	f.h.SetWebhookAllowedCIDRs([]*net.IPNet{loopback})

	for _, destination := range []string{endpoint.URL, endpoint.URL + "/redirect"} {
		req := httptest.NewRequest(http.MethodPost, "/v1/webhooks",
			strings.NewReader(fmt.Sprintf(`{"url":%q,"format":"calendly","event_type_ids":[%q]}`, destination, f.etID)))
		req.Header.Set("X-API-Key", f.apiKey)
		rec := httptest.NewRecorder()
		f.h.RequireAuth(f.h.CreateWebhook)(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create webhook: status %d: %s", rec.Code, rec.Body.String())
		}
	}

	f.dispatch()
	wrk := worker.New(f.h.db, f.h.webhookSvc, f.h.logger, worker.WithHTTPClient(endpoint.Client()))
	wrk.Poll(t.Context())
	select {
	case body := <-got:
		if body.Event != "invitee.created" || body.Payload.Email != "ana@example.com" ||
			body.Payload.ScheduledEvent.Name != "Discovery call" ||
			body.Payload.ScheduledEvent.URI != "https://calnode.example.com/v1/bookings/"+f.booking.ID ||
			string(body.Payload.CancelURL) != "null" {
			t.Fatal("delivery is missing the expected booking data")
		}
		answers := body.Payload.QuestionsAndAnswers
		if len(answers) == 0 || answers[0].Question != "Company" || answers[0].Answer != "Acme Sp. z o.o." {
			t.Fatal("delivery is missing the expected intake answer")
		}
	default:
		t.Fatal("no webhook posted after booking confirmation")
	}
	var status string
	var response int
	if err := f.h.db.QueryRowContext(t.Context(), `
		SELECT d.status, d.response_status
		FROM webhook_deliveries d JOIN webhooks wh ON wh.id = d.webhook_id
		WHERE wh.url = ?`, endpoint.URL+"/redirect").Scan(&status, &response); err != nil {
		t.Fatal(err)
	}
	if status != "pending" || response != http.StatusTemporaryRedirect {
		t.Fatalf("redirect delivery status = %s (HTTP %d), want pending (HTTP 307)", status, response)
	}
}
