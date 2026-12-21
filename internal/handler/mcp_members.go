package handler

import (
	"context"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpListMembersIn struct {
	IncludeArchived bool `json:"include_archived,omitempty" jsonschema:"Include archived workspace members. Defaults to false."`
}

type mcpMemberTeam struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type mcpMember struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Email    string          `json:"email"`
	Handle   string          `json:"handle,omitempty"`
	Timezone string          `json:"timezone"`
	Role     string          `json:"role"`
	Archived bool            `json:"archived"`
	Teams    []mcpMemberTeam `json:"teams"`
}

type mcpListMembersOut struct {
	Members []mcpMember `json:"members"`
}

type mcpInviteMemberIn struct {
	Email string `json:"email" jsonschema:"email address of the person to invite as a workspace member"`
}

type mcpInviteIDIn struct {
	InviteID string `json:"invite_id" jsonschema:"pending invitation ID returned by invite_member, resend_invite, or list_invites"`
}

func (in mcpInviteIDIn) request() mcpManagementRequest {
	return mcpManagementRequest{pathValues: map[string]string{"id": in.InviteID}}
}

type mcpPendingInvite struct {
	ID        string `json:"id"`
	Email     string `json:"email"`
	ExpiresAt string `json:"expires_at"`
	CreatedBy string `json:"created_by"`
}

type mcpListInvitesOut struct {
	Invites []mcpPendingInvite `json:"invites"`
}

type mcpTeamIDIn struct {
	TeamID string `json:"team_id" jsonschema:"team ID returned by list_teams or create_team"`
}

func (in mcpTeamIDIn) request() mcpManagementRequest {
	return mcpManagementRequest{pathValues: map[string]string{"id": in.TeamID}}
}

type mcpTeamListOut struct {
	Items []teamJSON `json:"items"`
}

type mcpCreateTeamIn struct {
	Name string `json:"name" jsonschema:"team name"`
	Slug string `json:"slug,omitempty" jsonschema:"Team URL slug. Defaults to the team name normalized for URLs."`
}

type mcpTeamPatch struct {
	Name *string `json:"name,omitempty" jsonschema:"new team name"`
	Slug *string `json:"slug,omitempty" jsonschema:"new team URL slug"`
}

type mcpUpdateTeamIn struct {
	mcpTeamIDIn
	mcpTeamPatch
}

type mcpTeamMemberIDIn struct {
	mcpTeamIDIn
	UserID string `json:"user_id" jsonschema:"workspace member ID returned by list_members or get_team"`
}

func (in mcpTeamMemberIDIn) request() mcpManagementRequest {
	return mcpManagementRequest{pathValues: map[string]string{"id": in.TeamID, "userId": in.UserID}}
}

type mcpAddTeamMemberIn struct {
	mcpTeamMemberIDIn
	RoutingPriority int `json:"routing_priority,omitempty" jsonschema:"Team routing priority. Lower values sort first. Defaults to zero."`
}

type mcpUpdateTeamMemberIn struct {
	mcpTeamMemberIDIn
	RoutingPriority int `json:"routing_priority" jsonschema:"New team routing priority. Lower values sort first."`
}

