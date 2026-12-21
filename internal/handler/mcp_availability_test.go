package handler

import "testing"

func TestMCPAvailabilityRulesOverHTTP(t *testing.T) {
	f := newSkipAvailabilityFixture(t)
	connect := f.mcpOverHTTP(t)
	owner := connect(f.issueAPIKey(t, f.ownerID))
	member := connect(f.issueAPIKey(t, f.memberID))

	filter := map[string]any{"event_type_slug": skipAvailabilitySlug}
	created := callMCPManagementTool[mcpAvailabilityRule](t, owner, "create_availability_rule", map[string]any{
		"event_type_slug": skipAvailabilitySlug,
		"day_of_week":     0,
		"start_time":      "08:00",
		"end_time":        "09:00",
	})
	if created.ID == "" || created.EventTypeID == nil || *created.EventTypeID != f.etID || created.EventTypeSlug != skipAvailabilitySlug || created.DayOfWeek != 0 {
		t.Fatalf("created rule = %+v", created)
	}
	listed := callMCPManagementTool[listMCPAvailabilityRulesOut](t, owner, "list_availability_rules", filter)
	if len(listed.Items) != 1 || listed.Items[0].ID != created.ID || listed.Items[0].EventTypeSlug != skipAvailabilitySlug {
		t.Fatalf("owner's event-specific rules = %+v", listed.Items)
	}
	if got := callMCPManagementTool[listMCPAvailabilityRulesOut](t, member, "list_availability_rules", nil); len(got.Items) != 0 {
		t.Fatalf("member can see other users' rules: %+v", got.Items)
	}
	requireMCPManagementToolError(t, member, "create_availability_rule", map[string]any{
		"event_type_slug": skipAvailabilitySlug, "day_of_week": 1, "start_time": "09:00", "end_time": "10:00",
	}, "event type not found")
	requireMCPManagementToolError(t, member, "update_availability_rule", map[string]any{
		"rule_id": created.ID, "start_time": "08:15",
	}, "rule not found")
	requireMCPManagementToolError(t, member, "delete_availability_rule", map[string]any{
		"rule_id": created.ID,
	}, "rule not found")

	updated := callMCPManagementTool[mcpAvailabilityRule](t, owner, "update_availability_rule", map[string]any{
		"rule_id": created.ID, "event_type_slug": "", "end_time": "09:30",
	})
	if updated.EventTypeID != nil || updated.EventTypeSlug != "" || updated.StartTime != "08:00" || updated.EndTime != "09:30" {
		t.Fatalf("updated rule = %+v", updated)
	}
	if got := callMCPManagementTool[listMCPAvailabilityRulesOut](t, owner, "list_availability_rules", filter); len(got.Items) != 0 {
		t.Fatalf("event-specific list includes global rule: %+v", got.Items)
	}

	requireMCPManagementToolError(t, member, "create_availability_rule", map[string]any{
		"day_of_week": 1, "start_time": "9:00", "end_time": "11:00",
	}, "must be HH:MM")
	requireMCPManagementToolError(t, member, "create_availability_rule", map[string]any{
		"day_of_week": 1, "start_time": "11:00", "end_time": "09:00",
	}, "end_time must be after start_time")
	memberRule := callMCPManagementTool[mcpAvailabilityRule](t, member, "create_availability_rule", map[string]any{
		"day_of_week": 1, "start_time": "09:00", "end_time": "11:00",
	})
	if memberRule.ID == "" || memberRule.DayOfWeek != 1 || memberRule.EventTypeID != nil {
		t.Fatalf("created member rule = %+v", memberRule)
	}
	requireMCPManagementToolError(t, member, "update_availability_rule", map[string]any{
		"rule_id": memberRule.ID, "start_time": "11:00",
	}, "end_time must be after start_time")
	requireMCPManagementToolError(t, member, "update_availability_rule", map[string]any{
		"rule_id": memberRule.ID, "end_time": "9:30",
	}, "must be HH:MM")
	if got := callMCPManagementTool[listMCPAvailabilityRulesOut](t, member, "list_availability_rules", nil); len(got.Items) != 1 ||
		got.Items[0].StartTime != "09:00" || got.Items[0].EndTime != "11:00" {
		t.Fatalf("member's rule list after rejected updates = %+v", got.Items)
	}
	callMCPManagementTool[mcpOK](t, member, "delete_availability_rule", map[string]any{"rule_id": memberRule.ID})
	if got := callMCPManagementTool[listMCPAvailabilityRulesOut](t, member, "list_availability_rules", nil); len(got.Items) != 0 {
		t.Fatalf("member's rule list after delete = %+v", got.Items)
	}
}

