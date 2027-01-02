package handler

import (
	"slices"
	"testing"
)

func TestMCPManagedEventTypeAndBookingURL(t *testing.T) {
	f := newSkipAvailabilityFixture(t)
	f.h.SetBaseURL("https://admin.example")
	f.h.SetPublicBaseURL("https://booking.example/")
	connect := f.mcpOverHTTP(t)
	owner := connect(f.issueAPIKey(t, f.ownerID))
	member := connect(f.issueAPIKey(t, f.memberID))

	public := callMCPManagementTool[listEventTypesOut](t, member, "list_event_types", nil)
	if len(public.EventTypes) != 1 || public.EventTypes[0].BookingURL != "https://booking.example/book/after-hours" {
		t.Fatalf("public event types = %+v", public.EventTypes)
	}
	created := callMCPManagementTool[mcpManagedEventType](t, member, "create_event_type", map[string]any{
		"slug": "Planning Call", "name": "Planning Call", "duration_minutes": 30,
		"visibility": "private", "location_type": "phone_outbound",
	})
	if created.ID == "" || created.Slug != "planning-call" || created.OwnerID != f.memberID || !created.CanEdit || created.BookingURL != "" {
		t.Fatalf("created event type = %+v", created)
	}
	args := map[string]any{"event_type_id": created.Slug}
	private := callMCPManagementTool[mcpManagedEventType](t, member, "get_managed_event_type", args)
	if private.Visibility != VisibilityPrivate || private.BookingURL != "" {
		t.Fatalf("private event type = %+v", private)
	}
	requireMCPManagementToolError(t, owner, "get_event_type", args, "event type not found")
	managed := callMCPManagementTool[listManagedEventTypesOut](t, member, "list_managed_event_types", nil)
	if len(managed.EventTypes) != 1 || managed.EventTypes[0].ID != created.ID {
		t.Fatalf("member's managed event types = %+v", managed.EventTypes)
	}
	managed = callMCPManagementTool[listManagedEventTypesOut](t, owner, "list_managed_event_types", nil)
	if len(managed.EventTypes) != 2 {
		t.Fatalf("owner's managed event types = %+v", managed.EventTypes)
	}

	updated := callMCPManagementTool[mcpManagedEventType](t, member, "update_event_type", map[string]any{
		"event_type_id": created.Slug, "slug": "Project Planning", "visibility": "unlisted", "reminders": []int{24},
	})
	const bookingURL = "https://booking.example/book/project-planning"
	if updated.Slug != "project-planning" || updated.BookingURL != bookingURL || !slices.Equal(updated.Reminders, []int{24}) {
		t.Fatalf("updated event type = %+v", updated)
	}
	public = callMCPManagementTool[listEventTypesOut](t, member, "list_event_types", nil)
	if len(public.EventTypes) != 1 || public.EventTypes[0].ID != skipAvailabilitySlug {
		t.Fatalf("discovery includes unlisted event type: %+v", public.EventTypes)
	}
	direct := callMCPManagementTool[getEventTypeOut](t, owner, "get_event_type", map[string]any{"event_type_id": updated.Slug})
	if direct.BookingURL != bookingURL {
		t.Fatalf("unlisted booking URL = %q, want %q", direct.BookingURL, bookingURL)
	}
	duplicated := callMCPManagementTool[mcpManagedEventType](t, member, "duplicate_event_type", map[string]any{"event_type_id": updated.Slug})
	if duplicated.ID == updated.ID || duplicated.Slug != "project-planning-copy" || duplicated.IsActive || duplicated.BookingURL != "" {
		t.Fatalf("duplicated event type = %+v", duplicated)
	}
	archived := callMCPManagementTool[mcpManagedEventType](t, member, "update_event_type", map[string]any{
		"event_type_id": updated.Slug, "archived": true, "is_active": true, "reminders": []int{},
	})
	if !archived.Archived || archived.IsActive || archived.BookingURL != "" || len(archived.Reminders) != 0 {
		t.Fatalf("archived event type = %+v", archived)
	}
	requireMCPManagementToolError(t, member, "update_event_type", map[string]any{
		"event_type_id": updated.Slug, "is_active": true,
	}, "restore the archived event type before activating it")
	requireMCPManagementToolError(t, owner, "get_event_type", map[string]any{"event_type_id": updated.Slug}, "event type not found")
	restored := callMCPManagementTool[mcpManagedEventType](t, member, "update_event_type", map[string]any{
		"event_type_id": updated.Slug, "archived": false, "is_active": true,
	})
	if restored.Archived || !restored.IsActive || restored.BookingURL != bookingURL {
		t.Fatalf("restored event type = %+v", restored)
	}
	deleted := callMCPManagementTool[mcpOK](t, member, "delete_event_type", map[string]any{"event_type_id": updated.Slug})
	if !deleted.OK {
		t.Fatal("delete_event_type did not confirm deletion")
	}
	requireMCPManagementToolError(t, member, "get_managed_event_type", map[string]any{"event_type_id": updated.Slug}, "event type not found")
}

