package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/calnode/calnode/internal/uid"
)

// EventHost is a resolved host of an event type (used by slot generation and
// booking-time assignment). Archived users are excluded by resolveEventTypeHosts.
type EventHost struct {
	UserID   string
	Role     string // required | rotation | optional
	Priority int
}

type eventTypeHostInput struct {
	UserID   string `json:"user_id"`
	Role     string `json:"role"`
	Priority int    `json:"priority"`
}

// resolveEventTypeHosts returns an event type's active (non-archived) hosts.
// Archived members are skipped so they're never offered or assigned.
func (h *Handler) resolveEventTypeHosts(ctx context.Context, eventTypeID string) ([]EventHost, error) {
	rows, err := h.db.QueryContext(ctx, `
		SELECT eth.user_id, eth.role, eth.priority
		FROM event_type_hosts eth
		JOIN users u ON u.id = eth.user_id
		WHERE eth.event_type_id = ? AND u.archived_at IS NULL
		ORDER BY eth.priority ASC, eth.user_id ASC`, eventTypeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EventHost
	for rows.Next() {
		var e EventHost
		if err := rows.Scan(&e.UserID, &e.Role, &e.Priority); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// canManageEventType is the one rule for who may change an event type: its owner, or
// any admin (the instance owner is always an admin). Assigned hosts are not on the
// list - they see the event type read-only. Admins get every event type for the same
// reason they get every booking (§6): with only the owner able to edit, a shared
// round-robin event type owned by a shared account could be changed only by signing
// in as that account (discussion #155).
func canManageEventType(user AuthUser, ownerID string) bool {
	return ownerID == user.ID || user.IsAdmin
}

// eventTypeForEditor resolves an event type the caller may manage from its slug and
// returns its id and its owner's id. Returns "" (and writes the response) if there is
// no such event type or the caller may not manage it; both are a 404, as before, so a
// member cannot probe for slugs they have no access to.
//
// The owner id is what per-owner checks must use when an admin edits someone else's
// event type: location validation, for one, asks whether the OWNER's calendar or Zoom
// account can mint links, the same rule as when the owner edits it. At booking time a
// Meet, Teams or Zoom link is minted by the primary host's account, and the primary
// host need not be the owner.
func (h *Handler) eventTypeForEditor(w http.ResponseWriter, r *http.Request, slug string, user AuthUser) (id, ownerID string) {
	err := h.db.QueryRowContext(r.Context(),
		`SELECT id, user_id FROM event_types WHERE slug = ?`, slug).Scan(&id, &ownerID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !canManageEventType(user, ownerID)) {
		h.writeError(w, http.StatusNotFound, "event type not found")
		return "", ""
	}
	if err != nil {
		h.logger.ErrorContext(r.Context(), "event type: resolve for editor", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return "", ""
	}
	return id, ownerID
}

// logForeignEventTypeChange records a change an admin made to an event type they do
// not own. There is no audit table; this follows TransferEventType, which logs
// ownership changes the same way, so the line can be found next to it.
func (h *Handler) logForeignEventTypeChange(ctx context.Context, action, etID, ownerID string, actor AuthUser) {
	if ownerID == actor.ID {
		return
	}
	h.logger.InfoContext(ctx, "event type changed by admin",
		"action", action, "event_type_id", etID, "owner", ownerID, "actor", actor.ID)
}

// ListEventTypeHosts handles GET /v1/event-types/{slug}/hosts.
func (h *Handler) ListEventTypeHosts(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())
	etID, _ := h.eventTypeForEditor(w, r, r.PathValue("slug"), user)
	if etID == "" {
		return
	}

	rows, err := h.db.QueryContext(r.Context(), `
		SELECT eth.user_id, u.name, u.email, COALESCE(u.avatar_url,''), eth.role, eth.priority, u.archived_at
		FROM event_type_hosts eth
		JOIN users u ON u.id = eth.user_id
		WHERE eth.event_type_id = ?
		ORDER BY eth.priority ASC, u.name ASC`, etID)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "list event type hosts", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	defer rows.Close()

	type hostRow struct {
		UserID    string `json:"user_id"`
		Name      string `json:"name"`
		Email     string `json:"email"`
		AvatarURL string `json:"avatar_url,omitempty"`
		Role      string `json:"role"`
		Priority  int    `json:"priority"`
		Archived  bool   `json:"archived"`
	}
	out := []hostRow{}
	for rows.Next() {
		var hr hostRow
		var archivedAt sql.NullString
		if err := rows.Scan(&hr.UserID, &hr.Name, &hr.Email, &hr.AvatarURL, &hr.Role, &hr.Priority, &archivedAt); err != nil {
			continue
		}
		hr.Archived = archivedAt.Valid
		out = append(out, hr)
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// SetEventTypeHosts handles PUT /v1/event-types/{slug}/hosts — replaces the
// entire host list. Body: {"hosts":[{"user_id","role","priority"}]}.
func (h *Handler) SetEventTypeHosts(w http.ResponseWriter, r *http.Request) {
	h.setEventTypeHosts(w, r, false)
}

func (h *Handler) setEventTypeHosts(w http.ResponseWriter, r *http.Request, requireCompatibleRouting bool) {
	user, _ := userFromContext(r.Context())
	slug := r.PathValue("slug")
	etID, _ := h.eventTypeForEditor(w, r, slug, user)
	if etID == "" {
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var req struct {
		Hosts []eventTypeHostInput `json:"hosts"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "set hosts: begin tx", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	defer tx.Rollback() //nolint:errcheck

	var ownerID, routingMode string
	err = tx.QueryRowContext(r.Context(), `SELECT user_id, routing_mode FROM event_types WHERE id = ? AND slug = ?`, etID, slug).
		Scan(&ownerID, &routingMode)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !canManageEventType(user, ownerID)) {
		h.writeError(w, http.StatusNotFound, "event type not found")
		return
	}
	if err != nil {
		h.logger.ErrorContext(r.Context(), "set hosts: recheck event type", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if !requireCompatibleRouting {
		routingMode = ""
	}
	if err := replaceEventTypeHosts(r.Context(), tx, etID, routingMode, req.Hosts); err != nil {
		h.writeEventTypeHostsError(w, r, err)
		return
	}
	if err := tx.Commit(); err != nil {
		h.logger.ErrorContext(r.Context(), "set hosts: commit", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	h.logForeignEventTypeChange(r.Context(), "set_hosts", etID, ownerID, user)
	h.ListEventTypeHosts(w, r)
}

type invalidEventTypeHosts string

func (e invalidEventTypeHosts) Error() string { return string(e) }

func (h *Handler) writeEventTypeHostsError(w http.ResponseWriter, r *http.Request, err error) {
	var invalid invalidEventTypeHosts
	if errors.As(err, &invalid) {
		h.writeError(w, http.StatusBadRequest, invalid.Error())
		return
	}
	h.logger.ErrorContext(r.Context(), "replace event type hosts", "error", err)
	h.writeError(w, http.StatusInternalServerError, "internal error")
}

// replaceEventTypeHosts validates and writes the host list within the caller's
// transaction. A blank routingMode keeps the REST PUT's standalone behavior.
func replaceEventTypeHosts(ctx context.Context, tx *sql.Tx, etID, routingMode string, hosts []eventTypeHostInput) error {
	if len(hosts) == 0 {
		return invalidEventTypeHosts("an event type needs at least one host")
	}
	seen := make(map[string]bool, len(hosts))
	var hasRequired, hasRotation bool
	for _, host := range hosts {
		if host.UserID == "" {
			return invalidEventTypeHosts("each host needs a user_id")
		}
		if seen[host.UserID] {
			return invalidEventTypeHosts("a member can only appear once in the host list")
		}
		seen[host.UserID] = true
		switch host.Role {
		case "required":
			hasRequired = true
		case "rotation":
			hasRotation = true
		case "optional":
		default:
			return invalidEventTypeHosts("host role must be 'required', 'rotation', or 'optional'")
		}
	}
	switch {
	case !hasRequired && !hasRotation:
		return invalidEventTypeHosts("at least one host must be required or in the rotation")
	case routingMode == "round_robin" && !hasRotation:
		return invalidEventTypeHosts("round-robin routing needs at least one rotation host")
	case routingMode != "" && routingMode != "round_robin" && !hasRequired:
		return invalidEventTypeHosts("fixed and collective routing need at least one required host")
	}

	for _, host := range hosts {
		var archivedAt sql.NullString
		err := tx.QueryRowContext(ctx,
			`SELECT archived_at FROM users WHERE id = ?`, host.UserID).Scan(&archivedAt)
		if errors.Is(err, sql.ErrNoRows) {
			return invalidEventTypeHosts("host not found: " + host.UserID)
		}
		if err != nil {
			return fmt.Errorf("validate host: %w", err)
		}
		if archivedAt.Valid {
			return invalidEventTypeHosts("cannot add an archived member as a host")
		}
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM event_type_hosts WHERE event_type_id = ?`, etID); err != nil {
		return fmt.Errorf("clear hosts: %w", err)
	}
	for _, host := range hosts {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO event_type_hosts (id, event_type_id, user_id, role, priority)
			VALUES (?, ?, ?, ?, ?)`,
			uid.New(), etID, host.UserID, host.Role, host.Priority); err != nil {
			return fmt.Errorf("insert host: %w", err)
		}
	}
	return nil
}