func TestMCPAvailabilityGlobalRuleConflictOverHTTP(t *testing.T) {
	f := newSkipAvailabilityFixture(t)
	member := f.mcpOverHTTP(t)(f.issueAPIKey(t, f.memberID))
	args := map[string]any{"day_of_week": 1, "start_time": "08:00", "end_time": "09:00"}
	first := callMCPManagementTool[mcpAvailabilityRule](t, member, "create_availability_rule", args)
	requireMCPManagementToolError(t, member, "create_availability_rule", args, "a rule for this day and time already exists")
	second := callMCPManagementTool[mcpAvailabilityRule](t, member, "create_availability_rule", map[string]any{
		"day_of_week": 1, "start_time": "08:00", "end_time": "10:00",
	})
	requireMCPManagementToolError(t, member, "update_availability_rule", map[string]any{
		"rule_id": second.ID, "end_time": "09:00",
	}, "a rule for this day and time already exists")
	listed := callMCPManagementTool[listMCPAvailabilityRulesOut](t, member, "list_availability_rules", nil)
	want := map[string]string{first.ID: "09:00", second.ID: "10:00"}
	if len(listed.Items) != len(want) {
		t.Fatalf("weekly rules after duplicate writes = %+v", listed.Items)
	}
	for _, rule := range listed.Items {
		if rule.EndTime != want[rule.ID] {
			t.Fatalf("weekly rule after duplicate writes = %+v", rule)
		}
	}
}

func TestMCPAvailabilityOverridesOverHTTP(t *testing.T) {
	f := newSkipAvailabilityFixture(t)
	connect := f.mcpOverHTTP(t)
	owner := connect(f.issueAPIKey(t, f.ownerID))
	member := connect(f.issueAPIKey(t, f.memberID))

	custom := callMCPManagementTool[createMCPAvailabilityOverrideOut](t, member, "create_availability_override", map[string]any{
		"date": "2027-02-01", "reason": "custom_hours", "start_time": "10:00", "end_time": "12:00",
	})
	if custom.ID == "" || custom.IsAvailable == nil || !*custom.IsAvailable || custom.StartTime != "10:00" {
		t.Fatalf("custom hours = %+v", custom)
	}
	updated := callMCPManagementTool[availOverrideJSON](t, member, "update_availability_override", map[string]any{
		"override_id": custom.ID, "end_time": "13:00",
	})
	if !updated.IsAvailable || updated.EndTime == nil || *updated.EndTime != "13:00" {
		t.Fatalf("updated custom hours = %+v", updated)
	}
	span := callMCPManagementTool[createMCPAvailabilityOverrideOut](t, member, "create_availability_override", map[string]any{
		"date": "2027-02-02", "end_date": "2027-02-04", "reason": "out_of_office",
	})
	if span.GroupID == "" || span.Days != 3 || span.Start != "2027-02-02" || span.End != "2027-02-04" {
		t.Fatalf("out-of-office span = %+v", span)
	}
	requireMCPManagementToolError(t, owner, "delete_availability_override_group", map[string]any{
		"group_id": span.GroupID,
	}, "no overrides found")
	listed := callMCPManagementTool[listMCPAvailabilityOverridesOut](t, member, "list_availability_overrides", nil)
	if len(listed.Items) != 4 || listed.Items[3].GroupID == nil || *listed.Items[3].GroupID != span.GroupID {
		t.Fatalf("member's overrides = %+v", listed.Items)
	}
	spanDay := listed.Items[2]
	sameDay := callMCPManagementTool[availOverrideJSON](t, member, "update_availability_override", map[string]any{
		"override_id": spanDay.ID, "reason": spanDay.Reason,
	})
	if sameDay.GroupID == nil || *sameDay.GroupID != span.GroupID {
		t.Fatalf("unchanged day should retain the span ID: %+v", sameDay)
	}
	separateDay := callMCPManagementTool[availOverrideJSON](t, member, "update_availability_override", map[string]any{
		"override_id": spanDay.ID, "reason": "custom_hours", "start_time": "11:00", "end_time": "14:00",
	})
	if separateDay.GroupID != nil || !separateDay.IsAvailable {
		t.Fatalf("day edited independently of the span = %+v", separateDay)
	}
	callMCPManagementTool[mcpOK](t, member, "delete_availability_override_group", map[string]any{"group_id": span.GroupID})
	callMCPManagementTool[mcpOK](t, member, "delete_availability_override", map[string]any{"override_id": custom.ID})
	if got := callMCPManagementTool[listMCPAvailabilityOverridesOut](t, member, "list_availability_overrides", nil); len(got.Items) != 1 || got.Items[0].ID != separateDay.ID {
		t.Fatalf("deleting the span should leave the separately edited day: %+v", got.Items)
	}
	callMCPManagementTool[mcpOK](t, member, "delete_availability_override", map[string]any{"override_id": separateDay.ID})
	if got := callMCPManagementTool[listMCPAvailabilityOverridesOut](t, member, "list_availability_overrides", nil); len(got.Items) != 0 {
		t.Fatalf("member's overrides after delete = %+v", got.Items)
	}
}

