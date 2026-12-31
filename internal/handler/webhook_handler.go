package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/calnode/calnode/internal/netutil"
	"github.com/calnode/calnode/internal/webhook"
)

var validWebhookEvents = []string{
	webhook.EventBookingCreated, "booking.cancelled", "booking.rescheduled", "booking.rsvp", "booking.reminder",
	"booking.acceptance_nudge", webhook.EventBookingAnswered,
	"recording.completed", "transcript.ready", "notes.ready",
}

func (h *Handler) CreateWebhook(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)

	var req struct {
		URL          string   `json:"url"`
		Events       []string `json:"events"`
		Fields       []string `json:"fields"`
		Format       string   `json:"format"`
		EventTypeIDs []string `json:"event_type_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.URL == "" {
		h.writeError(w, http.StatusBadRequest, "url is required")
		return
	}
	u, err := url.ParseRequestURI(req.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		h.writeError(w, http.StatusBadRequest, "url must be a valid http or https URL")
		return
	}
	format, err := webhookFormat(req.Format)
	if err != nil {
		h.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if format == webhook.FormatCalendly {
		if u.Scheme != "https" {
			h.writeError(w, http.StatusBadRequest, "Calendly-format webhooks require an HTTPS URL")
			return
		}
		if req.Events == nil {
			req.Events = []string{webhook.EventBookingCreated}
		}
	}
	if err := validateWebhookPayload(format, req.Events, req.Fields != nil); err != nil {
		h.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := validateWebhookURL(r.Context(), u, h.webhookAllowedCIDRs); err != nil {
		h.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !h.validateWebhookEventTypes(w, r, user.ID, req.EventTypeIDs) {
		return
	}

	wh, secret, err := h.webhookSvc.CreateWithOptions(r.Context(), user.ID, req.URL, req.Events, webhook.Options{
		Format:       format,
		Fields:       req.Fields,
		EventTypeIDs: req.EventTypeIDs,
	})
	if err != nil {
		h.logger.ErrorContext(r.Context(), "create webhook", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	out := webhookJSON(*wh)
	out["secret"] = secret
	h.writeJSON(w, http.StatusCreated, out)
}

// PatchWebhook updates the subscription and payload field selection of a webhook.
func (h *Handler) PatchWebhook(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())
	id := r.PathValue("id")
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)

	var req struct {
		Events       *[]string `json:"events"`
		Fields       *[]string `json:"fields"`
		EventTypeIDs *[]string `json:"event_type_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	format, err := h.webhookSvc.FormatForUser(r.Context(), user.ID, id)
	if err != nil {
		h.writeWebhookUpdateError(w, r, err)
		return
	}
	if req.Events != nil || req.Fields != nil {
		events := []string{webhook.EventBookingCreated}
		if req.Events != nil {
			events = *req.Events
		}
		if err := validateWebhookPayload(format, events, req.Fields != nil); err != nil {
			h.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if req.EventTypeIDs != nil && !h.validateWebhookEventTypes(w, r, user.ID, *req.EventTypeIDs) {
		return
	}
	if err := h.webhookSvc.Update(r.Context(), user.ID, id, webhook.Changes{
		Events:       req.Events,
		Fields:       req.Fields,
		EventTypeIDs: req.EventTypeIDs,
	}); err != nil {
		h.writeWebhookUpdateError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) writeWebhookUpdateError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, webhook.ErrNotFound) {
		h.writeError(w, http.StatusNotFound, "webhook not found")
		return
	}
	h.logger.ErrorContext(r.Context(), "update webhook", "error", err)
	h.writeError(w, http.StatusInternalServerError, "internal error")
}

func webhookFormat(format string) (string, error) {
	switch format {
	case "", webhook.FormatCalnode:
		return webhook.FormatCalnode, nil
	case webhook.FormatCalendly:
		return webhook.FormatCalendly, nil
	default:
		return "", errors.New("format must be calnode or calendly")
	}
}

func validateWebhookPayload(format string, events []string, hasFields bool) error {
	if len(events) == 0 {
		return errors.New("events must not be empty")
	}
	if format == webhook.FormatCalendly {
		if len(events) != 1 || events[0] != webhook.EventBookingCreated {
			return errors.New("Calendly-format webhooks support booking.created only")
		}
		if hasFields {
			return errors.New("Calendly-format webhooks use a fixed set of payload fields")
		}
		return nil
	}
	for _, event := range events {
		if !slices.Contains(validWebhookEvents, event) {
			return fmt.Errorf("unknown event: %s", event)
		}
	}
	return nil
}

// validateWebhookEventTypes uses the same ownership and host scope as the event types list.
func (h *Handler) validateWebhookEventTypes(w http.ResponseWriter, r *http.Request, userID string, ids []string) bool {
	if len(ids) == 0 {
		return true
	}
	pending := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		pending[id] = struct{}{}
	}
	if err := h.checkWebhookEventTypes(r.Context(), userID, pending); err != nil {
		h.logger.ErrorContext(r.Context(), "validate webhook event types", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return false
	}
	if len(pending) != 0 {
		h.writeError(w, http.StatusBadRequest, "event_type_ids must reference event types you own or host")
		return false
	}
	return true
}

func (h *Handler) checkWebhookEventTypes(ctx context.Context, userID string, pending map[string]struct{}) error {
	rows, err := h.db.QueryContext(ctx, "SELECT id FROM event_types WHERE "+eventTypeOwnedOrHosted, userID, userID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		delete(pending, id)
	}
	return rows.Err()
}

// PreviewWebhook returns a sample request body using the delivery serializer.
func (h *Handler) PreviewWebhook(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	var req struct {
		Format string   `json:"format"`
		Event  string   `json:"event"`
		Fields []string `json:"fields"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	format, err := webhookFormat(req.Format)
	if err == nil {
		err = validateWebhookPayload(format, []string{req.Event}, req.Fields != nil)
	}
	if err != nil {
		h.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	h.writeJSON(w, http.StatusOK, webhook.SamplePayload(format, req.Event, req.Fields))
}

func webhookJSON(wh webhook.Webhook) map[string]any {
	return map[string]any{
		"id":             wh.ID,
		"url":            wh.URL,
		"events":         wh.Events,
		"fields":         wh.Fields,
		"format":         wh.Format,
		"event_type_ids": wh.EventTypeIDs,
		"is_active":      wh.IsActive,
		"created_at":     wh.CreatedAt.UTC().Format(time.RFC3339),
	}
}

func (h *Handler) ListWebhooks(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())

	webhooks, err := h.webhookSvc.List(r.Context(), user.ID)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "list webhooks", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	items := make([]map[string]any, len(webhooks))
	for i, wh := range webhooks {
		items[i] = webhookJSON(wh)
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) DeleteWebhook(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())
	id := r.PathValue("id")

	if err := h.webhookSvc.Delete(r.Context(), user.ID, id); err != nil {
		if errors.Is(err, webhook.ErrNotFound) {
			h.writeError(w, http.StatusNotFound, "webhook not found")
			return
		}
		h.logger.ErrorContext(r.Context(), "delete webhook", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) ListWebhookDeliveries(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())
	webhookID := r.PathValue("id")

	deliveries, err := h.webhookSvc.ListDeliveries(r.Context(), user.ID, webhookID)
	if err != nil {
		if errors.Is(err, webhook.ErrNotFound) {
			h.writeError(w, http.StatusNotFound, "webhook not found")
			return
		}
		h.logger.ErrorContext(r.Context(), "list deliveries", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	items := make([]map[string]any, len(deliveries))
	for i, d := range deliveries {
		item := map[string]any{
			"id":            d.ID,
			"webhook_id":    d.WebhookID,
			"event":         d.Event,
			"status":        d.Status,
			"attempt_count": d.AttemptCount,
		}
		if d.BookingID != "" {
			item["booking_id"] = d.BookingID
		}
		if d.ResponseStatus != nil {
			item["response_status"] = *d.ResponseStatus
		}
		if d.LastAttemptedAt != nil {
			item["last_attempted_at"] = *d.LastAttemptedAt
		}
		items[i] = item
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// validateWebhookURL rejects a webhook URL whose host resolves (now) to a private/
// loopback address, unless the address is inside an operator-approved network
// (allowed, from WEBHOOK_ALLOWED_CIDRS) - the same SSRF check the worker re-applies
// at actual delivery time (netutil.ResolveSafeAllowing), since DNS can change between
// saving a URL and delivering to it.
func validateWebhookURL(ctx context.Context, u *url.URL, allowed []*net.IPNet) error {
	if _, err := netutil.ResolveSafeAllowing(ctx, u.Hostname(), allowed); err != nil {
		return fmt.Errorf("webhook URL must not resolve to a private or loopback address: %w", err)
	}
	return nil
}
