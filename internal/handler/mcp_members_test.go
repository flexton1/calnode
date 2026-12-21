package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/calnode/calnode/internal/mailer"
)

func TestMCPMemberInviteLifecycle(t *testing.T) {
	f := newSkipAvailabilityFixture(t)
	outbox := &captureMailer{}
	f.h.SetMailer(outbox, "https://calendar.example")
	connect := f.mcpOverHTTP(t)
	admin := connect(f.issueAPIKey(t, f.adminID))
	member := connect(f.issueAPIKey(t, f.memberID))

	inviteArgs := map[string]any{"email": " New.Member@Example.Com "}
	requireMCPManagementToolError(t, member, "invite_member", inviteArgs, "admin access required")
	requireMCPManagementToolError(t, member, "list_invites", nil, "admin access required")
	if list := callMCPManagementTool[mcpListInvitesOut](t, admin, "list_invites", nil); len(list.Invites) != 0 {
		t.Fatalf("invites after denied creation = %+v", list.Invites)
	}

	requireMCPManagementToolError(t, admin, "invite_member", map[string]any{"email": "not-an-email"}, "email must be a valid email address")
	original := callMCPManagementTool[issuedInviteJSON](t, admin, "invite_member", inviteArgs)
	if original.ID == "" || original.Email != "new.member@example.com" ||
		!strings.HasPrefix(original.InviteURL, "https://calendar.example/admin/invite/") ||
		original.ExpiresAt == "" || !original.EmailSent {
		t.Fatalf("invite_member = %+v", original)
	}
	if msg := outbox.find(original.Email); msg == nil || !strings.Contains(msg.Text, original.InviteURL) {
		t.Fatal("invite_member did not send the claim link to the intended recipient")
	}
	list := callMCPManagementTool[mcpListInvitesOut](t, admin, "list_invites", nil)
	if len(list.Invites) != 1 || list.Invites[0].ID != original.ID || list.Invites[0].CreatedBy != f.adminID {
		t.Fatalf("list_invites = %+v, want invitation %q created by %q", list.Invites, original.ID, f.adminID)
	}

	checkLink := func(inviteURL string, want int) {
		t.Helper()
		parsed, err := url.Parse(inviteURL)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodGet, "/v1/invites", nil)
		req.SetPathValue("token", strings.TrimPrefix(parsed.Path, "/admin/invite/"))
		rec := httptest.NewRecorder()
		f.h.GetInvite(rec, req)
		if rec.Code != want {
			t.Errorf("invite lookup status = %d, want %d", rec.Code, want)
		}
	}

	inviteID := map[string]any{"invite_id": original.ID}
	checkLink(original.InviteURL, http.StatusOK)
	requireMCPManagementToolError(t, member, "resend_invite", inviteID, "admin access required")
	requireMCPManagementToolError(t, member, "revoke_invite", inviteID, "admin access required")
	checkLink(original.InviteURL, http.StatusOK)

	if _, err := f.db.Exec(`CREATE TRIGGER fail_invite_insert BEFORE INSERT ON invite_tokens
		BEGIN SELECT RAISE(ABORT, 'invite insert failed'); END`); err != nil {
		t.Fatal(err)
	}
	requireMCPManagementToolError(t, admin, "resend_invite", inviteID, "internal error")
	checkLink(original.InviteURL, http.StatusOK)
	if _, err := f.db.Exec(`DROP TRIGGER fail_invite_insert`); err != nil {
		t.Fatal(err)
	}

	fresh := callMCPManagementTool[issuedInviteJSON](t, admin, "resend_invite", inviteID)
	if fresh.ID == original.ID || fresh.Email != original.Email || fresh.InviteURL == original.InviteURL {
		t.Fatalf("resend_invite did not replace the previous link: %+v", fresh)
	}
	if to := outbox.recipients(); len(to) != 2 || to[1] != original.Email {
		t.Fatalf("invitation message recipients = %v, want two messages addressed to %q", to, original.Email)
	}
	checkLink(original.InviteURL, http.StatusNotFound)
	checkLink(fresh.InviteURL, http.StatusOK)
	callMCPManagementTool[mcpOK](t, admin, "revoke_invite", map[string]any{"invite_id": fresh.ID})
	checkLink(fresh.InviteURL, http.StatusNotFound)
	if list := callMCPManagementTool[mcpListInvitesOut](t, admin, "list_invites", nil); len(list.Invites) != 0 {
		t.Errorf("invites after revoke = %+v", list.Invites)
	}
}

type failingInviteMailer struct{}

func (failingInviteMailer) Send(context.Context, mailer.Message) error {
	return errors.New("provider unavailable")
}

