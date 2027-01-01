package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// delegatedDenyPatterns is the explicit v1.12.1 deny list. A mutating
// route left at the zero value fails the guard unless it is named here.
var delegatedDenyPatterns = []string{
	"PATCH /v1/orgs/{id}",
	"PUT /v1/orgs/{id}/handle",
	"DELETE /v1/orgs/{id}",
	"POST /v1/orgs/{id}/members",
	"PATCH /v1/orgs/{id}/members/{user_id}",
	"DELETE /v1/orgs/{id}/members/{user_id}",
	"POST /v1/orgs/{id}/transfer-ownership",
	"POST /v1/orgs/{id}/join-tokens",
	"DELETE /v1/orgs/{id}/join-tokens/{token_id}",
	"POST /v1/projects",
	"PATCH /v1/projects/{id}",
	"DELETE /v1/projects/{id}",
	"POST /v1/projects/{id}/members",
	"PATCH /v1/projects/{id}/members/{user_id}",
	"DELETE /v1/projects/{id}/members/{user_id}",
	"POST /v1/projects/{id}/transfer-ownership",
	"POST /v1/projects/{id}/join-tokens",
	"DELETE /v1/projects/{id}/join-tokens/{token_id}",
	"POST /v1/projects/{id}/invites",
	"DELETE /v1/projects/{id}/invites/{invite_id}",
	"PATCH /v1/hosts/{id}",
	"DELETE /v1/hosts/{id}/credential",
	"POST /v1/hosts/{id}/archive",
	"PUT /v1/hosts/{id}/access/{project_id}",
	"DELETE /v1/hosts/{id}/access/{project_id}",
	"PUT /v1/hosts/{id}/shares/{project_id}",
	"DELETE /v1/hosts/{id}/shares/{project_id}",
	"POST /v1/hosts/{id}/catalog-approvals",
	"DELETE /v1/hosts/{id}/catalog-approvals/{entry_id}",
	"PATCH /v1/services/{id}",
	"PUT /v1/projects/{id}/env-sets/{set}/keys/{key}",
	"DELETE /v1/projects/{id}/env-sets/{set}/keys/{key}",
	"POST /v1/projects/{id}/env-sets/{set}/secret",
	"POST /v1/projects/{id}/env-sets/{set}/keys/{key}/reveal",
	"POST /v1/projects/{id}/catalog/{name}/private-keys/{key}/reveal",
	"POST /v1/projects/{id}/env-sets/{set}/keys/{key}/regenerate",
	"POST /v1/projects/{id}/catalog/{name}/private-keys/{key}/regenerate",
	"POST /v1/value-requests/{request_id}/fill",
	"POST /v1/value-requests/{request_id}/decline",
	"POST /v1/file-requests/{request_id}/fill",
	"POST /v1/file-requests/{request_id}/decline",
	"POST /v1/projects/{id}/registries/github/start",
	"DELETE /v1/projects/{id}/image-versions/{version_id}",
	"POST /v1/auth/github/callback",
	"POST /v1/registry-connect-requests/{request_id}/decline",
	"PUT /v1/orgs/{id}/domains/{domain_id}/assignments",
	"DELETE /v1/orgs/{id}/domains/{domain_id}",
	"PUT /v1/hosts/{id}/edge",
	"POST /v1/hosts/{id}/edge/logs",
	"POST /v1/hosts/{id}/cleanup/images",
	"POST /v1/me/notifications/read",
	"PUT /v1/me/problem-emails",
	"PUT /v1/me/language",
	"PUT /v1/me/profile",
	"PUT /v1/me/avatar",
	"DELETE /v1/me/avatar",
	"POST /v1/server-settings/challenge",
	"POST /v1/server-settings/read",
	"POST /v1/server-settings/save",
	"POST /v1/server-settings/clear",
	"POST /v1/server-settings/recovery-key",
	"POST /v1/me/passkeys/register/begin",
	"POST /v1/me/passkeys/register/finish",
	"POST /v1/me/passkeys/removal",
	"DELETE /v1/me/passkeys/removal",
	"DELETE /v1/me/passkeys/{id}",
	"POST /v1/me/passkey-prompt",
	"POST /v1/me/sign-in-methods/{provider}",
	"DELETE /v1/me/sign-in-methods/{provider}",
	"POST /v1/me/sign-in-methods/email",
	"POST /v1/me/sign-in-methods/email/inspect",
	"POST /v1/me/sign-in-methods/email/confirm",
	"POST /v1/me/passkey-check/begin",
	"POST /v1/me/passkey-check/finish",
	"POST /v1/me/sessions/signout-all",
	"PUT /v1/orgs/{id}/hosts/{host_id}/files/{name}",
	"POST /v1/orgs/{id}/hosts/{host_id}/files/{name}/apply",
	"POST /v1/orgs/{id}/hosts/{host_id}/policy",
	"PUT /v1/hosts/{id}/alert-settings",
	"POST /v1/enroll-requests/{user_code}/approve",
	"POST /v1/enroll-requests/{user_code}/deny",
	"POST /v1/setup-requests/{request_id}/approve",
	"POST /v1/setup-requests/{request_id}/decline",
	"POST /v1/removal-requests/{request_id}/approve",
	"POST /v1/removal-requests/{request_id}/decline",
	"POST /v1/host-approval-requests/{request_id}/approve",
	"POST /v1/host-approval-requests/{request_id}/decline",
	"POST /v1/copy-requests/{request_id}/approve",
	"POST /v1/copy-requests/{request_id}/decline",
	"PUT /v1/orgs/{id}/backup-storage",
	"DELETE /v1/orgs/{id}/backup-storage",
	"POST /v1/orgs/{id}/backup-storage/recovery-key",
	"PUT /v1/projects/{id}/databases/{name}",
	"DELETE /v1/projects/{id}/databases/{name}",
	"POST /v1/database-requests/{request_id}/approve",
	"POST /v1/database-requests/{request_id}/decline",
	"POST /v1/volume-copy-requests/{request_id}/approve",
	"POST /v1/volume-copy-requests/{request_id}/decline",
	"POST /v1/projects/{id}/protection/challenge",
	"PUT /v1/projects/{id}/protection",
	"POST /v1/orgs/{id}/convert",
	"PUT /v1/projects/{id}/visibility",
	"PUT /v1/projects/{id}/built-in",
	"PUT /v1/projects/{id}/log-limit",
	"DELETE /v1/projects/{id}/unlock",
	"POST /v1/unlock-requests/{request_id}/challenge",
	"POST /v1/unlock-requests/{request_id}/approve",
	"POST /v1/unlock-requests/{request_id}/decline",
	"POST /v1/sql-requests/{request_id}/try",
	"POST /v1/sql-requests/{request_id}/challenge",
	"POST /v1/sql-requests/{request_id}/approve",
	"POST /v1/sql-requests/{request_id}/decline",
	"POST /v1/sql-requests/{request_id}/end",
	"PUT /v1/orgs/{id}/relay",
	"DELETE /v1/orgs/{id}/relay",
	"POST /v1/orgs/{id}/relay/left-hosts/done",
	"POST /v1/hosts/{id}/ssh-access/off",
	"POST /v1/hosts/{id}/ssh-access/on/terms",
	"POST /v1/hosts/{id}/ssh-access/on",
	"POST /v1/hosts/{id}/terminals",
	"POST /v1/host-sessions/{id}/terms",
	"POST /v1/host-sessions/{id}/approve",
	"POST /v1/host-sessions/{id}/decline",
	"POST /v1/host-commands/{id}/terms",
	"POST /v1/host-commands/{id}/approve",
	"POST /v1/host-commands/{id}/decline",
	"POST /v1/host-commands/{id}/send",
	"POST /v1/host-commands/{id}/delete",
	"POST /v1/reports/{id}/additions",
	"DELETE /v1/reports/{id}",
	"POST /v1/feedback-connection/connect",
	"DELETE /v1/feedback-connection",
	"POST /v1/assistant/chats/{id}/turns",
	"POST /v1/assistant/turns/{id}/stop",
	"DELETE /v1/assistant/chats/{id}",
	"POST /v1/assistant/actions/{id}/confirm",
	"POST /v1/assistant/actions/{id}/cancel",
	"POST /v1/visitor-chats/search",
	"DELETE /v1/visitor-chats/{id}",
	"DELETE /v1/visitor-chats",
	"POST /v1/visitor-chats/key",
	"DELETE /v1/visitor-chats/key",
}

