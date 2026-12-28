package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPBookingManagementOverHTTP(t *testing.T) {
	f := newSkipAvailabilityFixture(t)
	bookingID := f.mustCreate(t, f.ownerCtx, f.at(10, 0), "attendee@example.com", false)
	if _, err := f.db.Exec(`INSERT INTO event_type_questions (id, event_type_id, label, type)
		VALUES ('agenda', ?, 'Agenda', 'text')`, f.etID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO booking_answers (id, booking_id, question_id, value)
		VALUES ('answer', ?, 'agenda', 'Project kickoff')`, bookingID); err != nil {
		t.Fatal(err)
	}

	connect := f.mcpOverHTTP(t)
	owner := connect(f.issueAPIKey(t, f.ownerID))
	member := connect(f.issueAPIKey(t, f.memberID))
	profile := callMCPManagementTool[mcpProfile](t, member, "get_my_profile", nil)
	if profile.ID != f.memberID || profile.Role != "member" || profile.Timezone != "UTC" {
		t.Fatalf("get_my_profile = %+v", profile)
	}
	bookingArgs := map[string]any{"booking_id": bookingID}
	reassignArgs := map[string]any{"booking_id": bookingID, "host_id": f.memberID}

	requireMCPManagementToolError(t, member, "get_booking_answers", bookingArgs, "booking not found")
	requireMCPManagementToolError(t, member, "reassign_booking", reassignArgs, "admin access required")
	answers := callMCPManagementTool[mcpBookingAnswersOut](t, owner, "get_booking_answers", bookingArgs)
	if len(answers.Items) != 1 || answers.Items[0].QuestionID != "agenda" || answers.Items[0].Value != "Project kickoff" {
		t.Fatalf("get_booking_answers = %+v", answers)
	}
	updated := callMCPManagementTool[bookingJSON](t, owner, "reassign_booking", reassignArgs)
	if updated.ID != bookingID || updated.EventTypeSlug != skipAvailabilitySlug || updated.HostID != f.memberID || f.hostOf(t, bookingID) != f.memberID {
		t.Fatalf("reassign_booking = %+v; want booking %q moved to %q", updated, bookingID, f.memberID)
	}
	if repeated := callMCPManagementTool[bookingJSON](t, owner, "reassign_booking", reassignArgs); repeated.UpdatedAt != updated.UpdatedAt || repeated.HostID != updated.HostID {
		t.Fatalf("repeating a host assignment changed the booking: before %+v, after %+v", updated, repeated)
	}
	// The new host can read the answers, and the owner still can as an admin.
	for name, session := range map[string]*mcp.ClientSession{"owner": owner, "member": member} {
		if got := callMCPManagementTool[mcpBookingAnswersOut](t, session, "get_booking_answers", bookingArgs); len(got.Items) != 1 {
			t.Fatalf("%s: get_booking_answers after reassignment = %+v", name, got)
		}
	}
}

func TestMCPReschedulePreservesBookedDuration(t *testing.T) {
	f := newSkipAvailabilityFixture(t)
	bookingID := f.mustCreate(t, f.ownerCtx, f.at(10, 0), "attendee@example.com", false)
	owner := f.mcpOverHTTP(t)(f.issueAPIKey(t, f.ownerID))
	callMCPManagementTool[mcpManagedEventType](t, owner, "update_event_type", map[string]any{
		"event_type_id":    skipAvailabilitySlug,
		"duration_minutes": 60,
	})
	newStart := f.at(11, 0)
	updated := callMCPManagementTool[bookingJSON](t, owner, "reschedule_booking", map[string]any{
		"booking_id": bookingID, "new_slot_start": newStart.Format(time.RFC3339),
	})
	if want := newStart.Add(30 * time.Minute).Format(time.RFC3339); updated.EndAt != want {
		t.Fatalf("rescheduled booking ends at %s, want %s based on the original 30-minute appointment", updated.EndAt, want)
	}
}

func TestMCPManagementUsesWorkspaceOwnerOverStdio(t *testing.T) {
	f := newSkipAvailabilityFixture(t)
	srv, transport := mcp.NewInMemoryTransports()
	go func() { _ = f.h.MCPServer().Run(t.Context(), srv) }()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0"}, nil)
	session, err := client.Connect(t.Context(), transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })

	profile := callMCPManagementTool[mcpProfile](t, session, "get_my_profile", nil)
	if profile.ID != f.ownerID || profile.Role != "owner" {
		t.Fatalf("get_my_profile over stdio = %+v", profile)
	}
	created := callMCPManagementTool[mcpManagedEventType](t, session, "create_event_type", map[string]any{
		"slug": "local-call", "name": "Local Call", "duration_minutes": 20,
	})
	if created.OwnerID != f.ownerID {
		t.Fatalf("create_event_type over stdio = %+v", created)
	}
}

func TestMCPManagementOAuthGrantOverHTTP(t *testing.T) {
	f := newSkipAvailabilityFixture(t)
	const legacyToken, managementToken = "legacy-oauth-access", "management-oauth-access"
	expires := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	for _, token := range []string{legacyToken, managementToken} {
		if _, err := f.db.Exec(`INSERT INTO oauth_access_tokens (id, token_hash, client_id, user_id, expires_at, created_at)
			VALUES (?, ?, 'test-client', ?, ?, ?)`, token, hashAPIKey(token), f.ownerID, expires, expires); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.db.Exec(`UPDATE oauth_access_tokens SET management_granted = 1 WHERE id = ?`, managementToken); err != nil {
		t.Fatal(err)
	}

	connect := f.mcpOverHTTP(t)
	legacy := connect(legacyToken)
	if got := callMCPManagementTool[listEventTypesOut](t, legacy, "list_event_types", nil); len(got.EventTypes) != 1 {
		t.Fatalf("legacy list_event_types = %+v", got)
	}
	requireMCPManagementToolError(t, legacy, "list_managed_event_types", nil, "approve the updated permissions")
	requireMCPManagementToolError(t, legacy, "create_availability_rule", map[string]any{
		"day_of_week": 1, "start_time": "07:00", "end_time": "08:00",
	}, "approve the updated permissions")

	owner := connect(managementToken)
	if got := callMCPManagementTool[listManagedEventTypesOut](t, owner, "list_managed_event_types", nil); len(got.EventTypes) != 1 {
		t.Fatalf("management list_managed_event_types = %+v", got)
	}
}

func TestMCPCallerMiddlewareRejectsMissingIdentity(t *testing.T) {
	f := newSkipAvailabilityFixture(t)
	middleware := f.h.MCPCallerMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("request reached the MCP transport without a bearer identity")
	}))
	rec := httptest.NewRecorder()
	middleware.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/mcp", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("MCP middleware status = %d; want 401", rec.Code)
	}
}
