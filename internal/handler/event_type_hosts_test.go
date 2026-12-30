package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/calnode/calnode/internal/handler"
)

type hostsResp struct {
	Items []struct {
		UserID   string `json:"user_id"`
		Role     string `json:"role"`
		Priority int    `json:"priority"`
		Archived bool   `json:"archived"`
	} `json:"items"`
}

func getHosts(t *testing.T, h *handler.Handler, slug, key string) hostsResp {
	t.Helper()
	req := authReq(http.MethodGet, "/v1/event-types/"+slug+"/hosts", "", key)
	req.SetPathValue("slug", slug)
	rec := httptest.NewRecorder()
	h.RequireAuth(h.ListEventTypeHosts)(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("get hosts: %d — %s", rec.Code, rec.Body.String())
	}
	var resp hostsResp
	json.Unmarshal(rec.Body.Bytes(), &resp)
	return resp
}

func putHosts(t *testing.T, h *handler.Handler, slug, key, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := authReq(http.MethodPut, "/v1/event-types/"+slug+"/hosts", body, key)
	req.SetPathValue("slug", slug)
	rec := httptest.NewRecorder()
	h.RequireAuth(h.SetEventTypeHosts)(rec, req)
	return rec
}

func TestEventTypeHosts_ownerSeededAsRequired(t *testing.T) {
	h, _, key, ownerID := setupWorkspaceWithDB(t)
	slug, _ := seedEventTypeHTTP(t, h, key)

	hosts := getHosts(t, h, slug, key)
	if len(hosts.Items) != 1 {
		t.Fatalf("got %d hosts; want 1 (owner seeded)", len(hosts.Items))
	}
	if hosts.Items[0].UserID != ownerID || hosts.Items[0].Role != "required" {
		t.Errorf("seeded host = %+v; want owner as required", hosts.Items[0])
	}
}

func TestEventTypeHosts_replaceWithRotation(t *testing.T) {
	h, database, key, ownerID := setupWorkspaceWithDB(t)
	database.Exec(`INSERT INTO users (id,email,name,iana_timezone,is_admin) VALUES ('u2','u2@example.com','Two','UTC',0)`)
	slug, _ := seedEventTypeHTTP(t, h, key)

	body := fmt.Sprintf(`{"hosts":[{"user_id":%q,"role":"rotation","priority":0},{"user_id":"u2","role":"rotation","priority":1}]}`, ownerID)
	if rec := putHosts(t, h, slug, key, body); rec.Code != http.StatusOK {
		t.Fatalf("put hosts: %d — %s", rec.Code, rec.Body.String())
	}
	hosts := getHosts(t, h, slug, key)
	if len(hosts.Items) != 2 {
		t.Fatalf("got %d hosts; want 2", len(hosts.Items))
	}
	for _, hh := range hosts.Items {
		if hh.Role != "rotation" {
			t.Errorf("host %s role = %s; want rotation", hh.UserID, hh.Role)
		}
	}
}

func TestEventTypeHosts_rejectsAllOptional(t *testing.T) {
	h, _, key, ownerID := setupWorkspaceWithDB(t)
	slug, _ := seedEventTypeHTTP(t, h, key)
	body := fmt.Sprintf(`{"hosts":[{"user_id":%q,"role":"optional","priority":0}]}`, ownerID)
	if rec := putHosts(t, h, slug, key, body); rec.Code != http.StatusBadRequest {
		t.Errorf("all-optional: got %d; want 400 — %s", rec.Code, rec.Body.String())
	}
}

func TestEventTypeHosts_rejectsEmpty(t *testing.T) {
	h, _, key, _ := setupWorkspaceWithDB(t)
	slug, _ := seedEventTypeHTTP(t, h, key)
	if rec := putHosts(t, h, slug, key, `{"hosts":[]}`); rec.Code != http.StatusBadRequest {
		t.Errorf("empty: got %d; want 400", rec.Code)
	}
}

func TestEventTypeHosts_rejectsArchived(t *testing.T) {
	h, database, key, ownerID := setupWorkspaceWithDB(t)
	database.Exec(`INSERT INTO users (id,email,name,iana_timezone,is_admin,archived_at) VALUES ('u2','u2@example.com','Two','UTC',0,'2026-01-01T00:00:00Z')`)
	slug, _ := seedEventTypeHTTP(t, h, key)
	body := fmt.Sprintf(`{"hosts":[{"user_id":%q,"role":"required","priority":0},{"user_id":"u2","role":"rotation","priority":0}]}`, ownerID)
	if rec := putHosts(t, h, slug, key, body); rec.Code != http.StatusBadRequest {
		t.Errorf("archived host: got %d; want 400 — %s", rec.Code, rec.Body.String())
	}
}

