package handler

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpManagementRequest struct {
	pathValues map[string]string
	query      url.Values
	body       any
}

type mcpOK struct {
	OK bool `json:"ok"`
}

type mcpProfile struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Role     string `json:"role"`
	Timezone string `json:"timezone"`
}

func (h *Handler) mcpGetMyProfile(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, mcpProfile, error) {
	user, err := h.mcpManagementUser(ctx)
	if err != nil {
		return nil, mcpProfile{}, err
	}
	return nil, mcpProfile{ID: user.ID, Name: user.Name, Role: user.Role(), Timezone: user.IANATZ}, nil
}

func addMCPManagementTool[In, Out any](h *Handler, s *mcp.Server, tool *mcp.Tool, method string, endpoint http.HandlerFunc, request func(In) mcpManagementRequest) {
	if tool.Annotations == nil && method == http.MethodGet {
		tool.Annotations = &mcp.ToolAnnotations{ReadOnlyHint: true}
	}
	mcp.AddTool(s, tool, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		out, err := callMCPManagement[Out](ctx, h, method, endpoint, request(in))
		return nil, out, err
	})
}

// callMCPManagement invokes the JSON endpoint in-process with the MCP caller's
// identity so REST and MCP share authorization, validation, and side effects.
func callMCPManagement[Out any](ctx context.Context, h *Handler, method string, endpoint http.HandlerFunc, request mcpManagementRequest) (Out, error) {
	var out Out
	user, err := h.mcpManagementUser(ctx)
	if err != nil {
		return out, err
	}
	var body []byte
	if request.body != nil {
		body, err = json.Marshal(request.body)
		if err != nil {
			return out, fmt.Errorf("encode tool input: %w", err)
		}
	}
	r := httptest.NewRequestWithContext(context.WithValue(ctx, ctxKeyUser, user), method, "/", bytes.NewReader(body))
	r.URL.RawQuery = request.query.Encode()
	if request.body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	for name, value := range request.pathValues {
		r.SetPathValue(name, value)
	}
	w := httptest.NewRecorder()
	endpoint.ServeHTTP(w, r)
	if w.Code < http.StatusOK || w.Code >= http.StatusMultipleChoices {
		var failure struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &failure); err == nil && failure.Error != "" {
			return out, errors.New(failure.Error)
		}
		return out, fmt.Errorf("request failed with HTTP %d", w.Code)
	}
	response := w.Body.Bytes()
	if w.Code == http.StatusNoContent {
		response = []byte(`{"ok":true}`)
	}
	if err := json.Unmarshal(response, &out); err != nil {
		h.logger.ErrorContext(ctx, "decode MCP management response", "error", err)
		return out, errors.New("could not decode the management response")
	}
	return out, nil
}

func (h *Handler) mcpManagementUser(ctx context.Context) (AuthUser, error) {
	if caller, ok := mcpCallerFromContext(ctx); ok {
		if caller.LegacyGrant {
			return AuthUser{}, errors.New("reconnect Calnode and approve the updated permissions to use management tools")
		}
		if user, ok := userFromContext(ctx); ok && user.ID == caller.UserID {
			return user, nil
		}
		if caller.UserID == "" {
			return AuthUser{}, errors.New("MCP caller identity is required")
		}
		return h.mcpActiveUser(ctx, caller.UserID)
	}
	// The local stdio operator already has database access. Use the active
	// workspace owner's identity for operations that require a concrete actor.
	user, err := h.mcpActiveUser(ctx, "")
	if errors.Is(err, sql.ErrNoRows) {
		return AuthUser{}, errors.New("set up a workspace owner to use management tools over stdio")
	}
	return user, err
}

func (h *Handler) mcpActiveUser(ctx context.Context, id string) (AuthUser, error) {
	query := `SELECT id, email, name, iana_timezone, is_admin, is_owner FROM users WHERE archived_at IS NULL`
	var row *sql.Row
	if id == "" {
		row = h.db.QueryRowContext(ctx, query+` AND is_owner = 1 ORDER BY created_at, id LIMIT 1`)
	} else {
		row = h.db.QueryRowContext(ctx, query+` AND id = ?`, id)
	}
	var user AuthUser
	if err := row.Scan(&user.ID, &user.Email, &user.Name, &user.IANATZ, &user.IsAdmin, &user.IsOwner); err != nil {
		return AuthUser{}, fmt.Errorf("load MCP workspace user: %w", err)
	}
	user.IsAdmin = user.IsAdmin || user.IsOwner
	return user, nil
}
