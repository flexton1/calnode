package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"

	"github.com/calnode/calnode/internal/db"
	"github.com/calnode/calnode/internal/uid"
)

type availRuleJSON struct {
	ID          string  `json:"id"`
	EventTypeID *string `json:"event_type_id"`
	DayOfWeek   int     `json:"day_of_week"`
	StartTime   string  `json:"start_time"`
	EndTime     string  `json:"end_time"`
}

// CreateAvailabilityRule handles POST /v1/availability-rules.
func (h *Handler) CreateAvailabilityRule(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)

	var req struct {
		EventTypeID *string `json:"event_type_id"`
		DayOfWeek   int     `json:"day_of_week"`
		StartTime   string  `json:"start_time"`
		EndTime     string  `json:"end_time"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.StartTime == "" || req.EndTime == "" {
		h.writeError(w, http.StatusBadRequest, "start_time and end_time are required (HH:MM)")
		return
	}
	if req.DayOfWeek < 0 || req.DayOfWeek > 6 {
		h.writeError(w, http.StatusBadRequest, "day_of_week must be 0 (Sun) through 6 (Sat)")
		return
	}
	if message := validateAvailabilityRuleTimes(req.StartTime, req.EndTime); message != "" {
		h.writeError(w, http.StatusBadRequest, message)
		return
	}

	rule := availRuleJSON{
		ID:          uid.New(),
		EventTypeID: req.EventTypeID,
		DayOfWeek:   req.DayOfWeek,
		StartTime:   req.StartTime,
		EndTime:     req.EndTime,
	}
	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "create availability rule: begin transaction", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	defer tx.Rollback() //nolint:errcheck
	if !h.checkGlobalAvailabilityRule(w, r.Context(), tx, user.ID, rule) {
		return
	}
	_, err = tx.ExecContext(r.Context(), `
		INSERT INTO availability_rules (id, user_id, event_type_id, day_of_week, start_time, end_time)
		VALUES (?, ?, ?, ?, ?, ?)`,
		rule.ID, user.ID, rule.EventTypeID, rule.DayOfWeek, rule.StartTime, rule.EndTime)
	if err != nil {
		if db.IsUniqueViolation(err) {
			h.writeError(w, http.StatusConflict, "a rule for this day and time already exists")
			return
		}
		h.logger.ErrorContext(r.Context(), "create availability rule", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	if err := tx.Commit(); err != nil {
		h.logger.ErrorContext(r.Context(), "create availability rule: commit", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	h.writeJSON(w, http.StatusCreated, rule)
}

// ListAvailabilityRules handles GET /v1/availability-rules.
// Optional query param: ?event_type_id=<id> to filter; omit for global rules.
func (h *Handler) ListAvailabilityRules(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())

	var (
		rows *sql.Rows
		err  error
	)
	if etID := r.URL.Query().Get("event_type_id"); etID != "" {
		rows, err = h.db.QueryContext(r.Context(), `
			SELECT id, event_type_id, day_of_week, start_time, end_time
			FROM availability_rules
			WHERE user_id = ? AND event_type_id = ?
			ORDER BY day_of_week, start_time`, user.ID, etID)
	} else {
		rows, err = h.db.QueryContext(r.Context(), `
			SELECT id, event_type_id, day_of_week, start_time, end_time
			FROM availability_rules
			WHERE user_id = ?
			ORDER BY day_of_week, start_time`, user.ID)
	}
	if err != nil {
		h.logger.ErrorContext(r.Context(), "list availability rules", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	defer rows.Close()

	items := make([]availRuleJSON, 0)
	for rows.Next() {
		var rule availRuleJSON
		var etID sql.NullString
		if err := rows.Scan(&rule.ID, &etID, &rule.DayOfWeek, &rule.StartTime, &rule.EndTime); err != nil {
			h.logger.ErrorContext(r.Context(), "scan availability rule", "error", err)
			h.writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if etID.Valid {
			rule.EventTypeID = &etID.String
		}
		items = append(items, rule)
	}
	if err := rows.Err(); err != nil {
		h.logger.ErrorContext(r.Context(), "list availability rules rows", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// UpdateAvailabilityRule handles PATCH /v1/availability-rules/{id}.
func (h *Handler) UpdateAvailabilityRule(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())
	id := r.PathValue("id")
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)

	var req struct {
		EventTypeId json.RawMessage `json:"event_type_id"` // `nil` = leave alone, `null` = clear
		DayOfWeek   *int            `json:"day_of_week"`
		StartTime   *string         `json:"start_time"`
		EndTime     *string         `json:"end_time"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.DayOfWeek != nil && (*req.DayOfWeek < 0 || *req.DayOfWeek > 6) {
		h.writeError(w, http.StatusBadRequest, "day_of_week must be 0 (Sun) through 6 (Sat)")
		return
	}

	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "update availability rule: begin transaction", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	defer tx.Rollback() //nolint:errcheck
	var current availRuleJSON
	err = tx.QueryRowContext(r.Context(),
		`SELECT id, event_type_id, day_of_week, start_time, end_time
		 FROM availability_rules WHERE id = ? AND user_id = ?`, id, user.ID).
		Scan(&current.ID, &current.EventTypeID, &current.DayOfWeek, &current.StartTime, &current.EndTime)
	if err == sql.ErrNoRows {
		h.writeError(w, http.StatusNotFound, "rule not found")
		return
	}
	if err != nil {
		h.logger.ErrorContext(r.Context(), "update availability rule: fetch", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	original := current

	if req.EventTypeId != nil {
		var etId *string
		if err := json.Unmarshal(req.EventTypeId, &etId); err != nil {
			h.writeError(w, http.StatusBadRequest, "event_type_id must be a string")
			return
		}

		current.EventTypeID = etId
	}

	if req.DayOfWeek != nil {
		current.DayOfWeek = *req.DayOfWeek
	}
	if req.StartTime != nil {
		current.StartTime = *req.StartTime
	}
	if req.EndTime != nil {
		current.EndTime = *req.EndTime
	}
	if message := validateAvailabilityRuleTimes(current.StartTime, current.EndTime); message != "" {
		h.writeError(w, http.StatusBadRequest, message)
		return
	}

	if current != original && !h.checkGlobalAvailabilityRule(w, r.Context(), tx, user.ID, current) {
		return
	}
	_, err = tx.ExecContext(r.Context(),
		`UPDATE availability_rules SET event_type_id=?, day_of_week=?, start_time=?, end_time=? WHERE id=? AND user_id=?`,
		current.EventTypeID, current.DayOfWeek, current.StartTime, current.EndTime, id, user.ID)
	if err != nil {
		if db.IsUniqueViolation(err) {
			h.writeError(w, http.StatusConflict, "a rule for this day and time already exists")
			return
		}
		h.logger.ErrorContext(r.Context(), "update availability rule", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if err := tx.Commit(); err != nil {
		h.logger.ErrorContext(r.Context(), "update availability rule: commit", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	h.writeJSON(w, http.StatusOK, current)
}

// SQLite's unique constraint allows duplicate rows when event_type_id is NULL.
// Check global rules inside the write transaction to keep the same conflict behavior.
func (h *Handler) checkGlobalAvailabilityRule(w http.ResponseWriter, ctx context.Context, tx *sql.Tx, userID string, rule availRuleJSON) bool {
	if rule.EventTypeID != nil {
		return true
	}
	var duplicate bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS(SELECT 1 FROM availability_rules
		WHERE user_id = ? AND event_type_id IS NULL AND day_of_week = ?
		  AND start_time = ? AND end_time = ? AND id != ?)`,
		userID, rule.DayOfWeek, rule.StartTime, rule.EndTime, rule.ID).Scan(&duplicate); err != nil {
		h.logger.ErrorContext(ctx, "check global availability rule", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return false
	}
	if duplicate {
		h.writeError(w, http.StatusConflict, "a rule for this day and time already exists")
		return false
	}
	return true
}

func validateAvailabilityRuleTimes(start, end string) string {
	if !validHHMM(start) || !validHHMM(end) {
		return "start_time and end_time must be HH:MM (e.g. 09:00)"
	}
	if start >= end {
		return "end_time must be after start_time"
	}
	return ""
}

// DeleteAvailabilityRule handles DELETE /v1/availability-rules/{id}.
func (h *Handler) DeleteAvailabilityRule(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())
	id := r.PathValue("id")

	res, err := h.db.ExecContext(r.Context(),
		`DELETE FROM availability_rules WHERE id = ? AND user_id = ?`, id, user.ID)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "delete availability rule", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		h.writeError(w, http.StatusNotFound, "rule not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