func TestMCPInviteReturnsLinkOnEmailFailure(t *testing.T) {
	f := newSkipAvailabilityFixture(t)
	f.h.SetMailer(failingInviteMailer{}, "https://calendar.example")
	admin := f.mcpOverHTTP(t)(f.issueAPIKey(t, f.adminID))
	invite := callMCPManagementTool[issuedInviteJSON](t, admin, "invite_member", map[string]any{"email": "guest@example.com"})
	if invite.ID == "" || invite.InviteURL == "" || invite.EmailSent {
		t.Fatalf("invite after send failure = %+v; want a usable link and email_sent=false", invite)
	}
	link := httptest.NewRequest(http.MethodGet, invite.InviteURL, nil)
	link.SetPathValue("token", strings.TrimPrefix(link.URL.Path, "/admin/invite/"))
	resp := httptest.NewRecorder()
	f.h.GetInvite(resp, link)
	if resp.Code != http.StatusOK {
		t.Fatalf("invite link lookup status = %d; want 200", resp.Code)
	}
}

func TestMCPManageTeamMembers(t *testing.T) {
	f := newSkipAvailabilityFixture(t)
	connect := f.mcpOverHTTP(t)
	admin := connect(f.issueAPIKey(t, f.adminID))
	member := connect(f.issueAPIKey(t, f.memberID))

	requireMCPManagementToolError(t, member, "list_members", nil, "admin access required")
	requireMCPManagementToolError(t, member, "create_team", map[string]any{"name": "Support"}, "admin access required")
	requireMCPManagementToolError(t, member, "list_teams", nil, "admin access required")
	list := callMCPManagementTool[mcpListMembersOut](t, admin, "list_members", nil)
	found := false
	for _, member := range list.Members {
		if member.ID == f.memberID && member.Role == "member" {
			found = true
		}
	}
	if !found {
		t.Fatalf("list_members did not include workspace member %q: %+v", f.memberID, list.Members)
	}

	team := callMCPManagementTool[teamJSON](t, admin, "create_team", map[string]any{"name": "Sales Team"})
	if team.ID == "" || team.Slug != "sales-team" {
		t.Fatalf("create_team = %+v", team)
	}
	team = callMCPManagementTool[teamJSON](t, admin, "update_team", map[string]any{"team_id": team.ID, "name": "Client Success"})
	if team.Name != "Client Success" || team.Slug != "sales-team" {
		t.Fatalf("update_team = %+v", team)
	}
	memberArgs := map[string]any{"team_id": team.ID, "user_id": f.memberID}
	requireMCPManagementToolError(t, member, "add_team_member", memberArgs, "admin access required")
	memberArgs["routing_priority"] = 7
	team = callMCPManagementTool[teamJSON](t, admin, "add_team_member", memberArgs)
	if len(team.Members) != 1 || team.Members[0].ID != f.memberID || team.Members[0].RoutingPriority != 7 {
		t.Fatalf("add_team_member = %+v", team.Members)
	}
	memberArgs["routing_priority"] = 0
	team = callMCPManagementTool[teamJSON](t, admin, "update_team_member", memberArgs)
	if len(team.Members) != 1 || team.Members[0].RoutingPriority != 0 {
		t.Fatalf("update_team_member = %+v", team.Members)
	}
	teams := callMCPManagementTool[mcpTeamListOut](t, admin, "list_teams", nil)
	if len(teams.Items) != 1 || teams.Items[0].ID != team.ID || teams.Items[0].MemberCount != 1 {
		t.Fatalf("list_teams = %+v", teams.Items)
	}

	delete(memberArgs, "routing_priority")
	callMCPManagementTool[mcpOK](t, admin, "remove_team_member", memberArgs)
	ids := map[string]any{"team_id": team.ID}
	if team := callMCPManagementTool[teamJSON](t, admin, "get_team", ids); team.MemberCount != 0 {
		t.Fatalf("get_team after removal = %+v", team)
	}
	callMCPManagementTool[mcpOK](t, admin, "delete_team", ids)
	requireMCPManagementToolError(t, admin, "get_team", ids, "team not found")
}

func TestMCPInviteRateLimitByUser(t *testing.T) {
	var limiter mcpInviteRateLimit
	now := time.Now()
	for i := 0; i < 20; i++ {
		if !limiter.allow("admin-1", now) {
			t.Fatalf("request %d denied before reaching the limit", i+1)
		}
	}
	if limiter.allow("admin-1", now) {
		t.Fatal("request 21 allowed in the same window")
	}
	if !limiter.allow("admin-2", now) {
		t.Fatal("a second admin was affected by the first admin's quota")
	}
	if !limiter.allow("admin-1", now.Add(time.Minute)) {
		t.Fatal("admin's window failed to reset")
	}
}
