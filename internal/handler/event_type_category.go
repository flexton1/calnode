package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/calnode/calnode/internal/db"
	"github.com/calnode/calnode/internal/uid"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

var errCategoryNameExists = errors.New("event type category name already exists")

type eventTypeCategory struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ListEventTypeCategories supplies category choices to workspace members.
func (h *Handler) ListEventTypeCategories(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.QueryContext(r.Context(), `SELECT id, name FROM event_type_categories ORDER BY name`)
	if err != nil {
		h.writeCategoryError(w, r, "list event type categories", err)
		return
	}
	defer rows.Close()

	items := make([]eventTypeCategory, 0)
	for rows.Next() {
		var category eventTypeCategory
		if err := rows.Scan(&category.ID, &category.Name); err != nil {
			h.writeCategoryError(w, r, "scan event type category", err)
			return
		}
		items = append(items, category)
	}
	if err := rows.Err(); err != nil {
		h.writeCategoryError(w, r, "read event type categories", err)
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) CreateEventTypeCategory(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAdmin(w, r); !ok {
		return
	}
	name, ok := h.readCategoryName(w, r)
	if !ok {
		return
	}
	category, err := h.saveCategoryName(r.Context(), uid.New(), name, `
		INSERT INTO event_type_categories (name, id) VALUES (?, ?) RETURNING id, name`)
	if err != nil {
		h.writeCategoryError(w, r, "create event type category", err)
		return
	}
	h.writeJSON(w, http.StatusCreated, category)
}

func (h *Handler) UpdateEventTypeCategory(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAdmin(w, r); !ok {
		return
	}
	name, ok := h.readCategoryName(w, r)
	if !ok {
		return
	}
	category, err := h.saveCategoryName(r.Context(), r.PathValue("id"), name, `
		UPDATE event_type_categories SET name = ? WHERE id = ? RETURNING id, name`)
	if err != nil {
		h.writeCategoryError(w, r, "update event type category", err)
		return
	}
	h.writeJSON(w, http.StatusOK, category)
}

func (h *Handler) saveCategoryName(ctx context.Context, id, name, statement string) (eventTypeCategory, error) {
	var category eventTypeCategory
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return category, err
	}
	defer tx.Rollback() //nolint:errcheck

	// Write first so SQLite serializes concurrent category changes before the name
	// check. Roll back if an existing name differs only by Unicode case or form.
	if err := tx.QueryRowContext(ctx, statement, name, id).Scan(&category.ID, &category.Name); err != nil {
		return category, err
	}
	if err := checkCategoryName(ctx, tx, category); err != nil {
		return category, err
	}
	return category, tx.Commit()
}

func checkCategoryName(ctx context.Context, tx *sql.Tx, category eventTypeCategory) error {
	rows, err := tx.QueryContext(ctx, `SELECT name FROM event_type_categories WHERE id != ?`, category.ID)
	if err != nil {
		return err
	}
	defer rows.Close()

	fold := cases.Fold()
	name := fold.String(norm.NFC.String(category.Name))
	for rows.Next() {
		var other string
		if err := rows.Scan(&other); err != nil {
			return err
		}
		if fold.String(norm.NFC.String(other)) == name {
			return errCategoryNameExists
		}
	}
	return rows.Err()
}

func (h *Handler) DeleteEventTypeCategory(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAdmin(w, r); !ok {
		return
	}
	var id string
	err := h.db.QueryRowContext(r.Context(), `DELETE FROM event_type_categories WHERE id = ? RETURNING id`, r.PathValue("id")).Scan(&id)
	if err != nil {
		h.writeCategoryError(w, r, "delete event type category", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) readCategoryName(w http.ResponseWriter, r *http.Request) (string, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var body struct {
		Name string `json:"name"`
	}
	decoder := json.NewDecoder(r.Body)
	var trailing json.RawMessage
	if err := decoder.Decode(&body); err != nil || decoder.Decode(&trailing) != io.EOF {
		h.writeError(w, http.StatusBadRequest, "invalid JSON")
		return "", false
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || utf8.RuneCountInString(name) > 80 || strings.ContainsAny(name, "\u2028\u2029") ||
		strings.IndexFunc(name, unicode.IsControl) >= 0 {
		h.writeError(w, http.StatusBadRequest, "category name must contain between 1 and 80 characters on one line")
		return "", false
	}
	return name, true
}

func (h *Handler) writeCategoryError(w http.ResponseWriter, r *http.Request, operation string, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		h.writeError(w, http.StatusNotFound, "event type category not found")
	case errors.Is(err, errCategoryNameExists), db.IsUniqueViolation(err):
		h.writeError(w, http.StatusConflict, "an event type category with that name already exists")
	default:
		h.logger.ErrorContext(r.Context(), operation, "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
	}
}