var delegatedAllowPatterns = []string{
	"POST /v1/requests/{request_id}/withdraw",
	"POST /v1/hosts/{id}/snapshot",
	"POST /v1/hosts/{id}/docker-usage",
	"POST /v1/hosts/{id}/check",
	"POST /v1/services/{id}/probe",
	"POST /v1/projects/{id}/catalog/{name}/logs",
	"POST /v1/projects/{id}/catalog/{name}/status",
	"POST /v1/projects/{id}/catalog/parse",
	"POST /v1/auth/signout",
	"POST /v1/confirmations/{confirmation_id}",
	"POST /v1/hosts/{id}/agent-upgrade",
	"GET /v1/orgs/{id}/domains",
	"POST /v1/orgs/{id}/domains",
	"POST /v1/orgs/{id}/domains/{domain_id}/verify",
	"POST /v1/projects/{id}/databases/{name}/backup",
	"POST /v1/projects/{id}/databases/{name}/test",
	"POST /v1/projects/{id}/database-requests",
	"POST /v1/projects/{id}/volume-copy-requests",
	"POST /v1/projects/{id}/sql-requests",
	"POST /v1/hosts/{id}/session-requests",
	"POST /v1/host-sessions/{id}/end",
	"POST /v1/host-sessions/{id}/commands",
	"POST /v1/hosts/{id}/command-requests",
	"POST /v1/reports",
}