func TestMCPEventTypeHostAndIntakePermissions(t *testing.T) {
	f := newSkipAvailabilityFixture(t)
	connect := f.mcpOverHTTP(t)
	owner := connect(f.issueAPIKey(t, f.ownerID))
	member := connect(f.issueAPIKey(t, f.memberID))
	args := map[string]any{"event_type_id": skipAvailabilitySlug}
	requireMCPManagementToolError(t, member, "get_managed_event_type", args, "event type not found")

	hosts := callMCPManagementTool[mcpEventTypeHostsOut](t, owner, "set_event_type_hosts", map[string]any{
		"event_type_id": skipAvailabilitySlug,
		"hosts": []map[string]any{
			{"user_id": f.ownerID, "role": "required", "priority": 1},
			{"user_id": f.memberID, "role": "required"},
		},
	})
	if len(hosts.Items) != 2 || hosts.Items[0].UserID != f.memberID {
		t.Fatalf("configured hosts = %+v", hosts.Items)
	}
	hosted := callMCPManagementTool[mcpManagedEventType](t, member, "get_managed_event_type", args)
	if hosted.Owned || hosted.CanEdit || hosted.OwnerID != f.ownerID {
		t.Fatalf("assigned host permissions = %+v", hosted)
	}
	requireMCPManagementToolError(t, member, "update_event_type", map[string]any{"event_type_id": skipAvailabilitySlug, "name": "Unexpected"}, "event type not found")
	requireMCPManagementToolError(t, member, "list_event_type_hosts", args, "event type not found")
	requireMCPManagementToolError(t, member, "list_event_type_questions", args, "event type not found")

	question := callMCPManagementTool[questionJSON](t, owner, "create_event_type_question", map[string]any{
		"event_type_id": skipAvailabilitySlug, "label": "Priorities?", "type": "select", "required": true, "options": []string{"Roadmap", "Budget"},
	})
	if question.ID == "" || !question.Required || !slices.Equal(question.Options, []string{"Roadmap", "Budget"}) {
		t.Fatalf("created question = %+v", question)
	}
	question = callMCPManagementTool[questionJSON](t, owner, "update_event_type_question", map[string]any{
		"event_type_id": skipAvailabilitySlug, "question_id": question.ID, "required": false,
	})
	list := callMCPManagementTool[mcpEventTypeQuestionsOut](t, owner, "list_event_type_questions", args)
	if len(list.Items) != 1 || list.Items[0].ID != question.ID || list.Items[0].Required {
		t.Fatalf("updated questions = %+v", list.Items)
	}
	callMCPManagementTool[mcpOK](t, owner, "delete_event_type_question", map[string]any{"event_type_id": skipAvailabilitySlug, "question_id": question.ID})
	if list := callMCPManagementTool[mcpEventTypeQuestionsOut](t, owner, "list_event_type_questions", args); len(list.Items) != 0 {
		t.Fatalf("questions after deletion = %+v", list.Items)
	}
	transferred := callMCPManagementTool[mcpTransferEventTypeOut](t, owner, "transfer_event_type", map[string]any{
		"event_type_id": skipAvailabilitySlug, "expected_owner_id": f.ownerID, "new_owner_id": f.memberID,
	})
	if transferred.OwnerID != f.memberID {
		t.Fatalf("transferred event type = %+v", transferred)
	}
	updated := callMCPManagementTool[mcpManagedEventType](t, member, "update_event_type", map[string]any{"event_type_id": skipAvailabilitySlug, "name": "New owner"})
	if !updated.Owned || !updated.CanEdit || updated.Name != "New owner" {
		t.Fatalf("new owner's permissions = %+v", updated)
	}
}