func TestMCPAvailabilityOverrideUpdateRollsBackOverHTTP(t *testing.T) {
	f := newSkipAvailabilityFixture(t)
	member := f.mcpOverHTTP(t)(f.issueAPIKey(t, f.memberID))
	first := callMCPManagementTool[createMCPAvailabilityOverrideOut](t, member, "create_availability_override", map[string]any{
		"date": "2027-02-01", "reason": "custom_hours", "start_time": "10:00", "end_time": "12:00",
	})
	second := callMCPManagementTool[createMCPAvailabilityOverrideOut](t, member, "create_availability_override", map[string]any{
		"date": "2027-02-01", "reason": "custom_hours", "start_time": "13:00", "end_time": "15:00",
	})
	if _, err := f.db.Exec(`CREATE TRIGGER fail_override_update BEFORE UPDATE ON availability_overrides
		BEGIN SELECT RAISE(ABORT, 'override update failed'); END`); err != nil {
		t.Fatal(err)
	}
	patch := map[string]any{"override_id": first.ID, "reason": "day_off"}
	requireMCPManagementToolError(t, member, "update_availability_override", patch, "internal error")
	two := callMCPManagementTool[listMCPAvailabilityOverridesOut](t, member, "list_availability_overrides", nil)
	if len(two.Items) != 2 {
		t.Fatalf("custom hours after rollback = %+v", two.Items)
	}
	for _, item := range two.Items {
		if !item.IsAvailable || (item.ID != first.ID && item.ID != second.ID) {
			t.Fatalf("custom hours after rollback = %+v", two.Items)
		}
	}
	if _, err := f.db.Exec(`DROP TRIGGER fail_override_update`); err != nil {
		t.Fatal(err)
	}
	blocked := callMCPManagementTool[availOverrideJSON](t, member, "update_availability_override", patch)
	if blocked.IsAvailable || blocked.ID != first.ID {
		t.Fatalf("blocked override = %+v", blocked)
	}
	one := callMCPManagementTool[listMCPAvailabilityOverridesOut](t, member, "list_availability_overrides", nil)
	if len(one.Items) != 1 || one.Items[0].ID != blocked.ID {
		t.Fatalf("blocking a date should replace its custom hours: %+v", one.Items)
	}
}