func TestDelegatedWriteRoutesDenied(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	owner := w.user("owner@ex.com", "Owner")
	admin := w.user("admin@ex.com", "Admin")
	spare := w.user("spare@ex.com", "Spare")
	extra := w.user("extra@ex.com", "Extra")
	sc := w.scene(owner, admin, w.user("viewer@ex.com", "Viewer"), spare, extra)
	other, err := seedProject(ctx, w.mem, sc.host.OrgID, owner.ID, "Other", "other", w.now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.grant(ctx, sc.host.ID, other.ID, "metrics", owner.ID, w.now); err != nil {
		t.Fatal(err)
	}
	_, inviteHash, err := secret.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	invite, err := w.mem.CreateInvite(ctx, sc.project.ID, inviteHash, "viewer", owner.ID, w.now.Add(time.Hour), w.now, 1)
	if err != nil {
		t.Fatal(err)
	}
	tok := tokenKind(t, w, owner.ID, store.KindDelegated)
	project := sc.project.ID.String()
	host := sc.host.ID.String()
	if _, err := seedOrgMember(ctx, w.mem, sc.project.OrgID, spare.ID, "member", owner.ID, w.now); err != nil {
		t.Fatal(err)
	}
	org := "/v1/orgs/" + sc.project.OrgID.String()
	domain, err := w.mem.CreateOrgDomain(ctx, sc.project.OrgID, "example.com", strings.Repeat("t", 43), owner.ID, w.now)
	if err != nil {
		t.Fatal(err)
	}
	// api-v1 v1.70: a pending enrol request the delegated calls must not decide.
	_, enrollHash, _ := secret.NewToken()
	enrollCode := "BCDF-GHJK"
	if _, _, err := w.mem.OpenEnrollRequest(ctx, store.EnrollRequest{ID: uuid.New(), Hash: enrollHash, UserCode: enrollCode, Hostname: "pi0",
		OS: "linux", Arch: "arm64", AgentVersion: "0.2.22", RemoteAddr: "192.0.2.1", CreatedAt: w.now, ExpiresAt: w.now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	enrollSnap := func(t *testing.T) string {
		t.Helper()
		r, err := w.mem.EnrollRequestByCode(ctx, enrollCode)
		if err != nil {
			t.Fatal(err)
		}
		return r.Status
	}
	// api-v1 v1.76: a pending setup request the delegated calls must not decide.
	setupID, setupHash, _ := secret.NewToken()
	if err := w.mem.CreateSetupRequest(ctx, setupHash, store.SetupRequest{
		RequestMeta: store.RequestMeta{UserID: owner.ID, CreatedAt: w.now, ExpiresAt: w.now.Add(time.Hour)},
		OrgID:       sc.project.OrgID, Projects: []store.SetupProject{{Name: "Setup", Slug: "setup"}},
		Steps: []store.SetupStep{{Step: store.StepCreateProject, State: store.StepProposed}},
	}); err != nil {
		t.Fatal(err)
	}
	setupSnap := func(t *testing.T) string {
		t.Helper()
		r, err := w.mem.GetSetupRequest(ctx, setupHash)
		if err != nil {
			t.Fatal(err)
		}
		return r.State + "|" + r.Steps[0].State + "|" + projectNames(t, w, owner.ID)
	}
	// api-v1 v1.101: a pending removal request the delegated calls must not decide.
	removalID, removalHash, _ := secret.NewToken()
	if err := w.mem.CreateRemovalRequest(ctx, removalHash, store.RemovalRequest{
		RequestMeta: store.RequestMeta{UserID: owner.ID, CreatedAt: w.now, ExpiresAt: w.now.Add(time.Hour)},
		OrgID:       sc.project.OrgID,
		Items:       []store.RemovalItem{{Kind: store.RemovalHost, ID: sc.host.ID, Name: sc.host.Name, State: store.RemovalProposed}},
	}); err != nil {
		t.Fatal(err)
	}
	removalSnap := func(t *testing.T) string {
		t.Helper()
		r, err := w.mem.GetRemovalRequest(ctx, removalHash)
		if err != nil {
			t.Fatal(err)
		}
		h, err := w.mem.GetHost(ctx, sc.host.ID)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("%s %s %v %v", r.State, r.Items[0].State, h.RevokedAt, h.ArchivedAt)
	}
	// api-v1 v1.104: a pending host approval request for the machine above.
	approvalID, approvalHash, _ := secret.NewToken()
	waiting, err := w.mem.EnrollRequestByCode(ctx, enrollCode)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.mem.CreateHostApproval(ctx, approvalHash, store.HostApprovalRequest{
		RequestMeta: store.RequestMeta{UserID: owner.ID, CreatedAt: w.now},
		OrgID:       sc.project.OrgID,
		Items:       []store.HostApprovalItem{{Code: enrollCode, EnrollID: waiting.ID, State: store.HostApprovalWaiting}},
	}); err != nil {
		t.Fatal(err)
	}
	approvalSnap := func(t *testing.T) string {
		t.Helper()
		r, err := w.mem.GetHostApproval(ctx, approvalHash)
		if err != nil {
			t.Fatal(err)
		}
		return r.State + " " + enrollSnap(t)
	}
	reportSnap := func(t *testing.T) string {
		page, _, err := w.mem.ListReports(ctx, owner.ID, 20, nil)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(len(page))
	}
	assistantSnap := func(t *testing.T) string {
		chats, err := w.mem.ListAssistantChats(ctx, owner.ID, 20)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(len(chats))
	}
	if err := w.mem.PutAvatar(ctx, owner.ID, store.Avatar{ContentType: "image/png", Data: []byte("x"), Version: "0123456789abcdef"}, w.now); err != nil {
		t.Fatal(err)
	}
	profileSnap := func(t *testing.T) string {
		u, err := w.mem.GetUser(ctx, owner.ID)
		if err != nil {
			t.Fatal(err)
		}
		return u.Name + " " + u.AvatarURL
	}
	passkeySnap := func(t *testing.T) string {
		t.Helper()
		keys, err := w.mem.ListPasskeys(ctx, owner.ID)
		if err != nil {
			t.Fatal(err)
		}
		_, rmErr := w.mem.GetPasskeyRemoval(ctx, owner.ID)
		return fmt.Sprintf("%d %v %d", len(keys), rmErr, w.mem.AllSessions())
	}
	protectSnap := func(t *testing.T) string {
		t.Helper()
		p, err := w.mem.GetProject(ctx, sc.project.ID)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(p.Protected)
	}
	domainSnap := func(t *testing.T) string {
		t.Helper()
		items, err := w.mem.ListOrgDomains(ctx, sc.project.OrgID)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(items)
		return string(b)
	}
	backupSnap := func(t *testing.T) string {
		t.Helper()
		dbs, err := w.mem.ListDatabases(ctx, sc.project.ID)
		if err != nil {
			t.Fatal(err)
		}
		_, stErr := w.mem.GetBackupStorage(ctx, sc.project.OrgID)
		return fmt.Sprintf("%v %v", dbs, stErr)
	}
	relaySnap := func(t *testing.T) string {
		t.Helper()
		relay, err := w.mem.GetRelay(ctx, sc.project.OrgID)
		sessions, sErr := w.mem.ListHostSessions(ctx, sc.host.ID, 10)
		commands, cErr := w.mem.ListOwnCommands(ctx, sc.host.ID, 10)
		return fmt.Sprintf("%v %v %v %v %v %v", relay, err, sessions, sErr, commands, cErr)
	}
	orgSnap := func(t *testing.T) string {
		t.Helper()
		return orgState(t, w, owner.ID, sc.project.OrgID) + "|" + joinState(t, w, sc.project.ID) + "|" + projectNames(t, w, owner.ID)
	}

	cases := []struct {
		pattern string
		method  string
		path    string
		body    string
		read    func(t *testing.T) string
	}{
		{"PATCH /v1/orgs/{id}", http.MethodPatch, org, `{"name":"Renamed"}`, orgSnap},
		{"PUT /v1/orgs/{id}/handle", http.MethodPut, org + "/handle", `{"handle":"nope"}`, orgSnap},
		{"DELETE /v1/orgs/{id}", http.MethodDelete, org, "", orgSnap},
		{"POST /v1/orgs/{id}/members", http.MethodPost, org + "/members", `{"email":"` + extra.Email + `","role":"member"}`, orgSnap},
		{"PATCH /v1/orgs/{id}/members/{user_id}", http.MethodPatch, org + "/members/" + spare.ID.String(), `{"role":"admin"}`, orgSnap},
		{"DELETE /v1/orgs/{id}/members/{user_id}", http.MethodDelete, org + "/members/" + spare.ID.String(), "", orgSnap},
		{"POST /v1/orgs/{id}/transfer-ownership", http.MethodPost, org + "/transfer-ownership", `{"user_id":"` + spare.ID.String() + `"}`, orgSnap},
		{"POST /v1/orgs/{id}/join-tokens", http.MethodPost, org + "/join-tokens", `{}`, orgSnap},
		{"DELETE /v1/orgs/{id}/join-tokens/{token_id}", http.MethodDelete, org + "/join-tokens/" + sc.join.ID.String(), "", orgSnap},
		{"POST /v1/projects", http.MethodPost, "/v1/projects", `{"name":"Nope"}`, func(t *testing.T) string {
			return projectNames(t, w, owner.ID)
		}},
		{"PATCH /v1/projects/{id}", http.MethodPatch, "/v1/projects/" + project, `{"name":"Renamed"}`, func(t *testing.T) string {
			return projectRow(t, w, sc.project.ID)
		}},
		{"DELETE /v1/projects/{id}", http.MethodDelete, "/v1/projects/" + project, "", func(t *testing.T) string {
			return projectRow(t, w, sc.project.ID)
		}},
		{"POST /v1/projects/{id}/members", http.MethodPost, "/v1/projects/" + project + "/members",
			`{"email":"` + extra.Email + `","role":"viewer"}`, func(t *testing.T) string {
				return memberRole(t, w, sc.project.ID, extra.ID)
			}},
		{"PATCH /v1/projects/{id}/members/{user_id}", http.MethodPatch, "/v1/projects/" + project + "/members/" + spare.ID.String(),
			`{"role":"admin"}`, func(t *testing.T) string {
				return memberRole(t, w, sc.project.ID, spare.ID)
			}},
		{"DELETE /v1/projects/{id}/members/{user_id}", http.MethodDelete, "/v1/projects/" + project + "/members/" + spare.ID.String(),
			"", func(t *testing.T) string {
				return memberRole(t, w, sc.project.ID, spare.ID)
			}},
		{"POST /v1/projects/{id}/transfer-ownership", http.MethodPost, "/v1/projects/" + project + "/transfer-ownership",
			`{"user_id":"` + admin.ID.String() + `"}`, func(t *testing.T) string {
				return memberRole(t, w, sc.project.ID, owner.ID) + " " + memberRole(t, w, sc.project.ID, admin.ID)
			}},
		{"POST /v1/projects/{id}/join-tokens", http.MethodPost, "/v1/projects/" + project + "/join-tokens", `{}`, func(t *testing.T) string {
			return joinState(t, w, sc.project.ID)
		}},
		{"DELETE /v1/projects/{id}/join-tokens/{token_id}", http.MethodDelete, "/v1/projects/" + project + "/join-tokens/" + sc.join.ID.String(),
			"", func(t *testing.T) string {
				return joinState(t, w, sc.project.ID)
			}},
		{"POST /v1/projects/{id}/invites", http.MethodPost, "/v1/projects/" + project + "/invites", `{"role":"viewer"}`, func(t *testing.T) string {
			return inviteState(t, w, sc.project.ID)
		}},
		{"DELETE /v1/projects/{id}/invites/{invite_id}", http.MethodDelete, "/v1/projects/" + project + "/invites/" + invite.ID.String(),
			"", func(t *testing.T) string {
				return inviteState(t, w, sc.project.ID)
			}},
		{"PATCH /v1/hosts/{id}", http.MethodPatch, "/v1/hosts/" + host, `{"name":"renamed"}`, func(t *testing.T) string {
			h, err := w.mem.GetHost(context.Background(), sc.host.ID)
			if err != nil {
				t.Fatal(err)
			}
			return h.Name
		}},
		{"DELETE /v1/hosts/{id}/credential", http.MethodDelete, "/v1/hosts/" + host + "/credential", "", func(t *testing.T) string {
			return credState(t, w, sc)
		}},
		{"POST /v1/hosts/{id}/archive", http.MethodPost, "/v1/hosts/" + host + "/archive", "", func(t *testing.T) string {
			h, err := w.mem.GetHost(context.Background(), sc.host.ID)
			if err != nil {
				t.Fatal(err)
			}
			return fmt.Sprint(h.ArchivedAt != nil)
		}},
		{"PUT /v1/hosts/{id}/access/{project_id}", http.MethodPut, "/v1/hosts/" + host + "/access/" + other.ID.String(),
			`{"level":"deploy"}`, func(t *testing.T) string {
				return accessState(t, w, sc.host.ID)
			}},
		{"DELETE /v1/hosts/{id}/access/{project_id}", http.MethodDelete, "/v1/hosts/" + host + "/access/" + other.ID.String(),
			"", func(t *testing.T) string {
				return accessState(t, w, sc.host.ID)
			}},
		{"PUT /v1/hosts/{id}/shares/{project_id}", http.MethodPut, "/v1/hosts/" + host + "/shares/" + other.ID.String(), `{"level":"deploy"}`, func(t *testing.T) string {
			return accessState(t, w, sc.host.ID)
		}},
		{"DELETE /v1/hosts/{id}/shares/{project_id}", http.MethodDelete, "/v1/hosts/" + host + "/shares/" + other.ID.String(), "", func(t *testing.T) string {
			return accessState(t, w, sc.host.ID)
		}},
		{"POST /v1/hosts/{id}/catalog-approvals", http.MethodPost, "/v1/hosts/" + host + "/catalog-approvals", `{}`, func(t *testing.T) string {
			return accessState(t, w, sc.host.ID)
		}},
		{"DELETE /v1/hosts/{id}/catalog-approvals/{entry_id}", http.MethodDelete, "/v1/hosts/" + host + "/catalog-approvals/" + uuid.NewString(), "", func(t *testing.T) string {
			return accessState(t, w, sc.host.ID)
		}},
		{"PATCH /v1/services/{id}", http.MethodPatch, "/v1/services/" + sc.svc.ID.String(), `{"display_name":"Renamed"}`, func(t *testing.T) string {
			return displayName(t, w, sc.svc.ID)
		}},
		{"PUT /v1/projects/{id}/env-sets/{set}/keys/{key}", http.MethodPut, "/v1/projects/" + project + "/env-sets/svc/keys/TOKEN",
			`{"value":"nope"}`, func(t *testing.T) string {
				return envSnap(t, w, sc.project.ID, "svc")
			}},
		{"DELETE /v1/projects/{id}/env-sets/{set}/keys/{key}", http.MethodDelete, "/v1/projects/" + project + "/env-sets/svc/keys/TOKEN",
			"", func(t *testing.T) string {
				return envSnap(t, w, sc.project.ID, "svc")
			}},
		{"POST /v1/projects/{id}/env-sets/{set}/secret", http.MethodPost, "/v1/projects/" + project + "/env-sets/svc/secret",
			`{"keys":["TOKEN"]}`, func(t *testing.T) string {
				return envSnap(t, w, sc.project.ID, "svc")
			}},
		{"POST /v1/projects/{id}/env-sets/{set}/keys/{key}/reveal", http.MethodPost, "/v1/projects/" + project + "/env-sets/svc/keys/TOKEN/reveal",
			"", func(t *testing.T) string {
				return envSnap(t, w, sc.project.ID, "svc")
			}},
		{"POST /v1/projects/{id}/catalog/{name}/private-keys/{key}/reveal", http.MethodPost, "/v1/projects/" + project + "/catalog/web/private-keys/TOKEN/reveal",
			"", func(t *testing.T) string {
				return envSnap(t, w, sc.project.ID, "svc")
			}},
		{"POST /v1/projects/{id}/env-sets/{set}/keys/{key}/regenerate", http.MethodPost, "/v1/projects/" + project + "/env-sets/svc/keys/TOKEN/regenerate",
			`{"generate":{"kind":"hex"}}`, func(t *testing.T) string {
				return envSnap(t, w, sc.project.ID, "svc")
			}},
		{"POST /v1/projects/{id}/catalog/{name}/private-keys/{key}/regenerate", http.MethodPost, "/v1/projects/" + project + "/catalog/web/private-keys/TOKEN/regenerate",
			`{"generate":{"kind":"hex"}}`, func(t *testing.T) string {
				return envSnap(t, w, sc.project.ID, "@web")
			}},
		{"POST /v1/value-requests/{request_id}/fill", http.MethodPost, "/v1/value-requests/" + strings.Repeat("A", 43) + "/fill",
			`{"value":"nope"}`, func(t *testing.T) string {
				return envSnap(t, w, sc.project.ID, "svc")
			}},
		{"POST /v1/value-requests/{request_id}/decline", http.MethodPost, "/v1/value-requests/" + strings.Repeat("A", 43) + "/decline",
			"", func(t *testing.T) string {
				return envSnap(t, w, sc.project.ID, "svc")
			}},
		{"POST /v1/file-requests/{request_id}/fill", http.MethodPost, "/v1/file-requests/" + strings.Repeat("A", 43) + "/fill",
			`{"content":"nope"}`, func(t *testing.T) string {
				return fileSnap(t, w, sc.project.ID)
			}},
		{"POST /v1/file-requests/{request_id}/decline", http.MethodPost, "/v1/file-requests/" + strings.Repeat("A", 43) + "/decline",
			"", func(t *testing.T) string {
				return fileSnap(t, w, sc.project.ID)
			}},
		{"POST /v1/projects/{id}/registries/github/start", http.MethodPost, "/v1/projects/" + project + "/registries/github/start",
			"", func(t *testing.T) string {
				return envSnap(t, w, sc.project.ID, "svc")
			}},
		{"DELETE /v1/projects/{id}/image-versions/{version_id}", http.MethodDelete, "/v1/projects/" + project + "/image-versions/1?image=ghcr.io/o/n",
			`{"digest":"sha256:` + strings.Repeat("a", 64) + `","confirm":"aaaaaaaaaaaa"}`, func(t *testing.T) string {
				return envSnap(t, w, sc.project.ID, "svc")
			}},
		{"POST /v1/auth/github/callback", http.MethodPost, "/v1/auth/github/callback",
			`{"code":"c","state":"s"}`, func(t *testing.T) string {
				return envSnap(t, w, sc.project.ID, "svc")
			}},
		{"POST /v1/registry-connect-requests/{request_id}/decline", http.MethodPost, "/v1/registry-connect-requests/" + strings.Repeat("A", 43) + "/decline",
			"", func(t *testing.T) string {
				return envSnap(t, w, sc.project.ID, "svc")
			}},
		{"PUT /v1/orgs/{id}/domains/{domain_id}/assignments", http.MethodPut, org + "/domains/" + domain.ID.String() + "/assignments",
			`{"assignments":[{"project_id":"` + project + `","pattern":"@"}]}`, domainSnap},
		{"DELETE /v1/orgs/{id}/domains/{domain_id}", http.MethodDelete, org + "/domains/" + domain.ID.String(), `{"idempotency_key":"del-1"}`, domainSnap},
		{"PUT /v1/hosts/{id}/edge", http.MethodPut, "/v1/hosts/" + host + "/edge", `{"enabled":true}`, func(t *testing.T) string {
			e, err := w.mem.GetHostEdge(ctx, sc.host.ID)
			if err != nil {
				t.Fatal(err)
			}
			return fmt.Sprintf("%v %s", e.Enabled, e.Status)
		}},
		{"POST /v1/hosts/{id}/edge/logs", http.MethodPost, "/v1/hosts/" + host + "/edge/logs", `{"lines":5}`, func(t *testing.T) string {
			return hostFileSnap(t, w, sc.host.ID)
		}},
		{"POST /v1/hosts/{id}/cleanup/images", http.MethodPost, "/v1/hosts/" + host + "/cleanup/images",
			`{"ids":["sha256:` + strings.Repeat("a", 64) + `"]}`, func(t *testing.T) string {
				return hostFileSnap(t, w, sc.host.ID)
			}},
		{"POST /v1/me/notifications/read", http.MethodPost, "/v1/me/notifications/read", `{"keys":["release:0.2.40"]}`, func(t *testing.T) string {
			reads, err := w.mem.NotificationReads(ctx, owner.ID, []string{"release:0.2.40"})
			if err != nil {
				t.Fatal(err)
			}
			return fmt.Sprint(reads)
		}},
		{"PUT /v1/me/problem-emails", http.MethodPut, "/v1/me/problem-emails", `{"on":false}`, func(t *testing.T) string {
			on, err := w.mem.ProblemEmailsOn(ctx, owner.ID)
			if err != nil {
				t.Fatal(err)
			}
			return fmt.Sprint(on)
		}},
		{"PUT /v1/me/language", http.MethodPut, "/v1/me/language", `{"language":"zh-CN"}`, func(t *testing.T) string {
			language, err := w.mem.UserLanguage(ctx, owner.ID)
			if err != nil {
				t.Fatal(err)
			}
			return language
		}},
		{"PUT /v1/me/profile", http.MethodPut, "/v1/me/profile", `{"name":"Agent"}`, profileSnap},
		{"PUT /v1/me/avatar", http.MethodPut, "/v1/me/avatar", "picture", profileSnap},
		{"DELETE /v1/me/avatar", http.MethodDelete, "/v1/me/avatar", "", profileSnap},
		{"POST /v1/server-settings/challenge", http.MethodPost, "/v1/server-settings/challenge", "", passkeySnap},
		{"POST /v1/server-settings/read", http.MethodPost, "/v1/server-settings/read", `{"credential":{}}`, passkeySnap},
		{"POST /v1/server-settings/save", http.MethodPost, "/v1/server-settings/save", `{"credential":{},"values":{"BOT_API_AGENT_RELEASE_WEBHOOK_SECRET":"x"}}`, passkeySnap},
		{"POST /v1/server-settings/clear", http.MethodPost, "/v1/server-settings/clear", `{"credential":{},"group":"robot-check"}`, passkeySnap},
		{"POST /v1/server-settings/recovery-key", http.MethodPost, "/v1/server-settings/recovery-key", `{"credential":{},"fingerprint":"x"}`, passkeySnap},
		{"POST /v1/me/passkeys/register/begin", http.MethodPost, "/v1/me/passkeys/register/begin", `{"name":"x"}`, passkeySnap},
		{"POST /v1/me/passkeys/register/finish", http.MethodPost, "/v1/me/passkeys/register/finish", `{"credential":{}}`, passkeySnap},
		{"POST /v1/me/passkeys/removal", http.MethodPost, "/v1/me/passkeys/removal", "", passkeySnap},
		{"DELETE /v1/me/passkeys/removal", http.MethodDelete, "/v1/me/passkeys/removal", "", passkeySnap},
		{"DELETE /v1/me/passkeys/{id}", http.MethodDelete, "/v1/me/passkeys/" + uuid.NewString(), "", passkeySnap},
		{"POST /v1/me/passkey-prompt", http.MethodPost, "/v1/me/passkey-prompt", `{"action":"add_passkey"}`, passkeySnap},
		{"POST /v1/me/sign-in-methods/{provider}", http.MethodPost, "/v1/me/sign-in-methods/google", "", passkeySnap},
		{"DELETE /v1/me/sign-in-methods/{provider}", http.MethodDelete, "/v1/me/sign-in-methods/google", "", passkeySnap},
		{"POST /v1/me/sign-in-methods/email", http.MethodPost, "/v1/me/sign-in-methods/email", `{"email":"b@example.com"}`, passkeySnap},
		{"POST /v1/me/sign-in-methods/email/inspect", http.MethodPost, "/v1/me/sign-in-methods/email/inspect", `{"token":"x"}`, passkeySnap},
		{"POST /v1/me/sign-in-methods/email/confirm", http.MethodPost, "/v1/me/sign-in-methods/email/confirm", `{"token":"x","password":"y"}`, passkeySnap},
		{"POST /v1/me/passkey-check/begin", http.MethodPost, "/v1/me/passkey-check/begin", "", passkeySnap},
		{"POST /v1/me/passkey-check/finish", http.MethodPost, "/v1/me/passkey-check/finish", `{"credential":{}}`, passkeySnap},
		{"POST /v1/me/sessions/signout-all", http.MethodPost, "/v1/me/sessions/signout-all", "", passkeySnap},
		{"PUT /v1/orgs/{id}/hosts/{host_id}/files/{name}", http.MethodPut, org + "/hosts/" + host + "/files/dd-policy", `{"content":"x"}`, func(t *testing.T) string {
			return hostFileSnap(t, w, sc.host.ID)
		}},
		{"POST /v1/orgs/{id}/hosts/{host_id}/files/{name}/apply", http.MethodPost, org + "/hosts/" + host + "/files/dd-policy/apply", `{"version":1}`, func(t *testing.T) string {
			return hostFileSnap(t, w, sc.host.ID)
		}},
		{"POST /v1/orgs/{id}/hosts/{host_id}/policy", http.MethodPost, org + "/hosts/" + host + "/policy", `{"base_hash":"` + strings.Repeat("a", 64) + `","edge":true,"images":[],"projects":[]}`, func(t *testing.T) string {
			return hostFileSnap(t, w, sc.host.ID)
		}},
		{"PUT /v1/hosts/{id}/alert-settings", http.MethodPut, "/v1/hosts/" + host + "/alert-settings", `{"alerts_enabled":false}`, func(t *testing.T) string {
			s, err := w.mem.GetHostAlertSettings(ctx, sc.host.ID)
			if err != nil {
				t.Fatal(err)
			}
			return fmt.Sprintf("%v %v", s.AlertsEnabled, s.DiskMaxUsedPercent)
		}},
		{"POST /v1/enroll-requests/{user_code}/approve", http.MethodPost, "/v1/enroll-requests/" + enrollCode + "/approve",
			`{"org_id":"` + sc.project.OrgID.String() + `"}`, enrollSnap},
		{"POST /v1/enroll-requests/{user_code}/deny", http.MethodPost, "/v1/enroll-requests/" + enrollCode + "/deny", "", enrollSnap},
		{"POST /v1/setup-requests/{request_id}/approve", http.MethodPost, "/v1/setup-requests/" + setupID + "/approve",
			`{"steps":["create_project"]}`, setupSnap},
		{"POST /v1/setup-requests/{request_id}/decline", http.MethodPost, "/v1/setup-requests/" + setupID + "/decline", "", setupSnap},
		{"POST /v1/removal-requests/{request_id}/approve", http.MethodPost, "/v1/removal-requests/" + removalID + "/approve",
			`{"items":["` + host + `"]}`, removalSnap},
		{"POST /v1/removal-requests/{request_id}/decline", http.MethodPost, "/v1/removal-requests/" + removalID + "/decline", "", removalSnap},
		{"POST /v1/host-approval-requests/{request_id}/approve", http.MethodPost, "/v1/host-approval-requests/" + approvalID + "/approve",
			`{"codes":["` + enrollCode + `"]}`, approvalSnap},
		{"POST /v1/host-approval-requests/{request_id}/decline", http.MethodPost, "/v1/host-approval-requests/" + approvalID + "/decline", "", approvalSnap},
		{"POST /v1/copy-requests/{request_id}/approve", http.MethodPost, "/v1/copy-requests/" + strings.Repeat("A", 43) + "/approve",
			`{"keys":["A"]}`, func(t *testing.T) string { return envSnap(t, w, sc.project.ID, "svc") }},
		{"POST /v1/copy-requests/{request_id}/decline", http.MethodPost, "/v1/copy-requests/" + strings.Repeat("A", 43) + "/decline",
			"", func(t *testing.T) string { return envSnap(t, w, sc.project.ID, "svc") }},
		{"PUT /v1/orgs/{id}/backup-storage", http.MethodPut, org + "/backup-storage", `{}`, backupSnap},
		{"DELETE /v1/orgs/{id}/backup-storage", http.MethodDelete, org + "/backup-storage", "", backupSnap},
		{"POST /v1/orgs/{id}/backup-storage/recovery-key", http.MethodPost, org + "/backup-storage/recovery-key", "", backupSnap},
		{"PUT /v1/projects/{id}/databases/{name}", http.MethodPut, "/v1/projects/" + project + "/databases/app", `{}`, backupSnap},
		{"DELETE /v1/projects/{id}/databases/{name}", http.MethodDelete, "/v1/projects/" + project + "/databases/app", "", backupSnap},
		{"POST /v1/database-requests/{request_id}/approve", http.MethodPost, "/v1/database-requests/" + strings.Repeat("A", 43) + "/approve", "", backupSnap},
		{"POST /v1/database-requests/{request_id}/decline", http.MethodPost, "/v1/database-requests/" + strings.Repeat("A", 43) + "/decline", "", backupSnap},
		{"POST /v1/volume-copy-requests/{request_id}/approve", http.MethodPost, "/v1/volume-copy-requests/" + strings.Repeat("A", 43) + "/approve", "", protectSnap},
		{"POST /v1/volume-copy-requests/{request_id}/decline", http.MethodPost, "/v1/volume-copy-requests/" + strings.Repeat("A", 43) + "/decline", "", protectSnap},
		{"POST /v1/projects/{id}/protection/challenge", http.MethodPost, "/v1/projects/" + project + "/protection/challenge", `{"protected":true}`, protectSnap},
		{"PUT /v1/projects/{id}/protection", http.MethodPut, "/v1/projects/" + project + "/protection", `{"protected":true}`, protectSnap},
		{"POST /v1/orgs/{id}/convert", http.MethodPost, org + "/convert", `{}`, orgSnap},
		{"PUT /v1/projects/{id}/visibility", http.MethodPut, "/v1/projects/" + project + "/visibility", `{"visibility":"org_view"}`, func(t *testing.T) string { return projectRow(t, w, sc.project.ID) }},
		{"PUT /v1/projects/{id}/built-in", http.MethodPut, "/v1/projects/" + project + "/built-in", `{"database_jobs":false}`, func(t *testing.T) string { return projectRow(t, w, sc.project.ID) }},
		{"PUT /v1/projects/{id}/log-limit", http.MethodPut, "/v1/projects/" + project + "/log-limit", `{"days":30,"hour":3,"tz":"UTC"}`, func(t *testing.T) string { return projectRow(t, w, sc.project.ID) }},
		{"DELETE /v1/projects/{id}/unlock", http.MethodDelete, "/v1/projects/" + project + "/unlock", "", protectSnap},
		{"POST /v1/unlock-requests/{request_id}/challenge", http.MethodPost, "/v1/unlock-requests/" + strings.Repeat("A", 43) + "/challenge", "", protectSnap},
		{"POST /v1/unlock-requests/{request_id}/approve", http.MethodPost, "/v1/unlock-requests/" + strings.Repeat("A", 43) + "/approve", "", protectSnap},
		{"POST /v1/unlock-requests/{request_id}/decline", http.MethodPost, "/v1/unlock-requests/" + strings.Repeat("A", 43) + "/decline", "", protectSnap},
		{"POST /v1/sql-requests/{request_id}/try", http.MethodPost, "/v1/sql-requests/" + strings.Repeat("A", 43) + "/try", "", protectSnap},
		{"POST /v1/sql-requests/{request_id}/challenge", http.MethodPost, "/v1/sql-requests/" + strings.Repeat("A", 43) + "/challenge", "", protectSnap},
		{"POST /v1/sql-requests/{request_id}/approve", http.MethodPost, "/v1/sql-requests/" + strings.Repeat("A", 43) + "/approve", "", protectSnap},
		{"POST /v1/sql-requests/{request_id}/decline", http.MethodPost, "/v1/sql-requests/" + strings.Repeat("A", 43) + "/decline", "", protectSnap},
		{"POST /v1/sql-requests/{request_id}/end", http.MethodPost, "/v1/sql-requests/" + strings.Repeat("A", 43) + "/end", "", protectSnap},
		{"PUT /v1/orgs/{id}/relay", http.MethodPut, org + "/relay", `{}`, relaySnap},
		{"DELETE /v1/orgs/{id}/relay", http.MethodDelete, org + "/relay", "", relaySnap},
		{"POST /v1/orgs/{id}/relay/left-hosts/done", http.MethodPost, org + "/relay/left-hosts/done", `{}`, relaySnap},
		{"POST /v1/hosts/{id}/ssh-access/off", http.MethodPost, "/v1/hosts/" + sc.host.ID.String() + "/ssh-access/off", "", relaySnap},
		{"POST /v1/hosts/{id}/ssh-access/on/terms", http.MethodPost, "/v1/hosts/" + sc.host.ID.String() + "/ssh-access/on/terms", `{}`, relaySnap},
		{"POST /v1/hosts/{id}/ssh-access/on", http.MethodPost, "/v1/hosts/" + sc.host.ID.String() + "/ssh-access/on", `{"terms":"","answer":{}}`, relaySnap},
		{"POST /v1/hosts/{id}/terminals", http.MethodPost, "/v1/hosts/" + sc.host.ID.String() + "/terminals", `{}`, relaySnap},
		{"POST /v1/host-sessions/{id}/terms", http.MethodPost, "/v1/host-sessions/" + strings.Repeat("A", 43) + "/terms", "", relaySnap},
		{"POST /v1/host-sessions/{id}/approve", http.MethodPost, "/v1/host-sessions/" + strings.Repeat("A", 43) + "/approve", "", relaySnap},
		{"POST /v1/host-sessions/{id}/decline", http.MethodPost, "/v1/host-sessions/" + strings.Repeat("A", 43) + "/decline", "", relaySnap},
		{"POST /v1/host-commands/{id}/terms", http.MethodPost, "/v1/host-commands/" + strings.Repeat("A", 43) + "/terms", "", relaySnap},
		{"POST /v1/host-commands/{id}/approve", http.MethodPost, "/v1/host-commands/" + strings.Repeat("A", 43) + "/approve", "", relaySnap},
		{"POST /v1/host-commands/{id}/decline", http.MethodPost, "/v1/host-commands/" + strings.Repeat("A", 43) + "/decline", "", relaySnap},
		{"POST /v1/host-commands/{id}/send", http.MethodPost, "/v1/host-commands/" + strings.Repeat("A", 43) + "/send", "", relaySnap},
		{"POST /v1/host-commands/{id}/delete", http.MethodPost, "/v1/host-commands/" + strings.Repeat("A", 43) + "/delete", "", relaySnap},
		{"POST /v1/reports/{id}/additions", http.MethodPost, "/v1/reports/" + uuid.NewString() + "/additions", `{}`, reportSnap},
		{"DELETE /v1/reports/{id}", http.MethodDelete, "/v1/reports/" + uuid.NewString(), "", reportSnap},
		{"POST /v1/feedback-connection/connect", http.MethodPost, "/v1/feedback-connection/connect", `{"credential":{}}`, reportSnap},
		{"DELETE /v1/feedback-connection", http.MethodDelete, "/v1/feedback-connection", `{"credential":{}}`, reportSnap},
		{"POST /v1/assistant/chats/{id}/turns", http.MethodPost, "/v1/assistant/chats/" + uuid.NewString() + "/turns", `{}`, assistantSnap},
		{"POST /v1/assistant/turns/{id}/stop", http.MethodPost, "/v1/assistant/turns/" + uuid.NewString() + "/stop", "", assistantSnap},
		{"DELETE /v1/assistant/chats/{id}", http.MethodDelete, "/v1/assistant/chats/" + uuid.NewString(), "", assistantSnap},
		{"POST /v1/assistant/actions/{id}/confirm", http.MethodPost, "/v1/assistant/actions/" + uuid.NewString() + "/confirm", "", assistantSnap},
		{"POST /v1/assistant/actions/{id}/cancel", http.MethodPost, "/v1/assistant/actions/" + uuid.NewString() + "/cancel", "", assistantSnap},
		{"POST /v1/visitor-chats/search", http.MethodPost, "/v1/visitor-chats/search", `{}`, reportSnap},
		{"DELETE /v1/visitor-chats/{id}", http.MethodDelete, "/v1/visitor-chats/AAAAAAAAAAAAAAAAAAAAAAAAAA", ``, reportSnap},
		{"DELETE /v1/visitor-chats", http.MethodDelete, "/v1/visitor-chats", `{"credential":{}}`, reportSnap},
		{"POST /v1/visitor-chats/key", http.MethodPost, "/v1/visitor-chats/key", `{"credential":{}}`, reportSnap},
		{"DELETE /v1/visitor-chats/key", http.MethodDelete, "/v1/visitor-chats/key", `{"credential":{}}`, reportSnap},
	}
	if len(cases) != len(delegatedDenyPatterns) {
		t.Fatalf("cases %d, deny list %d", len(cases), len(delegatedDenyPatterns))
	}
	for i, tc := range cases {
		if tc.pattern != delegatedDenyPatterns[i] {
			t.Fatalf("case %d pattern %s, list %s", i, tc.pattern, delegatedDenyPatterns[i])
		}
		t.Run(tc.pattern, func(t *testing.T) {
			beforeSnap := tc.read(t)
			before := w.mem.AllAudits()
			status, env := w.do(tok, tc.method, tc.path, tc.body)
			mustHTTP(t, status, env, http.StatusForbidden, "forbidden", "forbidden")
			if env.Payload != nil {
				t.Fatalf("payload %#v", env.Payload)
			}
			if got := tc.read(t); got != beforeSnap {
				t.Fatalf("target changed\nbefore %s\nafter  %s", beforeSnap, got)
			}
			rows := w.mem.AllAudits()
			if len(rows) != len(before)+1 {
				t.Fatalf("audit rows %d, want %d", len(rows), len(before)+1)
			}
			assertDelegatedDenied(t, rows[len(rows)-1], owner.ID, tc.pattern)
		})
	}
}

func TestDelegatedDenyUnknownProject(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	owner := w.user("owner@ex.com", "Owner")
	extra := w.user("extra@ex.com", "Extra")
	sc := w.scene(owner, w.user("admin@ex.com", "Admin"), w.user("viewer@ex.com", "Viewer"), w.user("spare@ex.com", "Spare"), extra)
	foreign, err := seedProject(ctx, w.mem, w.mem.PersonalOrg(extra.ID), extra.ID, "Foreign", "foreign", w.now)
	if err != nil {
		t.Fatal(err)
	}
	tok := tokenKind(t, w, owner.ID, store.KindDelegated)
	ownedPath := "/v1/projects/" + sc.project.ID.String()
	beforeName := projectRow(t, w, sc.project.ID)
	before := len(w.mem.AllAudits())
	ownedStatus, owned := w.do(tok, http.MethodPatch, ownedPath, `{"name":"Renamed"}`)
	mustHTTP(t, ownedStatus, owned, http.StatusForbidden, "forbidden", "forbidden")
	if projectRow(t, w, sc.project.ID) != beforeName {
		t.Fatal("owned project changed")
	}
	assertDelegatedDenied(t, w.mem.AllAudits()[before], owner.ID, "PATCH /v1/projects/{id}")

	cases := []struct {
		name string
		id   uuid.UUID
	}{
		{"random", uuid.MustParse("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa")},
		{"non-member", foreign.ID},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n := len(w.mem.AllAudits())
			status, env := w.do(tok, http.MethodPatch, "/v1/projects/"+tc.id.String(), `{"name":"Renamed"}`)
			mustHTTP(t, status, env, ownedStatus, owned.Code, owned.Msg)
			if env.Payload != nil || owned.Payload != nil {
				t.Fatalf("payload owned %#v other %#v", owned.Payload, env.Payload)
			}
			rows := w.mem.AllAudits()
			if len(rows) != n+1 {
				t.Fatalf("audit rows %d, want %d", len(rows), n+1)
			}
			assertDelegatedDenied(t, rows[len(rows)-1], owner.ID, "PATCH /v1/projects/{id}")
		})
	}
}

func TestDelegatedAllowRoutes(t *testing.T) {
	w := newWorld(t)
	owner := w.user("owner@ex.com", "Owner")
	sc := w.scene(owner, w.user("admin@ex.com", "Admin"), w.user("viewer@ex.com", "Viewer"), w.user("spare@ex.com", "Spare"), w.user("extra@ex.com", "Extra"))
	answerTasks(w.hello(sc))
	project := sc.project.ID.String()
	host := sc.host.ID.String()
	// A missing catalog name or confirmation id is the handler's not_found.
	// Delegated logs and confirm already return 200 through Server.Handler()
	// in TestCatalogConfirmationAndIdempotency (catalog_http_test.go: the
	// del-1 confirm, then the logs call). Delegated status on a real entry
	// with that test's connected agent returns 200 in the same test.
	cases := []struct {
		name   string
		method string
		path   string
		body   string
		status int
		code   string
		msg    string
	}{
		{"signout", http.MethodPost, "/v1/auth/signout", "", http.StatusOK, "ok", "ok"},
		{"parse", http.MethodPost, "/v1/projects/" + project + "/catalog/parse", `{"command":"npm run dev","shell":false}`, http.StatusOK, "ok", "ok"},
		{"logs", http.MethodPost, "/v1/projects/" + project + "/catalog/missing/logs", `{"host_id":"` + host + `"}`, http.StatusNotFound, "not_found", "not found"},
		{"status", http.MethodPost, "/v1/projects/" + project + "/catalog/missing/status", `{"host_id":"` + host + `"}`, http.StatusNotFound, "not_found", "not found"},
		{"snapshot", http.MethodPost, "/v1/hosts/" + host + "/snapshot", "", http.StatusOK, "ok", "ok"},
		{"probe", http.MethodPost, "/v1/services/" + sc.svc.ID.String() + "/probe", `{"protocol":"http","port":8080,"path":"/"}`, http.StatusOK, "ok", "ok"},
		{"confirm", http.MethodPost, "/v1/confirmations/" + strings.Repeat("a", 43), confirmBody("allow-1"), http.StatusNotFound, "not_found", "not found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tok := tokenKind(t, w, owner.ID, store.KindDelegated)
			status, env := w.do(tok, tc.method, tc.path, tc.body)
			mustHTTP(t, status, env, tc.status, tc.code, tc.msg)
			if denied := countAction(w.mem.AllAudits(), audit.ActionDelegatedDenied); denied != 0 {
				t.Fatalf("delegated.denied rows %d", denied)
			}
			if tc.name == "parse" && objectPayload(t, env)["exec"] != "npm" {
				t.Fatalf("parse payload %#v", env.Payload)
			}
			if tc.name == "signout" {
				again, env := w.do(tok, http.MethodGet, "/v1/me", "")
				mustHTTP(t, again, env, http.StatusUnauthorized, "unauthorized", "unauthorized")
			}
		})
	}
}

