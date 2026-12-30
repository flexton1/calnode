package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const eventTypeCategoriesPath = "/v1/event-type-categories"

type categoryResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func categoryCall(t *testing.T, endpoint http.HandlerFunc, method, id, body, key string, wantStatus int) *httptest.ResponseRecorder {
	t.Helper()
	path := eventTypeCategoriesPath
	if id != "" {
		path += "/" + id
	}
	req := authReq(method, path, body, key)
	req.SetPathValue("id", id)
	rec := httptest.NewRecorder()
	endpoint(rec, req)
	mustStatus(t, rec, wantStatus, method+" "+path)
	return rec
}

func decodeCategoryResponse(t *testing.T, rec *httptest.ResponseRecorder) categoryResponse {
	t.Helper()
	var category categoryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &category); err != nil {
		t.Fatal(err)
	}
	return category
}

func TestEventTypeCategoryPermissionsAndNames(t *testing.T) {
	ws := setupAdminWorkspace(t)
	list := ws.h.RequireAuth(ws.h.ListEventTypeCategories)
	create := ws.h.RequireAuth(ws.h.CreateEventTypeCategory)
	update := ws.h.RequireAuth(ws.h.UpdateEventTypeCategory)
	remove := ws.h.RequireAuth(ws.h.DeleteEventTypeCategory)

	categoryCall(t, list, http.MethodGet, "", "", "", http.StatusUnauthorized)
	categoryCall(t, create, http.MethodPost, "", `{"name":"CSM Bookings"}`, ws.memberKey, http.StatusForbidden)
	categoryCall(t, create, http.MethodPost, "", `{"name":"   "}`, ws.adminKey, http.StatusBadRequest)
	created := decodeCategoryResponse(t, categoryCall(t, create, http.MethodPost, "", `{"name":"  CSM Bookings  "}`, ws.ownerKey, http.StatusCreated))
	if created.ID == "" || created.Name != "CSM Bookings" {
		t.Fatalf("create category = %+v", created)
	}
	categoryCall(t, create, http.MethodPost, "", `{"name":"csm bookings"}`, ws.adminKey, http.StatusConflict)
	categoryCall(t, update, http.MethodPatch, created.ID, `{"name":"Customer Success"}`, ws.memberKey, http.StatusForbidden)
	categoryCall(t, remove, http.MethodDelete, created.ID, "", ws.memberKey, http.StatusForbidden)
	updated := decodeCategoryResponse(t, categoryCall(t, update, http.MethodPatch, created.ID, `{"name":"Customer Success"}`, ws.adminKey, http.StatusOK))
	if updated.ID != created.ID || updated.Name != "Customer Success" {
		t.Fatalf("update category = %+v", updated)
	}

	rec := categoryCall(t, list, http.MethodGet, "", "", ws.memberKey, http.StatusOK)
	var result struct {
		Items []categoryResponse `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 1 || result.Items[0] != updated {
		t.Fatalf("category list = %+v, want [%+v]", result.Items, updated)
	}
	categoryCall(t, remove, http.MethodDelete, created.ID, "", ws.adminKey, http.StatusNoContent)
	categoryCall(t, remove, http.MethodDelete, created.ID, "", ws.adminKey, http.StatusNotFound)
	categoryCall(t, update, http.MethodPatch, created.ID, `{"name":"Renamed"}`, ws.adminKey, http.StatusNotFound)
}

func TestEventTypeCategoryRejectsMalformedNames(t *testing.T) {
	ws := setupAdminWorkspace(t)
	create := ws.h.RequireAuth(ws.h.CreateEventTypeCategory)

	for _, body := range []string{
		`{"name":"Sales"} {"other":true}`,
		`{"name":"Sales"}` + strings.Repeat(" ", 4<<10),
		`{"name":"Sales\u2028calls"}`,
		`{"name":"Sales\u2029calls"}`,
		`{"name":"Sales\ncalls"}`,
		fmt.Sprintf(`{"name":%q}`, strings.Repeat("e", 81)),
	} {
		categoryCall(t, create, http.MethodPost, "", body, ws.adminKey, http.StatusBadRequest)
	}
	categoryCall(t, create, http.MethodPost, "", `{"name":"Sales"} `, ws.adminKey, http.StatusCreated)
}

func TestEventTypeCategoryUnicodeNameConflicts(t *testing.T) {
	ws := setupAdminWorkspace(t)
	create := ws.h.RequireAuth(ws.h.CreateEventTypeCategory)
	update := ws.h.RequireAuth(ws.h.UpdateEventTypeCategory)

	created := decodeCategoryResponse(t, categoryCall(t, create, http.MethodPost, "",
		`{"name":"\u00c9quipe"}`, ws.adminKey, http.StatusCreated))
	categoryCall(t, create, http.MethodPost, "", `{"name":"e\u0301quipe"}`, ws.adminKey, http.StatusConflict)
	updated := decodeCategoryResponse(t, categoryCall(t, update, http.MethodPatch, created.ID,
		`{"name":"\u00e9QUIPE"}`, ws.adminKey, http.StatusOK))
	if updated.ID != created.ID || updated.Name != "\u00e9QUIPE" {
		t.Fatalf("case-only rename = %+v", updated)
	}
	other := decodeCategoryResponse(t, categoryCall(t, create, http.MethodPost, "",
		`{"name":"Sales"}`, ws.adminKey, http.StatusCreated))
	categoryCall(t, update, http.MethodPatch, other.ID, `{"name":"e\u0301quipe"}`, ws.adminKey, http.StatusConflict)
	categoryCall(t, create, http.MethodPost, "", `{"name":"Sales"}`, ws.adminKey, http.StatusConflict)
}

func TestEventTypeCategoryConflictsWhenCreatedConcurrently(t *testing.T) {
	ws := setupAdminWorkspace(t)
	create := ws.h.RequireAuth(ws.h.CreateEventTypeCategory)
	start := make(chan struct{})
	statuses := make(chan int, 2)

	for _, body := range []string{`{"name":"\u00c9quipe"}`, `{"name":"e\u0301quipe"}`} {
		go func() {
			<-start
			req := authReq(http.MethodPost, eventTypeCategoriesPath, body, ws.adminKey)
			rec := httptest.NewRecorder()
			create(rec, req)
			statuses <- rec.Code
		}()
	}
	close(start)
	results := make(map[int]int)
	for range 2 {
		results[<-statuses]++
	}
	if results[http.StatusCreated] != 1 || results[http.StatusConflict] != 1 {
		t.Fatalf("concurrent create statuses = %v, want one created and one conflict", results)
	}
}

func TestEventTypeCategoryAssignmentLifecycle(t *testing.T) {
	ws := setupAdminWorkspace(t)
	h := ws.h
	category := decodeCategoryResponse(t, categoryCall(t, h.RequireAuth(h.CreateEventTypeCategory), http.MethodPost, "", `{"name":"Discovery"}`, ws.adminKey, http.StatusCreated))
	categoryInput := fmt.Sprintf(`{"category_id":%q}`, category.ID)
	type eventTypeResponse struct {
		Slug       string  `json:"slug"`
		CategoryID *string `json:"category_id"`
	}
	checkEventType := func(rec *httptest.ResponseRecorder, status int, wantCategory *string) string {
		t.Helper()
		mustStatus(t, rec, status, "event type")
		var et eventTypeResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &et); err != nil {
			t.Fatal(err)
		}
		if (wantCategory == nil && et.CategoryID != nil) || (wantCategory != nil && (et.CategoryID == nil || *wantCategory != *et.CategoryID)) {
			t.Fatalf("unexpected category_id in %s", rec.Body)
		}
		return et.Slug
	}
	get := func(slug string) *httptest.ResponseRecorder {
		return etCall(t, h.RequireAuth(h.GetEventType), http.MethodGet, "/v1/event-types/"+slug, slug, "", ws.memberKey)
	}
	patch := func(body, key string) *httptest.ResponseRecorder {
		return etCall(t, h.RequireAuth(h.PatchEventType), http.MethodPatch, "/v1/event-types/"+ws.slug, ws.slug, body, key)
	}

	checkEventType(get(ws.slug), http.StatusOK, nil)
	mustStatus(t, patch(categoryInput, ws.otherKey), http.StatusNotFound, "non-owner assignment")
	checkEventType(patch(categoryInput, ws.memberKey), http.StatusOK, &category.ID)
	checkEventType(patch(`{"name":"New title"}`, ws.memberKey), http.StatusOK, &category.ID)
	for _, input := range []string{`{"category_id":"missing"}`, `{"category_id":12}`} {
		mustStatus(t, patch(input, ws.memberKey), http.StatusBadRequest, "assignment with "+input)
	}
	checkEventType(get(ws.slug), http.StatusOK, &category.ID)
	copySlug := checkEventType(etCall(t, h.RequireAuth(h.DuplicateEventType), http.MethodPost, "/v1/event-types/"+ws.slug+"/duplicate", ws.slug, "", ws.memberKey), http.StatusCreated, &category.ID)
	createInput := fmt.Sprintf(`{"slug":"new-categorized-event","name":"New event","duration_minutes":30,"category_id":%q}`, category.ID)
	createdSlug := checkEventType(etCall(t, h.RequireAuth(h.CreateEventType), http.MethodPost, "/v1/event-types", "", createInput, ws.memberKey), http.StatusCreated, &category.ID)
	checkEventType(patch(`{"category_id":null}`, ws.memberKey), http.StatusOK, nil)
	checkEventType(patch(categoryInput, ws.memberKey), http.StatusOK, &category.ID)

	rec := etCall(t, h.RequireAuth(h.ListEventTypes), http.MethodGet, "/v1/event-types", "", "", ws.memberKey)
	mustStatus(t, rec, http.StatusOK, "categorized list")
	var list struct {
		Items []eventTypeResponse `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Items) != 3 {
		t.Fatalf("categorized list: error = %v, body = %s", err, rec.Body)
	}
	for _, item := range list.Items {
		if item.CategoryID == nil || *item.CategoryID != category.ID {
			t.Errorf("category missing for %s", item.Slug)
		}
	}

	categoryCall(t, h.RequireAuth(h.DeleteEventTypeCategory), http.MethodDelete, category.ID, "", ws.adminKey, http.StatusNoContent)
	for _, slug := range []string{ws.slug, copySlug, createdSlug} {
		checkEventType(get(slug), http.StatusOK, nil)
	}
	checkEventType(etCall(t, h.RequireAuth(h.CreateEventType), http.MethodPost, "/v1/event-types", "",
		`{"slug":"no-category","name":"Uncategorized event","duration_minutes":30,"category_id":""}`, ws.memberKey), http.StatusCreated, nil)
}
