package handler

import (
	"context"
	"net/http"
	"net/url"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpAvailabilityRule struct {
	availRuleJSON
	EventTypeSlug string `json:"event_type_slug,omitempty" jsonschema:"slug to use when filtering or changing the rule. Absent for a global rule."`
}

type listMCPAvailabilityRulesIn struct {
	EventTypeSlug string `json:"event_type_slug,omitempty" jsonschema:"filter to rules set specifically for this event type slug. Omit to include global and event-specific rules."`
}

type listMCPAvailabilityRulesOut struct {
	Items []mcpAvailabilityRule `json:"items"`
}

type createMCPAvailabilityRuleIn struct {
	EventTypeSlug string `json:"event_type_slug,omitempty" jsonschema:"event type slug. Omit to make the rule global."`
	DayOfWeek     int    `json:"day_of_week" jsonschema:"day of the week, from 0 (Sunday) to 6 (Saturday)"`
	StartTime     string `json:"start_time" jsonschema:"start in the caller's local timezone (HH:MM)"`
	EndTime       string `json:"end_time" jsonschema:"end in the caller's local timezone (HH:MM)"`
}

type updateMCPAvailabilityRuleIn struct {
	RuleID        string  `json:"rule_id" jsonschema:"rule ID returned by list_availability_rules or create_availability_rule"`
	EventTypeSlug *string `json:"event_type_slug,omitempty" jsonschema:"set a new event type slug. Pass an empty string to make the rule global."`
	DayOfWeek     *int    `json:"day_of_week,omitempty" jsonschema:"new day of the week, from 0 (Sunday) to 6 (Saturday)"`
	StartTime     *string `json:"start_time,omitempty" jsonschema:"new start in the caller's local timezone (HH:MM)"`
	EndTime       *string `json:"end_time,omitempty" jsonschema:"new end in the caller's local timezone (HH:MM)"`
}

type mcpAvailabilityRuleID struct {
	RuleID string `json:"rule_id" jsonschema:"rule ID returned by list_availability_rules or create_availability_rule"`
}

type mcpAvailabilityOverrideID struct {
	OverrideID string `json:"override_id" jsonschema:"override ID returned by list_availability_overrides or create_availability_override"`
}

type mcpAvailabilityOverrideGroupID struct {
	GroupID string `json:"group_id" jsonschema:"group ID returned for a date range by create_availability_override or list_availability_overrides"`
}

type listMCPAvailabilityOverridesOut struct {
	Items []availOverrideJSON `json:"items"`
}

type createMCPAvailabilityOverrideIn struct {
	Date      string `json:"date" jsonschema:"date in the caller's local timezone (YYYY-MM-DD)"`
	EndDate   string `json:"end_date,omitempty" jsonschema:"last date inclusive (YYYY-MM-DD) for a day_off or out_of_office span"`
	Reason    string `json:"reason" jsonschema:"day_off, out_of_office, or custom_hours"`
	StartTime string `json:"start_time,omitempty" jsonschema:"start in the caller's local timezone (HH:MM), required for custom_hours"`
	EndTime   string `json:"end_time,omitempty" jsonschema:"end in the caller's local timezone (HH:MM), required for custom_hours"`
}

// Creating an override returns the day's record or a summary of the date range.
type createMCPAvailabilityOverrideOut struct {
	ID          string `json:"id,omitempty"`
	Date        string `json:"date,omitempty"`
	IsAvailable *bool  `json:"is_available,omitempty"`
	Reason      string `json:"reason"`
	StartTime   string `json:"start_time,omitempty"`
	EndTime     string `json:"end_time,omitempty"`
	GroupID     string `json:"group_id,omitempty"`
	Start       string `json:"start,omitempty"`
	End         string `json:"end,omitempty"`
	Days        int    `json:"days,omitempty"`
}

type updateMCPAvailabilityOverrideIn struct {
	OverrideID string  `json:"override_id" jsonschema:"override ID returned by list_availability_overrides or create_availability_override"`
	Reason     *string `json:"reason,omitempty" jsonschema:"day_off, out_of_office, or custom_hours"`
	StartTime  *string `json:"start_time,omitempty" jsonschema:"new start in the caller's local timezone (HH:MM)"`
	EndTime    *string `json:"end_time,omitempty" jsonschema:"new end in the caller's local timezone (HH:MM)"`
}

func (h *Handler) registerMCPAvailabilityTools(s *mcp.Server) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_availability_rules",
		Description: "List your weekly availability rules, with times in your profile timezone. Optionally filter to rules for one event type.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, h.mcpListAvailabilityRules)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "create_availability_rule",
		Description: "Add weekly availability in your profile timezone. The rule can apply to all event types you host or to one specific event type.",
	}, h.mcpCreateAvailabilityRule)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "update_availability_rule",
		Description: "Change the weekday, hours, or event type of one of your weekly availability rules. Omitted fields retain their values.",
	}, h.mcpUpdateAvailabilityRule)
	addMCPManagementTool[mcpAvailabilityRuleID, mcpOK](h, s, &mcp.Tool{
		Name:        "delete_availability_rule",
		Description: "Remove one of your weekly availability rules by ID.",
	}, http.MethodDelete, h.DeleteAvailabilityRule, func(in mcpAvailabilityRuleID) mcpManagementRequest {
		return mcpManagementRequest{pathValues: map[string]string{"id": in.RuleID}}
	})
	addMCPManagementTool[struct{}, listMCPAvailabilityOverridesOut](h, s, &mcp.Tool{
		Name:        "list_availability_overrides",
		Description: "List your date-specific availability overrides, including days off, out-of-office dates, and custom hours.",
	}, http.MethodGet, h.ListAvailabilityOverrides, func(struct{}) mcpManagementRequest {
		return mcpManagementRequest{}
	})
	addMCPManagementTool[createMCPAvailabilityOverrideIn, createMCPAvailabilityOverrideOut](h, s, &mcp.Tool{
		Name:        "create_availability_override",
		Description: "Set custom hours for a date or block one or more dates on your schedule. Blocking a date replaces its existing overrides. A date range returns a group_id.",
	}, http.MethodPost, h.CreateAvailabilityOverride, func(in createMCPAvailabilityOverrideIn) mcpManagementRequest {
		return mcpManagementRequest{body: in}
	})
	addMCPManagementTool[updateMCPAvailabilityOverrideIn, availOverrideJSON](h, s, &mcp.Tool{
		Name:        "update_availability_override",
		Description: "Change the reason or custom hours for one of your date overrides. Changing custom hours to a blocked date removes the other custom hours on that date. Changing the reason of a day in a date range makes it a separate override.",
	}, http.MethodPatch, h.UpdateAvailabilityOverride, func(in updateMCPAvailabilityOverrideIn) mcpManagementRequest {
		return mcpManagementRequest{
			pathValues: map[string]string{"id": in.OverrideID},
			body:       in,
		}
	})
	addMCPManagementTool[mcpAvailabilityOverrideID, mcpOK](h, s, &mcp.Tool{
		Name:        "delete_availability_override",
		Description: "Remove one of your date-specific availability overrides by ID.",
	}, http.MethodDelete, h.DeleteAvailabilityOverride, func(in mcpAvailabilityOverrideID) mcpManagementRequest {
		return mcpManagementRequest{pathValues: map[string]string{"id": in.OverrideID}}
	})
	addMCPManagementTool[mcpAvailabilityOverrideGroupID, mcpOK](h, s, &mcp.Tool{
		Name:        "delete_availability_override_group",
		Description: "Remove all dates in one of your multi-day availability overrides by group ID.",
	}, http.MethodDelete, h.DeleteAvailabilityOverrideGroup, func(in mcpAvailabilityOverrideGroupID) mcpManagementRequest {
		return mcpManagementRequest{pathValues: map[string]string{"groupId": in.GroupID}}
	})
}