func TestPatchEventType_updatesRoutingAndHostsAtomically(t *testing.T) {
	h, database, key, ownerID := setupWorkspaceWithDB(t)
	if _, err := database.Exec(`INSERT INTO users (id,email,name,iana_timezone,is_admin,archived_at)
		VALUES ('archived', 'archived@example.com', 'Archived', 'UTC', 0, '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	slug, id := seedEventTypeHTTP(t, h, key)
	patch := func(fromSlug, body string) *httptest.ResponseRecorder {
		req := authReq(http.MethodPatch, "/v1/event-types/"+fromSlug, body, key)
		req.SetPathValue("slug", fromSlug)
		rec := httptest.NewRecorder()
		h.RequireAuth(h.PatchEventType)(rec, req)
		return rec
	}

	for _, invalidHosts := range []string{
		`[]`,
		fmt.Sprintf(`[{"user_id":%q,"role":"required"}]`, ownerID),
		`[{"user_id":"archived","role":"rotation"}]`,
	} {
		rec := patch(slug, fmt.Sprintf(`{"slug":"renamed","routing_mode":"round_robin","msg_acceptance":"Remember to RSVP","hosts":%s}`, invalidHosts))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("invalid host patch %s: %d — %s", invalidHosts, rec.Code, rec.Body.String())
		}
		var storedSlug, routing, note string
		if err := database.QueryRow(`SELECT slug, routing_mode, COALESCE(msg_acceptance, '') FROM event_types WHERE id = ?`, id).
			Scan(&storedSlug, &routing, &note); err != nil {
			t.Fatal(err)
		}
		if storedSlug != slug || routing != "fixed" || note != "" {
			t.Fatalf("failed host replacement changed the event type: %q %q %q", storedSlug, routing, note)
		}
		items := getHosts(t, h, slug, key).Items
		if len(items) != 1 || items[0].UserID != ownerID || items[0].Role != "required" {
			t.Fatalf("failed patch changed original hosts: %+v", items)
		}
	}

	valid := fmt.Sprintf(`{"slug":"renamed","routing_mode":"round_robin","msg_acceptance":"Remember to RSVP","hosts":[{"user_id":%q,"role":"rotation","priority":2}]}`, ownerID)
	if rec := patch(slug, valid); rec.Code != http.StatusOK {
		t.Fatalf("valid host patch: %d — %s", rec.Code, rec.Body.String())
	}
	items := getHosts(t, h, "renamed", key).Items
	if len(items) != 1 || items[0].UserID != ownerID || items[0].Role != "rotation" || items[0].Priority != 2 {
		t.Fatalf("saved hosts: %+v", items)
	}
	var routing, note string
	if err := database.QueryRow(`SELECT routing_mode, msg_acceptance FROM event_types WHERE id = ? AND slug = 'renamed'`, id).
		Scan(&routing, &note); err != nil {
		t.Fatal(err)
	}
	if routing != "round_robin" || note != "Remember to RSVP" {
		t.Fatalf("saved routing and note = %q, %q", routing, note)
	}

	// A host-only patch must use the current routing mode. Standalone REST PUT
	// keeps its original contract for clients that change the two separately.
	requiredHost := fmt.Sprintf(`{"hosts":[{"user_id":%q,"role":"required"}]}`, ownerID)
	if rec := patch("renamed", requiredHost); rec.Code != http.StatusBadRequest {
		t.Fatalf("incompatible host-only patch: %d — %s", rec.Code, rec.Body.String())
	}
	if rec := putHosts(t, h, "renamed", key, requiredHost); rec.Code != http.StatusOK {
		t.Fatalf("standalone host PUT: %d — %s", rec.Code, rec.Body.String())
	}
	if rec := patch("renamed", `{"msg_acceptance":"Updated RSVP note"}`); rec.Code != http.StatusOK {
		t.Fatalf("unrelated patch to legacy configuration: %d — %s", rec.Code, rec.Body.String())
	}
	items = getHosts(t, h, "renamed", key).Items
	if len(items) != 1 || items[0].Role != "required" {
		t.Fatalf("unrelated patch changed host roles: %+v", items)
	}
}
