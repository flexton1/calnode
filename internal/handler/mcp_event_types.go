package handler

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (h *Handler) registerMCPEventTypeTools(s *mcp.Server) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_managed_event_types",
		Description: "List event types the caller owns or hosts, including private, inactive, and archived types. Admins see the whole workspace by default. Returns edit access, settings, and shareable booking URLs for active public and unlisted types. Use slug as event_type_id in event type tools.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, h.mcpListManagedEventTypes)

	addMCPManagedEventTypeTool(h, s, &mcp.Tool{
		Name:        "get_managed_event_type",
		Description: "Read one event type's configuration and shareable booking URL by slug. Includes private, inactive, and archived types the caller owns, hosts, or can administer.",
	}, http.MethodGet, h.GetEventType, mcpEventTypeRequest)

	addMCPManagedEventTypeTool(h, s, &mcp.Tool{
		Name:        "create_event_type",
		Description: "Create an event type owned by the caller, with the caller as its initial host. New types are active; choose private visibility to configure a type before sharing it.",
	}, http.MethodPost, h.CreateEventType, func(in createEventTypeRequest) mcpManagementRequest {
		in.Slug = slugify(in.Slug)
		return mcpManagementRequest{body: in}
	})

	addMCPManagedEventTypeTool(h, s, &mcp.Tool{
		Name:        "update_event_type",
		Description: "Update settings for an event type you own or administer. Send only the fields to change. Set slug to change its booking URL before it has booking history, visibility to change link access, is_active to pause or resume bookings, or archived to archive or restore the type. Set archived to false to restore an archived type before or while activating it.",
	}, http.MethodPatch, h.PatchEventType, func(in mcpUpdateEventTypeIn) mcpManagementRequest {
		req := mcpEventTypeRequest(in.getEventTypeIn)
		req.body = in.patchEventTypeRequest
		return req
	})

	addMCPManagementTool[getEventTypeIn, mcpOK](h, s, &mcp.Tool{
		Name:        "delete_event_type",
		Description: "Permanently delete an event type you own or administer. Event types with booking history can be archived through update_event_type.",
	}, http.MethodDelete, h.DeleteEventType, mcpEventTypeRequest)

	addMCPManagedEventTypeTool(h, s, &mcp.Tool{
		Name:        "duplicate_event_type",
		Description: "Copy an event type you own or administer, including its hosts, intake questions, availability rules, and reminders. The copy starts inactive with a new slug.",
	}, http.MethodPost, h.DuplicateEventType, mcpEventTypeRequest)

	addMCPManagementTool[mcpTransferEventTypeIn, mcpTransferEventTypeOut](h, s, &mcp.Tool{
		Name:        "transfer_event_type",
		Description: "Transfer an event type you own to one of its active required hosts. Requires workspace admin access, the current owner ID, and no upcoming bookings.",
	}, http.MethodPost, h.TransferEventType, func(in mcpTransferEventTypeIn) mcpManagementRequest {
		req := mcpEventTypeRequest(in.getEventTypeIn)
		req.body = in
		return req
	})

	addMCPManagementTool[getEventTypeIn, mcpEventTypeHostsOut](h, s, &mcp.Tool{
		Name:        "list_event_type_hosts",
		Description: "List configured hosts, their user IDs, roles, and rotation priority for an event type you own or administer.",
	}, http.MethodGet, h.ListEventTypeHosts, mcpEventTypeRequest)

	addMCPManagementTool[mcpSetEventTypeHostsIn, mcpEventTypeHostsOut](h, s, &mcp.Tool{
		Name:        "set_event_type_hosts",
		Description: "Replace the entire host list for an event type you own or administer. Supply active workspace members. Round-robin routing needs at least one rotation host. Fixed and collective routing need at least one required host.",
	}, http.MethodPut, h.setMCPEventTypeHosts, func(in mcpSetEventTypeHostsIn) mcpManagementRequest {
		req := mcpEventTypeRequest(in.getEventTypeIn)
		req.body = in
		return req
	})

	h.registerMCPEventTypeQuestionTools(s)
}

func (h *Handler) setMCPEventTypeHosts(w http.ResponseWriter, r *http.Request) {
	h.setEventTypeHosts(w, r, true)
}

type listManagedEventTypesIn struct {
	Scope string `json:"scope,omitempty" jsonschema:"all (default) or mine; mine lists event types you own or host"`
}

type listManagedEventTypesOut struct {
	EventTypes []mcpManagedEventType `json:"event_types"`
}

type mcpManagedEventType struct {
	eventTypeJSON
	BookingURL string `json:"booking_url,omitempty" jsonschema:"shareable link for an active public or unlisted event type"`
}

func (h *Handler) mcpBookingURL(slug string) string {
	if slug == "." || slug == ".." || slug == "" {
		return ""
	}
	return strings.TrimRight(h.publicURL(), "/") + "/book/" + url.PathEscape(slug)
}

func (h *Handler) toMCPManagedEventType(et eventTypeJSON) mcpManagedEventType {
	out := mcpManagedEventType{eventTypeJSON: et}
	if et.IsActive && !et.Archived && et.Visibility.PublicBookable() {
		out.BookingURL = h.mcpBookingURL(et.Slug)
	}
	return out
}