// TestDelegatedHandlerRoutes calls one delegatedHandler route of each class.
// The wrapper must not add a delegated.denied row. The handler keeps its own
// status and, where it writes one, its own audit action.
func TestDelegatedHandlerRoutes(t *testing.T) {
	w := newWorld(t)
	owner := w.user("owner@ex.com", "Owner")
	sc := w.scene(owner, w.user("admin@ex.com", "Admin"), w.user("viewer@ex.com", "Viewer"), w.user("spare@ex.com", "Spare"), w.user("extra@ex.com", "Extra"))
	createProgram(t, w, w.token(owner.ID), sc.project.ID, "tra", "pnpm run dev", false)
	conn := helloAgent(t, w, sc.host, sc.credPlain, sc.credID, allowPrograms(false), nil)
	watchTasks(t, conn, succeededTask)
	tok := tokenKind(t, w, owner.ID, store.KindDelegated)
	project := sc.project.ID.String()
	host := sc.host.ID.String()

	t.Run("d25 run", func(t *testing.T) {
		status, env := postAct(w, tok, project, "tra", "run", host, "handler-run", nil)
		mustHTTP(t, status, env, http.StatusAccepted, "ok", "ok")
		if id, _ := objectPayload(t, env)["confirmation_id"].(string); len(id) != 43 {
			t.Fatalf("confirmation %#v", env.Payload)
		}
		assertOwnAudit(t, w, audit.ActionProgramConfirmation, audit.DecisionAllowed, sc.project.ID)
		assertNoDelegatedDenied(t, w)
	})
	t.Run("refuseDelegated permissions", func(t *testing.T) {
		status, env := w.do(tok, http.MethodPut, "/v1/projects/"+project+"/catalog/tra/permissions", `{"grants":[]}`)
		mustHTTP(t, status, env, http.StatusForbidden, "forbidden", "forbidden")
		assertOwnAudit(t, w, audit.ActionCatalogPermissions, audit.DecisionDenied, sc.project.ID)
		assertNoDelegatedDenied(t, w)
	})
	t.Run("requireConsole file put", func(t *testing.T) {
		before := len(w.mem.AllAudits())
		status, env := w.do(tok, http.MethodPut, "/v1/projects/"+project+"/files/note.txt", `{"content":"x","secret":false}`)
		mustHTTP(t, status, env, http.StatusForbidden, "forbidden", "forbidden")
		if len(w.mem.AllAudits()) != before {
			t.Fatalf("requireConsole wrote %d audit rows", len(w.mem.AllAudits())-before)
		}
		assertNoDelegatedDenied(t, w)
	})
	t.Run("consoleUser grant delete", func(t *testing.T) {
		before := len(w.mem.AllAudits())
		status, env := w.do(tok, http.MethodDelete, "/v1/me/grants/"+uuid.MustParse("bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb").String(), "")
		mustHTTP(t, status, env, http.StatusUnauthorized, "unauthorized", "unauthorized")
		if len(w.mem.AllAudits()) != before {
			t.Fatalf("consoleUser wrote %d audit rows", len(w.mem.AllAudits())-before)
		}
		assertNoDelegatedDenied(t, w)
	})
}

