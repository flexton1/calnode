package handler

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/calnode/calnode/internal/mailer"
	"github.com/calnode/calnode/internal/uid"
)

const inviteDuration = 7 * 24 * time.Hour

var errInviteEmailInUse = errors.New("a user with this email already exists")

type issuedInviteJSON struct {
	ID        string `json:"id"`
	Email     string `json:"email"`
	InviteURL string `json:"invite_url"`
	ExpiresAt string `json:"expires_at"`
	EmailSent bool   `json:"email_sent" jsonschema:"whether the mail provider accepted the invitation email; if false, share invite_url manually"`
}

func hashInviteToken(raw string) string {
	h := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(h[:])
}

// CreateInvite handles POST /v1/invites — admin generates an invite link for an email.
func (h *Handler) CreateInvite(w http.ResponseWriter, r *http.Request) {
	admin, ok := userFromContext(r.Context())
	if !ok || !admin.IsAdmin {
		h.writeError(w, http.StatusForbidden, "admin access required")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var req struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if strings.TrimSpace(req.Email) == "" {
		h.writeError(w, http.StatusBadRequest, "email is required")
		return
	}

	invite, err := h.issueInvite(r.Context(), admin, req.Email, "")
	if h.writeIssueInviteError(w, r, err) {
		return
	}

	h.writeJSON(w, http.StatusCreated, struct {
		issuedInviteJSON
		Note string `json:"note"`
	}{invite, "This link expires in 7 days and is locked to " + invite.Email + ". Share it only with the intended recipient."})
}

// issueInvite replaces pending links for an address and attempts to email the
// new link after it is committed. For a resend, previousID supplies the address.
func (h *Handler) issueInvite(ctx context.Context, admin AuthUser, email, previousID string) (issuedInviteJSON, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return issuedInviteJSON{}, err
	}
	token := hex.EncodeToString(raw)

	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return issuedInviteJSON{}, err
	}
	defer tx.Rollback() //nolint:errcheck
	if previousID != "" {
		if err := tx.QueryRowContext(ctx,
			`SELECT email FROM invite_tokens WHERE id = ? AND used_at IS NULL`, previousID).Scan(&email); err != nil {
			return issuedInviteJSON{}, err
		}
	}
	address, err := normalizeSchedulingEmail(email)
	if err != nil {
		return issuedInviteJSON{}, err
	}
	invite := issuedInviteJSON{
		ID:        uid.New(),
		Email:     strings.ToLower(address),
		InviteURL: h.baseURL + "/admin/invite/" + token,
		ExpiresAt: time.Now().UTC().Add(inviteDuration).Format(time.RFC3339),
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE email = ?)`, invite.Email).Scan(&exists); err != nil {
		return issuedInviteJSON{}, err
	}
	if exists {
		return issuedInviteJSON{}, errInviteEmailInUse
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM invite_tokens WHERE (email = ? OR id = ?) AND used_at IS NULL`, invite.Email, previousID); err != nil {
		return issuedInviteJSON{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO invite_tokens (id, email, token_hash, created_by, expires_at)
		VALUES (?, ?, ?, ?, ?)`,
		invite.ID, invite.Email, hashInviteToken(token), admin.ID, invite.ExpiresAt); err != nil {
		return issuedInviteJSON{}, err
	}
	if err := tx.Commit(); err != nil {
		return issuedInviteJSON{}, err
	}

	if h.isEmailEnabled() {
		locale := h.operatorLocale(ctx)
		err := h.mailer.Send(ctx, mailer.Message{
			To:      []string{invite.Email},
			Subject: locale.T("email_invite_subject"),
			Text: locale.Tf("email_invite_text", admin.Name) + "\n\n" + invite.InviteURL + "\n\n" +
				locale.T("email_invite_ignore"),
		})
		if err != nil {
			h.logger.ErrorContext(ctx, "invite: send email", "invite_id", invite.ID, "error", err)
		}
		invite.EmailSent = err == nil
	}
	return invite, nil
}

// ResendInvite handles POST /v1/invites/{id}/resend — admin re-issues a pending
// invite with a fresh token + expiry and re-sends the email. The original token
// can't be recovered (only its hash is stored), so resend mints a new link.
func (h *Handler) ResendInvite(w http.ResponseWriter, r *http.Request) {
	admin, ok := userFromContext(r.Context())
	if !ok || !admin.IsAdmin {
		h.writeError(w, http.StatusForbidden, "admin access required")
		return
	}
	id := r.PathValue("id")
	if id == "" {
		h.writeError(w, http.StatusNotFound, "invite not found or already used")
		return
	}
	invite, err := h.issueInvite(r.Context(), admin, "", id)
	if h.writeIssueInviteError(w, r, err) {
		return
	}
	h.writeJSON(w, http.StatusOK, invite)
}

func (h *Handler) writeIssueInviteError(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, sql.ErrNoRows):
		h.writeError(w, http.StatusNotFound, "invite not found or already used")
	case errors.Is(err, errInvalidSchedulingEmail):
		h.writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, errInviteEmailInUse):
		h.writeError(w, http.StatusConflict, err.Error())
	default:
		h.logger.ErrorContext(r.Context(), "invite: issue", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
	}
	return true
}

// ListInvites handles GET /v1/invites — returns all pending (unused, non-expired) invites.
func (h *Handler) ListInvites(w http.ResponseWriter, r *http.Request) {
	admin, ok := userFromContext(r.Context())
	if !ok || !admin.IsAdmin {
		h.writeError(w, http.StatusForbidden, "admin access required")
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	rows, err := h.db.QueryContext(r.Context(), `
		SELECT id, email, expires_at, created_by
		FROM invite_tokens
		WHERE used_at IS NULL AND expires_at > ?
		ORDER BY expires_at ASC`, now)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "list invites: query", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	defer rows.Close()

	type invite struct {
		ID        string `json:"id"`
		Email     string `json:"email"`
		ExpiresAt string `json:"expires_at"`
		CreatedBy string `json:"created_by"`
	}
	var out []invite
	for rows.Next() {
		var inv invite
		if err := rows.Scan(&inv.ID, &inv.Email, &inv.ExpiresAt, &inv.CreatedBy); err != nil {
			continue
		}
		out = append(out, inv)
	}
	if out == nil {
		out = []invite{}
	}
	h.writeJSON(w, http.StatusOK, out)
}

// RevokeInvite handles DELETE /v1/invites/{id} — admin cancels a pending invite.
func (h *Handler) RevokeInvite(w http.ResponseWriter, r *http.Request) {
	admin, ok := userFromContext(r.Context())
	if !ok || !admin.IsAdmin {
		h.writeError(w, http.StatusForbidden, "admin access required")
		return
	}
	id := r.PathValue("id")
	res, err := h.db.ExecContext(r.Context(),
		`DELETE FROM invite_tokens WHERE id = ? AND used_at IS NULL`, id)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "revoke invite: delete", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		h.writeError(w, http.StatusNotFound, "invite not found or already used")
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// GetInvite handles GET /v1/invites/{token} — public. Validates the token and
// returns the locked email so the claim form can pre-fill it.
func (h *Handler) GetInvite(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	tokenHash := hashInviteToken(token)
	now := time.Now().UTC().Format(time.RFC3339)

	var id, email string
	err := h.db.QueryRowContext(r.Context(), `
		SELECT id, email FROM invite_tokens
		WHERE token_hash = ? AND used_at IS NULL AND expires_at > ?`,
		tokenHash, now).Scan(&id, &email)
	if err != nil {
		h.writeError(w, http.StatusNotFound, "invite not found or expired")
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"id": id, "email": email})
}

// ClaimInvite handles POST /v1/invites/{token}/claim — public. Creates the user
// account from a valid invite token.
func (h *Handler) ClaimInvite(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	tokenHash := hashInviteToken(token)
	now := time.Now().UTC().Format(time.RFC3339)

	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var req struct {
		Name     string `json:"name"`
		Password string `json:"password"`
		Timezone string `json:"timezone"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || req.Password == "" {
		h.writeError(w, http.StatusBadRequest, "name and password are required")
		return
	}
	if msg := validatePassword(req.Password); msg != "" {
		h.writeError(w, http.StatusBadRequest, msg)
		return
	}
	if req.Timezone == "" {
		req.Timezone = "UTC"
	}

	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "claim invite: begin tx", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	defer tx.Rollback() //nolint:errcheck

	var inviteID, email string
	if err := tx.QueryRowContext(r.Context(), `
		SELECT id, email FROM invite_tokens
		WHERE token_hash = ? AND used_at IS NULL AND expires_at > ?`,
		tokenHash, now).Scan(&inviteID, &email); err != nil {
		h.writeError(w, http.StatusNotFound, "invite not found or expired")
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "claim invite: bcrypt", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	userID := uid.New()
	if _, err := tx.ExecContext(r.Context(), `
		INSERT INTO users (id, email, name, iana_timezone, is_admin, email_login, password_hash)
		VALUES (?, ?, ?, ?, 0, 1, ?)`,
		userID, email, req.Name, req.Timezone, string(hash)); err != nil {
		h.logger.ErrorContext(r.Context(), "claim invite: insert user", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	if _, err := tx.ExecContext(r.Context(),
		`UPDATE invite_tokens SET used_at = ? WHERE id = ?`, now, inviteID); err != nil {
		h.logger.ErrorContext(r.Context(), "claim invite: mark used", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	if err := tx.Commit(); err != nil {
		h.logger.ErrorContext(r.Context(), "claim invite: commit", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	if err := h.createSession(r.Context(), w, userID); err != nil {
		h.logger.ErrorContext(r.Context(), "claim invite: create session", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	h.writeJSON(w, http.StatusCreated, map[string]any{
		"user_id": userID,
		"email":   email,
		"name":    req.Name,
	})
}