func TestMCPEventTypeHostAssignmentsMatchRoutingMode(t *testing.T) {
	f := newSkipAvailabilityFixture(t)
	owner := f.mcpOverHTTP(t)(f.issueAPIKey(t, f.ownerID))
	event := map[string]any{"event_type_id": skipAvailabilitySlug}
	hosts := func(role string) map[string]any {
		return map[string]any{
			"event_type_id": skipAvailabilitySlug,
			"hosts":         []map[string]any{{"user_id": f.memberID, "role": role}},
		}
	}
	requireMCPManagementToolError(t, owner, "set_event_type_hosts", hosts("rotation"), "at least one required host")
	unchanged := callMCPManagementTool[mcpEventTypeHostsOut](t, owner, "list_event_type_hosts", event)
	if len(unchanged.Items) != 1 || unchanged.Items[0].UserID != f.ownerID || unchanged.Items[0].Role != "required" {
		t.Fatalf("rejected assignment changed hosts: %+v", unchanged.Items)
	}
	callMCPManagementTool[mcpManagedEventType](t, owner, "update_event_type", map[string]any{
		"event_type_id": skipAvailabilitySlug, "routing_mode": "round_robin",
	})
	requireMCPManagementToolError(t, owner, "set_event_type_hosts", hosts("required"), "at least one rotation host")
	assigned := callMCPManagementTool[mcpEventTypeHostsOut](t, owner, "set_event_type_hosts", hosts("rotation"))
	if len(assigned.Items) != 1 || assigned.Items[0].UserID != f.memberID || assigned.Items[0].Role != "rotation" {
		t.Fatalf("round-robin hosts = %+v", assigned.Items)
	}
}

func TestMCPEventTypeUpdateRollsBackIfRemindersFail(t *testing.T) {
	f := newSkipAvailabilityFixture(t)
	owner := f.mcpOverHTTP(t)(f.issueAPIKey(t, f.ownerID))
	callMCPManagementTool[mcpManagedEventType](t, owner, "update_event_type", map[string]any{
		"event_type_id": skipAvailabilitySlug, "reminders": []int{24},
	})
	if _, err := f.db.Exec(`
		CREATE TRIGGER fail_reminder_write BEFORE INSERT ON event_type_reminders
		WHEN NEW.minutes_before = 720 BEGIN SELECT RAISE(ABORT, 'test reminder write failure'); END`); err != nil {
		t.Fatalf("create failing trigger: %v", err)
	}
	requireMCPManagementToolError(t, owner, "update_event_type", map[string]any{
		"event_type_id": skipAvailabilitySlug, "slug": "should-roll-back", "reminders": []int{12},
	}, "internal error")
	stored := callMCPManagementTool[mcpManagedEventType](t, owner, "get_managed_event_type", map[string]any{
		"event_type_id": skipAvailabilitySlug,
	})
	if stored.Slug != skipAvailabilitySlug || !slices.Equal(stored.Reminders, []int{24}) {
		t.Fatalf("failed update changed event type: %+v", stored)
	}
}