func TestDelegatedRouteGuard(t *testing.T) {
	if got := undeclaredDelegated(contractRoutes(), delegatedDenyPatterns); len(got) != 0 {
		t.Fatalf("routes with no delegated decision: %s", strings.Join(got, ", "))
	}
	found := map[string]delegatedPolicy{}
	for _, rt := range contractRoutes() {
		found[rt.pattern] = rt.delegated
	}
	for _, pattern := range delegatedDenyPatterns {
		got, ok := found[pattern]
		if !ok {
			t.Fatalf("deny list names a route that is not registered: %s", pattern)
		}
		if got != delegatedDeny {
			t.Fatalf("%s policy %d, want deny", pattern, got)
		}
	}
	for _, pattern := range delegatedAllowPatterns {
		got, ok := found[pattern]
		if !ok {
			t.Fatalf("allow list names a route that is not registered: %s", pattern)
		}
		if got != delegatedAllow {
			t.Fatalf("%s policy %d, want allow", pattern, got)
		}
	}

	deny := []string{"POST /v1/projects", "GET /v1/projects"}
	cases := []struct {
		name    string
		pattern string
		policy  delegatedPolicy
		flag    bool
	}{
		{"zero value not on the deny list", "POST /v1/made-up", delegatedDeny, true},
		{"zero value on the deny list", "POST /v1/projects", delegatedDeny, false},
		{"explicit allow", "POST /v1/made-up", delegatedAllow, false},
		{"explicit handler", "PATCH /v1/made-up", delegatedHandler, false},
		{"zero-value GET is flagged", "GET /v1/made-up", delegatedDeny, true},
		{"zero-value GET on the deny list is still flagged", "GET /v1/projects", delegatedDeny, true},
		{"explicit read allow", "GET /v1/made-up", delegatedAllow, false},
		{"explicit read deny", "GET /v1/made-up", delegatedDenyRead, false},
		{"zero-value POST /oauth/token is flagged", "POST /oauth/token", delegatedDeny, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := undeclaredDelegated([]route{{pattern: tc.pattern, delegated: tc.policy}}, deny)
			flagged := len(got) == 1 && got[0] == tc.pattern
			if flagged != tc.flag {
				t.Fatalf("flagged %v, want %v (%v)", flagged, tc.flag, got)
			}
		})
	}
}