func (h *Handler) mcpListManagedEventTypes(ctx context.Context, _ *mcp.CallToolRequest, in listManagedEventTypesIn) (*mcp.CallToolResult, listManagedEventTypesOut, error) {
	scope := in.Scope
	if scope == "" {
		scope = "all"
	}
	data, err := callMCPManagement[struct {
		Items []eventTypeJSON `json:"items"`
	}](ctx, h, http.MethodGet, h.ListEventTypes, mcpManagementRequest{query: url.Values{"scope": {scope}}})
	if err != nil {
		return nil, listManagedEventTypesOut{}, err
	}
	out := listManagedEventTypesOut{EventTypes: make([]mcpManagedEventType, 0, len(data.Items))}
	for _, et := range data.Items {
		out.EventTypes = append(out.EventTypes, h.toMCPManagedEventType(et))
	}
	return nil, out, nil
}

func addMCPManagedEventTypeTool[In any](h *Handler, s *mcp.Server, tool *mcp.Tool, method string, endpoint http.HandlerFunc, request func(In) mcpManagementRequest) {
	if method == http.MethodGet {
		tool.Annotations = &mcp.ToolAnnotations{ReadOnlyHint: true}
	}
	mcp.AddTool(s, tool, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, mcpManagedEventType, error) {
		et, err := callMCPManagement[eventTypeJSON](ctx, h, method, endpoint, request(in))
		if err != nil {
			return nil, mcpManagedEventType{}, err
		}
		return nil, h.toMCPManagedEventType(et), nil
	})
}

func mcpEventTypeRequest(in getEventTypeIn) mcpManagementRequest {
	return mcpManagementRequest{pathValues: map[string]string{"slug": in.EventTypeID}}
}

type mcpUpdateEventTypeIn struct {
	getEventTypeIn
	patchEventTypeRequest
}

type mcpTransferEventTypeIn struct {
	getEventTypeIn
	ExpectedOwnerID string `json:"expected_owner_id" jsonschema:"current owner ID from get_managed_event_type"`
	NewOwnerID      string `json:"new_owner_id" jsonschema:"user ID of the active required host who will take ownership"`
}

type mcpTransferEventTypeOut struct {
	ID      string `json:"id"`
	Slug    string `json:"slug"`
	OwnerID string `json:"owner_id"`
}

type mcpEventTypeHostAssignment struct {
	UserID   string `json:"user_id"`
	Role     string `json:"role" jsonschema:"required, rotation, or optional"`
	Priority int    `json:"priority,omitempty" jsonschema:"lower values get higher rotation priority; defaults to 0"`
}

type mcpSetEventTypeHostsIn struct {
	getEventTypeIn
	Hosts []mcpEventTypeHostAssignment `json:"hosts"`
}

type mcpEventTypeHost struct {
	UserID    string `json:"user_id"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	AvatarURL string `json:"avatar_url,omitempty"`
	Role      string `json:"role"`
	Priority  int    `json:"priority"`
	Archived  bool   `json:"archived"`
}

type mcpEventTypeHostsOut struct {
	Items []mcpEventTypeHost `json:"items"`
}

func (h *Handler) registerMCPEventTypeQuestionTools(s *mcp.Server) {
	addMCPManagementTool[getEventTypeIn, mcpEventTypeQuestionsOut](h, s, &mcp.Tool{
		Name:        "list_event_type_questions",
		Description: "List intake questions in form order for an event type you own or administer, including inactive or private types.",
	}, http.MethodGet, h.ListQuestionsAdmin, mcpEventTypeRequest)

	addMCPManagementTool[mcpCreateEventTypeQuestionIn, questionJSON](h, s, &mcp.Tool{
		Name:        "create_event_type_question",
		Description: "Add a question to the intake form for an event type you own or administer.",
	}, http.MethodPost, h.CreateQuestion, func(in mcpCreateEventTypeQuestionIn) mcpManagementRequest {
		req := mcpEventTypeRequest(in.getEventTypeIn)
		req.body = in.createEventTypeQuestionRequest
		return req
	})

	addMCPManagementTool[mcpUpdateEventTypeQuestionIn, questionJSON](h, s, &mcp.Tool{
		Name:        "update_event_type_question",
		Description: "Edit a question on an event type you own or administer. Send only the fields to change.",
	}, http.MethodPatch, h.UpdateQuestion, func(in mcpUpdateEventTypeQuestionIn) mcpManagementRequest {
		req := mcpEventTypeQuestionRequest(in.mcpEventTypeQuestionIn)
		req.body = in.patchEventTypeQuestionRequest
		return req
	})

	addMCPManagementTool[mcpEventTypeQuestionIn, mcpOK](h, s, &mcp.Tool{
		Name:        "delete_event_type_question",
		Description: "Remove a question from the intake form for an event type you own or administer.",
	}, http.MethodDelete, h.DeleteQuestion, mcpEventTypeQuestionRequest)
}

type mcpEventTypeQuestionsOut struct {
	Items []questionJSON `json:"items"`
}

type mcpCreateEventTypeQuestionIn struct {
	getEventTypeIn
	createEventTypeQuestionRequest
}

type mcpEventTypeQuestionIn struct {
	getEventTypeIn
	QuestionID string `json:"question_id" jsonschema:"question ID from list_event_type_questions"`
}

type mcpUpdateEventTypeQuestionIn struct {
	mcpEventTypeQuestionIn
	patchEventTypeQuestionRequest
}

func mcpEventTypeQuestionRequest(in mcpEventTypeQuestionIn) mcpManagementRequest {
	req := mcpEventTypeRequest(in.getEventTypeIn)
	req.pathValues["id"] = in.QuestionID
	return req
}