func (h *Handler) mcpListAvailabilityRules(ctx context.Context, _ *mcp.CallToolRequest, in listMCPAvailabilityRulesIn) (*mcp.CallToolResult, listMCPAvailabilityRulesOut, error) {
	id, err := h.mcpAvailabilityEventTypeID(ctx, in.EventTypeSlug)
	if err != nil {
		return nil, listMCPAvailabilityRulesOut{}, err
	}
	var request mcpManagementRequest
	if id != nil {
		request.query = url.Values{"event_type_id": {*id}}
	}
	out, err := callMCPManagement[listMCPAvailabilityRulesOut](ctx, h, http.MethodGet, h.ListAvailabilityRules, request)
	if err != nil {
		return nil, listMCPAvailabilityRulesOut{}, err
	}
	slugByID, _ := h.eventTypeSlugMaps(ctx)
	for i := range out.Items {
		if id := out.Items[i].EventTypeID; id != nil {
			out.Items[i].EventTypeSlug = slugByID[*id]
		}
	}
	return nil, out, nil
}

func (h *Handler) mcpCreateAvailabilityRule(ctx context.Context, _ *mcp.CallToolRequest, in createMCPAvailabilityRuleIn) (*mcp.CallToolResult, mcpAvailabilityRule, error) {
	id, err := h.mcpAvailabilityEventTypeID(ctx, in.EventTypeSlug)
	if err != nil {
		return nil, mcpAvailabilityRule{}, err
	}
	body := availRuleJSON{EventTypeID: id, DayOfWeek: in.DayOfWeek, StartTime: in.StartTime, EndTime: in.EndTime}
	out, err := callMCPManagement[mcpAvailabilityRule](ctx, h, http.MethodPost, h.CreateAvailabilityRule, mcpManagementRequest{body: body})
	if err != nil {
		return nil, mcpAvailabilityRule{}, err
	}
	out.EventTypeSlug = in.EventTypeSlug
	return nil, out, nil
}