// undeclaredDelegated returns the routes whose policy is the zero value
// without a decision behind it. A mutating route may be the zero value only
// when it is on deny. A read route never may: delegatedDeny does not refuse
// reads, so a read must say delegatedAllow or delegatedDenyRead (review
// batch 2, item 29). A route added with no decision shows up here.
func undeclaredDelegated(routes []route, deny []string) []string {
	listed := map[string]bool{}
	for _, pattern := range deny {
		listed[pattern] = true
	}
	var out []string
	for _, rt := range routes {
		if rt.delegated != delegatedDeny {
			continue
		}
		method, _, ok := strings.Cut(rt.pattern, " ")
		if ok && mutating(method) && listed[rt.pattern] {
			continue
		}
		out = append(out, rt.pattern)
	}
	return out
}

func envSnap(t *testing.T, w *world, projectID uuid.UUID, name string) string {
	t.Helper()
	set, err := w.mem.GetEnvSet(context.Background(), projectID, name)
	if errors.Is(err, store.ErrNotFound) {
		return "missing"
	}
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(set.Keys)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func assertDelegatedDenied(t *testing.T, row store.AuditEntry, actor uuid.UUID, pattern string) {
	t.Helper()
	if row.Action != audit.ActionDelegatedDenied || row.Decision != audit.DecisionDenied || row.Via != audit.ViaMCP {
		t.Fatalf("audit action %s decision %s via %s", row.Action, row.Decision, row.Via)
	}
	if row.ErrorCode == nil || *row.ErrorCode != "forbidden" {
		t.Fatalf("error_code %#v", row.ErrorCode)
	}
	if row.ActorUserID == nil || *row.ActorUserID != actor {
		t.Fatalf("actor %#v", row.ActorUserID)
	}
	if row.ProjectID != nil || row.HostID != nil {
		t.Fatalf("project %#v host %#v", row.ProjectID, row.HostID)
	}
	var detail map[string]any
	if err := json.Unmarshal(row.Detail, &detail); err != nil {
		t.Fatal(err)
	}
	if detail["route"] != pattern || len(detail) != 1 {
		t.Fatalf("detail %#v", detail)
	}
}

func assertNoDelegatedDenied(t *testing.T, w *world) {
	t.Helper()
	if n := countAction(w.mem.AllAudits(), audit.ActionDelegatedDenied); n != 0 {
		t.Fatalf("delegated.denied rows %d", n)
	}
}

func assertOwnAudit(t *testing.T, w *world, action, decision string, projectID uuid.UUID) {
	t.Helper()
	var found *store.AuditEntry
	for _, row := range w.mem.AllAudits() {
		if row.Action != action {
			continue
		}
		if found != nil {
			t.Fatalf("more than one %s row", action)
		}
		cp := row
		found = &cp
	}
	if found == nil {
		t.Fatalf("no %s row", action)
	}
	if found.Decision != decision || found.Via != audit.ViaMCP {
		t.Fatalf("%s decision %s via %s", action, found.Decision, found.Via)
	}
	if found.ErrorCode != nil && decision != audit.DecisionDenied {
		t.Fatalf("%s error %#v", action, found.ErrorCode)
	}
	if decision == audit.DecisionDenied && (found.ErrorCode == nil || *found.ErrorCode != "forbidden") {
		t.Fatalf("%s error %#v", action, found.ErrorCode)
	}
	if found.ProjectID == nil || *found.ProjectID != projectID {
		t.Fatalf("%s project %#v", action, found.ProjectID)
	}
}

func countAction(rows []store.AuditEntry, action string) int {
	n := 0
	for _, row := range rows {
		if row.Action == action {
			n++
		}
	}
	return n
}

func projectNames(t *testing.T, w *world, userID uuid.UUID) string {
	t.Helper()
	items, err := w.mem.ListAllProjects(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(items))
	for i, item := range items {
		names[i] = item.Name
	}
	sort.Strings(names)
	return strings.Join(names, ",")
}

func projectRow(t *testing.T, w *world, id uuid.UUID) string {
	t.Helper()
	p, err := w.mem.GetProject(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%s deleted=%v", p.Name, p.DeletedAt != nil)
}

func memberRole(t *testing.T, w *world, projectID, userID uuid.UUID) string {
	t.Helper()
	role, err := w.mem.Role(context.Background(), projectID, userID)
	if errors.Is(err, store.ErrNotFound) {
		return "absent"
	}
	if err != nil {
		t.Fatal(err)
	}
	return role
}

func joinState(t *testing.T, w *world, projectID uuid.UUID) string {
	t.Helper()
	p, err := w.mem.GetProject(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	items, _, err := w.mem.ListJoinTokens(context.Background(), p.OrgID, nil, 50, nil)
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID.String() < items[j].ID.String() })
	parts := make([]string, len(items))
	for i, item := range items {
		parts[i] = fmt.Sprintf("%s revoked=%v", item.ID, item.RevokedAt != nil)
	}
	return strings.Join(parts, ",")
}

func inviteState(t *testing.T, w *world, projectID uuid.UUID) string {
	t.Helper()
	items, _, err := w.mem.ListInvites(context.Background(), projectID, 50, nil)
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID.String() < items[j].ID.String() })
	parts := make([]string, len(items))
	for i, item := range items {
		parts[i] = fmt.Sprintf("%s revoked=%v uses=%d", item.ID, item.RevokedAt != nil, item.Uses)
	}
	return strings.Join(parts, ",")
}