func (h *Handler) registerMCPMemberTools(s *mcp.Server) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_members",
		Description: "List workspace members, including their IDs, email addresses, timezones, roles, and teams. Requires owner or admin access.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, h.mcpListMembers)

	var inviteLimit mcpInviteRateLimit
	addMCPManagementTool[mcpInviteMemberIn, issuedInviteJSON](h, s, &mcp.Tool{
		Name:        "invite_member",
		Description: "Invite someone by email to join the workspace as a member. Returns a claim link, its expiration, and whether the mail provider accepted the message. Creating a new invite for the same email replaces any unused link. Requires owner or admin access.",
	}, http.MethodPost, inviteLimit.wrap(h, h.CreateInvite), func(in mcpInviteMemberIn) mcpManagementRequest {
		return mcpManagementRequest{body: in}
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_invites",
		Description: "List pending, unexpired workspace invitations and their IDs. Requires owner or admin access.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, h.mcpListInvites)

	addMCPManagementTool[mcpInviteIDIn, issuedInviteJSON](h, s, &mcp.Tool{
		Name:        "resend_invite",
		Description: "Replace an unused invite with a new invitation ID, claim link, and expiration. Returns whether the mail provider accepted the message. Requires owner or admin access.",
	}, http.MethodPost, inviteLimit.wrap(h, h.ResendInvite), mcpInviteIDIn.request)

	addMCPManagementTool[mcpInviteIDIn, mcpOK](h, s, &mcp.Tool{
		Name:        "revoke_invite",
		Description: "Revoke an unused workspace invitation by ID, invalidating its claim link. Requires owner or admin access.",
	}, http.MethodDelete, h.RevokeInvite, mcpInviteIDIn.request)

	addMCPManagementTool[struct{}, mcpTeamListOut](h, s, &mcp.Tool{
		Name:        "list_teams",
		Description: "List workspace teams with their IDs, URL slugs, and member counts. Requires owner or admin access.",
	}, http.MethodGet, h.ListTeams, func(struct{}) mcpManagementRequest {
		return mcpManagementRequest{}
	})

	addMCPManagementTool[mcpTeamIDIn, teamJSON](h, s, &mcp.Tool{
		Name:        "get_team",
		Description: "Get a team and its members, including each member's routing priority. Requires owner or admin access.",
	}, http.MethodGet, h.GetTeam, mcpTeamIDIn.request)

	addMCPManagementTool[mcpCreateTeamIn, teamJSON](h, s, &mcp.Tool{
		Name:        "create_team",
		Description: "Create an empty team with a name and optional URL slug. Requires owner or admin access.",
	}, http.MethodPost, h.CreateTeam, func(in mcpCreateTeamIn) mcpManagementRequest {
		return mcpManagementRequest{body: in}
	})

	addMCPManagementTool[mcpUpdateTeamIn, teamJSON](h, s, &mcp.Tool{
		Name:        "update_team",
		Description: "Change a team's name or URL slug. Changing the slug changes the team's public page URL. Requires owner or admin access.",
	}, http.MethodPatch, h.PatchTeam, func(in mcpUpdateTeamIn) mcpManagementRequest {
		req := in.mcpTeamIDIn.request()
		req.body = in.mcpTeamPatch
		return req
	})

	addMCPManagementTool[mcpTeamIDIn, mcpOK](h, s, &mcp.Tool{
		Name:        "delete_team",
		Description: "Delete a team, remove its memberships, and detach its event types from the team. Requires owner or admin access.",
	}, http.MethodDelete, h.DeleteTeam, mcpTeamIDIn.request)

	addMCPManagementTool[mcpAddTeamMemberIn, teamJSON](h, s, &mcp.Tool{
		Name:        "add_team_member",
		Description: "Add an existing active workspace member to a team, optionally setting their routing priority. Requires owner or admin access.",
	}, http.MethodPost, h.AddTeamMember, func(in mcpAddTeamMemberIn) mcpManagementRequest {
		req := in.mcpTeamIDIn.request()
		req.body = struct {
			UserID          string `json:"user_id"`
			RoutingPriority int    `json:"routing_priority"`
		}{UserID: in.UserID, RoutingPriority: in.RoutingPriority}
		return req
	})

	addMCPManagementTool[mcpUpdateTeamMemberIn, teamJSON](h, s, &mcp.Tool{
		Name:        "update_team_member",
		Description: "Change a team member's routing priority. Requires owner or admin access.",
	}, http.MethodPatch, h.UpdateTeamMember, func(in mcpUpdateTeamMemberIn) mcpManagementRequest {
		req := in.mcpTeamMemberIDIn.request()
		req.body = struct {
			RoutingPriority int `json:"routing_priority"`
		}{RoutingPriority: in.RoutingPriority}
		return req
	})

	addMCPManagementTool[mcpTeamMemberIDIn, mcpOK](h, s, &mcp.Tool{
		Name:        "remove_team_member",
		Description: "Remove a workspace member from a team. Requires owner or admin access.",
	}, http.MethodDelete, h.RemoveTeamMember, mcpTeamMemberIDIn.request)
}

func (h *Handler) mcpListMembers(ctx context.Context, _ *mcp.CallToolRequest, in mcpListMembersIn) (*mcp.CallToolResult, mcpListMembersOut, error) {
	var req mcpManagementRequest
	if in.IncludeArchived {
		req.query = url.Values{"include_archived": {"true"}}
	}
	members, err := callMCPManagement[[]mcpMember](ctx, h, http.MethodGet, h.ListUsers, req)
	return nil, mcpListMembersOut{Members: members}, err
}

func (h *Handler) mcpListInvites(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, mcpListInvitesOut, error) {
	invites, err := callMCPManagement[[]mcpPendingInvite](ctx, h, http.MethodGet, h.ListInvites, mcpManagementRequest{})
	return nil, mcpListInvitesOut{Invites: invites}, err
}

// The REST router limits invite creation and resending by IP. Both MCP tools
// share the same limit keyed by the authenticated workspace user.
type mcpInviteRateLimit struct {
	mu          sync.Mutex
	windows     map[string]mcpInviteWindow
	nextCleanup time.Time
}

type mcpInviteWindow struct {
	count     int
	expiresAt time.Time
}

func (l *mcpInviteRateLimit) allow(userID string, now time.Time) bool {
	const period = time.Minute
	const limit = 20

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.windows == nil {
		l.windows = make(map[string]mcpInviteWindow)
	}
	if !now.Before(l.nextCleanup) {
		for id, window := range l.windows {
			if !now.Before(window.expiresAt) {
				delete(l.windows, id)
			}
		}
		l.nextCleanup = now.Add(period)
	}

	window := l.windows[userID]
	if !now.Before(window.expiresAt) {
		window = mcpInviteWindow{expiresAt: now.Add(period)}
	}
	if window.count >= limit {
		return false
	}
	window.count++
	l.windows[userID] = window
	return true
}

func (l *mcpInviteRateLimit) wrap(h *Handler, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if admin, ok := userFromContext(r.Context()); ok && admin.IsAdmin && !l.allow(admin.ID, time.Now()) {
			h.writeError(w, http.StatusTooManyRequests, "invitation rate limit exceeded. Try again in a minute.")
			return
		}
		next(w, r)
	}
}