func (h *Handler) mcpUpdateAvailabilityRule(ctx context.Context, _ *mcp.CallToolRequest, in updateMCPAvailabilityRuleIn) (*mcp.CallToolResult, mcpAvailabilityRule, error) {
	body := struct {
		EventTypeID **string `json:"event_type_id,omitempty"` // outer nil omits the field, inner nil clears it
		DayOfWeek   *int     `json:"day_of_week,omitempty"`
		StartTime   *string  `json:"start_time,omitempty"`
		EndTime     *string  `json:"end_time,omitempty"`
	}{DayOfWeek: in.DayOfWeek, StartTime: in.StartTime, EndTime: in.EndTime}
	if in.EventTypeSlug != nil {
		id, err := h.mcpAvailabilityEventTypeID(ctx, *in.EventTypeSlug)
		if err != nil {
			return nil, mcpAvailabilityRule{}, err
		}
		body.EventTypeID = &id
	}
	out, err := callMCPManagement[mcpAvailabilityRule](ctx, h, http.MethodPatch, h.UpdateAvailabilityRule, mcpManagementRequest{
		pathValues: map[string]string{"id": in.RuleID},
		body:       body,
	})
	if err != nil {
		return nil, mcpAvailabilityRule{}, err
	}
	if out.EventTypeID != nil {
		out.EventTypeSlug = h.slugForEventTypeID(ctx, *out.EventTypeID)
	}
	return nil, out, nil
}

func (h *Handler) mcpAvailabilityEventTypeID(ctx context.Context, slug string) (*string, error) {
	if slug == "" {
		return nil, nil
	}
	event, err := callMCPManagement[eventTypeJSON](ctx, h, http.MethodGet, h.GetEventType, mcpManagementRequest{
		pathValues: map[string]string{"slug": slug},
	})
	if err != nil {
		return nil, err
	}
	return &event.ID, nil
}