func credState(t *testing.T, w *world, sc scene) string {
	t.Helper()
	cred, host, err := w.mem.LookupCredential(context.Background(), secret.Hash(sc.credPlain))
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("cred=%v host=%v", cred.RevokedAt != nil, host.RevokedAt != nil)
}

func accessState(t *testing.T, w *world, hostID uuid.UUID) string {
	t.Helper()
	items, err := w.mem.ListHostAccess(context.Background(), hostID)
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ProjectID.String() < items[j].ProjectID.String() })
	parts := make([]string, len(items))
	for i, item := range items {
		parts[i] = item.ProjectID.String() + "=" + item.Level
	}
	return strings.Join(parts, ",")
}

func displayName(t *testing.T, w *world, id uuid.UUID) string {
	t.Helper()
	svc, err := w.mem.GetService(context.Background(), id, w.now)
	if err != nil {
		t.Fatal(err)
	}
	if svc.DisplayName == nil {
		return ""
	}
	return *svc.DisplayName
}

// orgState is the org's name, members and roles, and whether it is live.
func orgState(t *testing.T, w *world, userID, orgID uuid.UUID) string {
	t.Helper()
	org, err := w.mem.GetOrg(context.Background(), orgID)
	if err != nil {
		return "gone"
	}
	members, _, err := w.mem.ListOrgMembers(context.Background(), orgID, 50, nil)
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(members, func(i, j int) bool { return members[i].UserID.String() < members[j].UserID.String() })
	parts := []string{org.Name}
	if org.Handle != nil {
		parts = append(parts, "handle="+*org.Handle)
	}
	for _, m := range members {
		parts = append(parts, m.UserID.String()+"="+m.Role)
	}
	orgs, _ := w.mem.ListUserOrgs(context.Background(), userID)
	return strings.Join(parts, ",") + " orgs=" + strconv.Itoa(len(orgs))
}

// fileSnap is the project's file list (names, flags and sizes).
func fileSnap(t *testing.T, w *world, projectID uuid.UUID) string {
	t.Helper()
	items, err := w.mem.ListProjectFiles(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(items)
	return string(raw)
}

// hostFileSnap is the host's saved versions and applies (api-v1 v1.44).
func hostFileSnap(t *testing.T, w *world, hostID uuid.UUID) string {
	t.Helper()
	states, err := w.mem.HostFileStates(context.Background(), hostID)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprint(len(states))
}
