package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/passkey/passkeytest"
	"github.com/more-than-code/bot-control-plane/api/internal/schedule"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// The walk of docs/spec-protected-projects.md, "Acceptance": every route that
// is not a read is guarded, with a case below that proves it, or is named
// here with the reason why it is not. A new route fails until someone decides.

const (
	whyPublic    = "no signed-in person: it changes no project"
	whySignIn    = "signs a person in or out of their own account; a session alone changes nothing protected"
	whyAccount   = "the caller's own account"
	whyPrompt    = "asks for its own single-use passkey prompt when the account has a passkey (D13, D14)"
	whyReport    = "a report about Deploybot itself: it changes no project, organization or host (docs/spec-support-agent.md)"
	whyVisitors  = "the server owner's visitors' chats (docs/spec-visitor-questions.md); no project"
	whyRead      = "a read that uses POST"
	whyExtra     = "an extra backup or a test of one: it adds and never changes (spec, What is guarded)"
	whyProposal  = "a proposal: it changes nothing until the person approves it, and that asks (D8)"
	whyDecline   = "declines a proposal: nothing changes"
	whyOwnCheck  = "asks for the passkey check itself, and on a protected project of everyone (deleteChecked)"
	whyGone      = "a removed route: it answers 410"
	whyCloses    = "it only takes rights away, and the lock stays"
	whyNew       = "it makes something new and empty, which is not protected"
	whyAssistant = "the person's own chat with the support agent, which changes no project"
	whyOrg       = "the organization's own name: it changes no project"
)

// unguardedRoutes is every changing route without the guard, and why.
var unguardedRoutes = map[string]string{
	"POST /hooks/github/agent-release":                        whyPublic,
	"POST /oauth/register":                                    whyPublic,
	"POST /oauth/token":                                       whyPublic,
	"POST /oauth/revoke":                                      whyPublic,
	"POST /v1/auth/google/callback":                           whyPublic,
	"POST /v1/auth/device/code":                               whyPublic,
	"POST /v1/auth/device/token":                              whyPublic,
	"POST /v1/auth/signout":                                   whySignIn,
	"POST /v1/oauth/requests/{id}/approve":                    "connects an agent, which can only read a protected project until it is unlocked (Q2)",
	"POST /v1/oauth/requests/{id}/deny":                       whyAccount,
	"POST /v1/auth/device/{user_code}/approve":                "connects a CLI, which can only read a protected project until it is unlocked (Q2)",
	"POST /v1/auth/device/{user_code}/deny":                   whyAccount,
	"POST /v1/server-settings/challenge":                      "keeps its own fresh prompt (D12)",
	"POST /v1/server-settings/read":                           "keeps its own fresh prompt (D12)",
	"POST /v1/server-settings/save":                           "the server's own settings, with their own fresh prompt (docs/spec-server-keys-in-console.md D8)",
	"POST /v1/server-settings/recovery-key":                   "the server's own recovery key, with its own fresh prompt (docs/spec-keys-in-kms.md)",
	"POST /v1/server-settings/clear":                          "the server's own settings, with their own fresh prompt (docs/spec-server-keys-in-console.md D8)",
	"POST /v1/reports":                                        whyReport,
	"POST /v1/reports/{id}/additions":                         whyReport,
	"POST /v1/assistant/chats/{id}/turns":                     whyAssistant,
	"POST /v1/assistant/turns/{id}/stop":                      whyAssistant,
	"DELETE /v1/assistant/chats/{id}":                         whyAssistant,
	"POST /v1/assistant/actions/{id}/cancel":                  "takes back a card of the person's own chat; nothing was changed",
	"DELETE /v1/reports/{id}":                                 whyReport,
	"POST /v1/feedback-connection/connect":                    "the server's own connection for reports, with its own fresh prompt (docs/spec-support-agent.md)",
	"DELETE /v1/feedback-connection":                          "the server's own connection for reports, with its own fresh prompt (docs/spec-support-agent.md)",
	"POST /v1/visitor-chats":                                  "a visitor's ended chat from the demo server, with its own key; no project",
	"POST /v1/visitor-chats/spending":                         "what the visitors' chats spent, from the demo server with its own key; no project",
	"POST /v1/visitor-chats/search":                           whyRead,
	"DELETE /v1/visitor-chats/{id}":                           whyVisitors,
	"DELETE /v1/visitor-chats":                                whyVisitors,
	"POST /v1/visitor-chats/key":                              whyVisitors,
	"DELETE /v1/visitor-chats/key":                            whyVisitors,
	"POST /v1/me/notifications/read":                          whyAccount,
	"PUT /v1/me/language":                                     whyAccount,
	"PUT /v1/me/profile":                                      whyAccount,
	"PUT /v1/me/avatar":                                       whyAccount,
	"DELETE /v1/me/avatar":                                    whyAccount,
	"PUT /v1/me/problem-emails":                               whyAccount,
	"POST /v1/me/passkeys/register/begin":                     whyPrompt,
	"POST /v1/me/passkeys/register/finish":                    whyPrompt,
	"DELETE /v1/me/passkeys/{id}":                             whyPrompt,
	"POST /v1/me/passkey-prompt":                              whyPrompt,
	"POST /v1/me/sign-in-methods/{provider}":                  whyPrompt,
	"DELETE /v1/me/sign-in-methods/{provider}":                whyPrompt,
	"POST /v1/me/sign-in-methods/email":                       whyPrompt,
	"POST /v1/me/sign-in-methods/email/inspect":               whyRead,
	"POST /v1/me/sign-in-methods/email/confirm":               "finishes a request that asked for the passkey, with a link only the new address got (docs/spec-second-sign-in-email.md D5)",
	"POST /v1/me/passkeys/removal":                            "waits 7 days for someone who can change a protected project, and tells its owners (D11)",
	"DELETE /v1/me/passkeys/removal":                          "keeps the lock",
	"POST /v1/me/passkey-check/begin":                         "the check itself",
	"POST /v1/me/passkey-check/finish":                        "the check itself",
	"POST /v1/me/sessions/signout-all":                        whyCloses,
	"DELETE /v1/me/grants/{id}":                               whyCloses,
	"POST /v1/enroll-requests/{user_code}/deny":               whyDecline,
	"POST /v1/requests/{request_id}/withdraw":                 whyDecline,
	"POST /v1/orgs":                                           whyNew,
	"PATCH /v1/orgs/{id}":                                     whyOrg,
	"PUT /v1/orgs/{id}/handle":                                whyOrg,
	"DELETE /v1/orgs/{id}":                                    whyOwnCheck,
	"POST /v1/orgs/{id}/projects":                             whyNew,
	"DELETE /v1/orgs/{id}/join-tokens/{token_id}":             whyCloses,
	"POST /v1/orgs/{id}/domains":                              whyNew,
	"POST /v1/orgs/{id}/domains/{domain_id}/verify":           "checks the domain's DNS record: it gives no project an address",
	"POST /v1/projects":                                       whyNew,
	"DELETE /v1/projects/{id}":                                whyOwnCheck,
	"POST /v1/projects/{id}/protection/challenge":             "asks for its own single-use passkey prompt (D13)",
	"PUT /v1/projects/{id}/protection":                        "asks for its own single-use passkey prompt (D13)",
	"POST /v1/projects/{id}/unlock-requests":                  whyProposal,
	"DELETE /v1/projects/{id}/unlock":                         whyCloses,
	"POST /v1/unlock-requests/{request_id}/challenge":         "asks for its own single-use passkey prompt (D13)",
	"POST /v1/unlock-requests/{request_id}/approve":           "asks for its own single-use passkey prompt (D13)",
	"POST /v1/unlock-requests/{request_id}/decline":           whyDecline,
	"POST /v1/projects/{id}/databases/{name}/sql":             "a read and a try change nothing; a change asks for its own single-use passkey prompt, which is the same lock",
	"POST /v1/projects/{id}/sql-requests":                     whyProposal,
	"POST /v1/sql-requests/{request_id}/try":                  "it is rolled back: it changes nothing",
	"POST /v1/sql-requests/{request_id}/challenge":            "asks for its own single-use passkey prompt",
	"POST /v1/sql-requests/{request_id}/approve":              "asks for its own single-use passkey prompt; it opens reading, or runs the statements the person was shown",
	"POST /v1/sql-requests/{request_id}/decline":              whyDecline,
	"POST /v1/sql-requests/{request_id}/end":                  whyCloses,
	"PUT /v1/orgs/{id}/relay":                                 "asks for the passkey check itself; it opens nothing, the relay goes by its own file (docs/spec-ssh-relay.md)",
	"DELETE /v1/orgs/{id}/relay":                              whyCloses,
	"POST /v1/orgs/{id}/relay/left-hosts/done":                "clears a reminder; it changes no access",
	"POST /v1/hosts/{id}/ssh-access/off":                      whyCloses,
	"POST /v1/hosts/{id}/ssh-access/on/terms":                 "makes the terms the person approves with a passkey; it changes nothing",
	"POST /v1/hosts/{id}/ssh-access/on":                       "carries a passkey answer for this one host, which the relay checks itself (docs/spec-ssh-turn-on.md)",
	"POST /v1/hosts/{id}/session-requests":                    whyProposal,
	"POST /v1/hosts/{id}/terminals":                           "a request of the person, who approves it with a passkey on the approval page (docs/spec-ssh-terminal.md)",
	"POST /v1/host-sessions/{id}/terms":                       "makes the terms the person approves with a passkey; it opens nothing",
	"POST /v1/host-sessions/{id}/approve":                     "carries a passkey answer for this one session, which the relay checks itself (docs/spec-ssh-relay.md)",
	"POST /v1/host-sessions/{id}/decline":                     whyDecline,
	"POST /v1/host-sessions/{id}/end":                         whyCloses,
	"POST /v1/host-sessions/{id}/commands":                    "runs only in a session that a passkey approved for this host (docs/spec-ssh-relay.md)",
	"POST /v1/hosts/{id}/command-requests":                    whyProposal,
	"POST /v1/host-commands/{id}/terms":                       "makes the terms the person approves with a passkey; it runs nothing",
	"POST /v1/host-commands/{id}/approve":                     "carries a passkey answer for this one command, which the relay and the server itself check (docs/spec-ssh-own-server.md)",
	"POST /v1/host-commands/{id}/decline":                     whyDecline,
	"POST /v1/host-commands/{id}/send":                        "gives the agent one output, with a passkey prompt for it; it changes nothing",
	"POST /v1/host-commands/{id}/delete":                      "forgets one output; it changes nothing",
	"PUT /v1/sql-jobs/current":                                "the container of a run, with its one-time token",
	"POST /v1/invites/lookup":                                 whyRead,
	"POST /v1/projects/{id}/catalog/parse":                    whyRead,
	"POST /v1/projects/{id}/catalog/readiness":                whyRead,
	"POST /v1/projects/{id}/catalog/{name}/logs":              whyRead,
	"POST /v1/projects/{id}/catalog/{name}/status":            whyRead,
	"POST /v1/hosts/{id}/snapshot":                            whyRead,
	"POST /v1/hosts/{id}/edge/logs":                           whyRead,
	"POST /v1/hosts/{id}/docker-usage":                        whyRead,
	"POST /v1/hosts/{id}/check":                               whyRead,
	"POST /v1/services/{id}/probe":                            whyRead,
	"POST /v1/projects/{id}/env-sets/{set}/value-requests":    whyProposal,
	"POST /v1/projects/{id}/catalog/{name}/value-requests":    whyProposal,
	"POST /v1/projects/{id}/env-sets/{set}/copy-requests":     whyProposal,
	"POST /v1/projects/{id}/database-requests":                whyProposal,
	"POST /v1/projects/{id}/registries/github/requests":       whyProposal,
	"POST /v1/projects/{id}/volume-copy-requests":             whyProposal,
	"POST /v1/volume-copy-requests/{request_id}/decline":      whyDecline,
	"POST /v1/volume-copy-jobs/current":                       "a container of an approved copy, with the token of its side",
	"POST /v1/projects/{id}/file-requests":                    whyProposal,
	"POST /v1/orgs/{id}/setup-requests":                       whyProposal,
	"POST /v1/orgs/{id}/removal-requests":                     whyProposal,
	"POST /v1/orgs/{id}/host-approval-requests":               whyProposal,
	"POST /v1/value-requests/{request_id}/decline":            whyDecline,
	"POST /v1/copy-requests/{request_id}/decline":             whyDecline,
	"POST /v1/database-requests/{request_id}/decline":         whyDecline,
	"POST /v1/registry-connect-requests/{request_id}/decline": whyDecline,
	"POST /v1/setup-requests/{request_id}/decline":            whyDecline,
	"POST /v1/removal-requests/{request_id}/decline":          whyDecline,
	"POST /v1/host-approval-requests/{request_id}/decline":    whyDecline,
	"POST /v1/file-requests/{request_id}/decline":             whyDecline,
	"POST /v1/copy-requests/{request_id}/approve":             whyOwnCheck,
	"PUT /v1/orgs/{id}/backup-storage":                        whyOwnCheck,
	"DELETE /v1/orgs/{id}/backup-storage":                     whyOwnCheck,
	"POST /v1/orgs/{id}/backup-storage/recovery-key":          whyOwnCheck,
	"POST /v1/projects/{id}/databases/{name}/backup":          whyExtra,
	"POST /v1/projects/{id}/databases/{name}/test":            whyExtra,
	"PUT /v1/hosts/{id}/shares/{project_id}":                  whyGone,
	"DELETE /v1/hosts/{id}/shares/{project_id}":               whyGone,
	"POST /v1/hosts/{id}/catalog-approvals":                   whyGone,
	"DELETE /v1/hosts/{id}/catalog-approvals/{entry_id}":      whyGone,
	// console.go, the console's own origin.
	"POST /auth/signin":          whySignIn,
	"POST /auth/signin/password": whySignIn,
	"POST /auth/signout":         whySignIn,
	"POST /auth/register":        whySignIn,
	"POST /auth/verify":          whySignIn,
	"POST /auth/verify/inspect":  whySignIn,
	"POST /auth/verify/resend":   whySignIn,
	"POST /auth/forgot":          "a new password by email while signed out: it signs in, and changes nothing protected without the passkey",
	"POST /auth/reset":           "a new password by email while signed out: it signs in, and changes nothing protected without the passkey",
	"POST /auth/reset/inspect":   whySignIn,
}

// guardCase is one call to a guarded route.
type guardCase struct {
	pattern, path, body string
	// as is who calls; the owner when nil, and then a viewer is tried too.
	as func(*guardWorld) store.User
	// open is the status with a passkey check, past the guard.
	open int
	// agent is the status inside an unlock, where it is not open.
	agent int
	// noAgent is the code the handler refuses every agent with.
	noAgent string
}

// guardWorld is a protected project with something in every guarded place.
type guardWorld struct {
	*pkWorld
	sc                          scene
	owner, admin, viewer, extra store.User
	other                       store.Project
	keys                        map[uuid.UUID]*passkeytest.Authenticator
	domain                      uuid.UUID
	invite                      uuid.UUID
	inviteToken                 string
	value, file, database       string
	volumeCopy                  string
	setup, removal              string
	enroll, github              string
	approval                    string
	read                        int // emails already returned by sent
}

func newGuardWorld(t *testing.T) *guardWorld {
	t.Helper()
	pw := newPKWorld(t)
	w, ctx := pw.world, context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	g := &guardWorld{pkWorld: pw, keys: map[uuid.UUID]*passkeytest.Authenticator{}}
	g.owner, g.admin, g.viewer, g.extra = w.user("owner@ex.com", "Owner"), w.user("a@ex.com", "A"), w.user("v@ex.com", "V"), w.user("e@ex.com", "E")
	g.sc = w.scene(g.owner, g.admin, g.viewer, w.user("s@ex.com", "S"), g.extra)
	wireGitHub(w, newFakeGitHub(t))
	w.srv.ConsoleOrigin = testConsoleOrigin
	w.srv.EnrollApproval = true
	pid, org := g.sc.project.ID, g.sc.project.OrgID
	tok, project := w.token(g.owner.ID), pid.String()
	var err error
	g.other, err = seedProject(ctx, w.mem, org, g.owner.ID, "Other", "other", w.now)
	must(err)
	_, err = seedOrgMember(ctx, w.mem, org, g.admin.ID, store.OrgRoleMember, g.owner.ID, w.now)
	must(err)
	w.mem.SetServiceProject(g.sc.svc.ID, pid)
	setPrograms(t, w, g.sc.host.ID, &store.HostPrograms{
		Enabled: true, RunAs: []string{"joe"}, PolicyHash: "abc", Images: true, Docker: true, Secrets: true, Files: true, ImageCleanup: new(true),
		Edge: &store.HostEdgePolicy{Enabled: true, Image: "caddy"}, HostFiles: []store.HostFile{{Name: "dd-policy", Path: "/etc/dd/policy.toml"}},
	})
	putKey(t, w, tok, project, "svc", "TOKEN", "a-value", nil)
	putKey(t, w, tok, project, "spare", "A", "1", nil)
	genKey(t, w, tok, project, "svc", "MADE", `{"kind":"hex"}`)
	createImage(t, w, tok, pid, "web", `{"kind":"service","image":"nginx","secret_env":{"KEY":{"generate":{"kind":"hex"}}}}`)
	createProgram(t, w, tok, pid, "job", "pnpm", false)
	putRegistry(t, w, tok, project, "registry.example.com", "u", "p")
	putFile(t, w, tok, project, "conf", "x", nil)
	db := store.Database{
		ID: uuid.New(), ProjectID: pid, Name: "shop",
		DatabaseSettings: store.DatabaseSettings{HostID: g.sc.host.ID, URLSet: "svc", URLKey: "TOKEN", Network: store.DatabaseNetworkHost,
			Schemas: []string{"public"}, Schedule: schedule.Rule{Every: schedule.Off}, KeepHourlyDays: 1, KeepDailyDays: 1, Test: store.TestOff},
		CreatedBy: g.owner.ID, UpdatedBy: g.owner.ID, CreatedAt: w.now, UpdatedAt: w.now,
	}
	_, _, err = w.mem.PutDatabase(ctx, db)
	must(err)
	d, err := w.mem.CreateOrgDomain(ctx, org, "example.com", strings.Repeat("t", 43), g.owner.ID, w.now)
	must(err)
	_, err = w.mem.MarkDomainVerified(ctx, org, d.ID, w.now)
	must(err)
	_, err = w.mem.PutDomainAssignments(ctx, org, d.ID, []store.DomainAssignment{{ProjectID: pid, Pattern: "@"}})
	must(err)
	g.domain = d.ID

	_, err = w.mem.SetProjectProtected(ctx, pid, true, w.now)
	must(err)

	// Made after the switch, which revokes the ones before it.
	plain, hash, _ := secret.NewToken()
	inv, err := w.mem.CreateInvite(ctx, pid, hash, "viewer", g.owner.ID, w.now.Add(time.Hour), w.now, 1)
	must(err)
	g.invite, g.inviteToken = inv.ID, plain
	_, hash, _ = secret.NewToken()
	g.sc.join, err = w.mem.CreateJoinToken(ctx, org, hash, nil, &store.TokenGrant{ProjectID: pid, Level: "deploy"}, g.owner.ID, w.now.Add(time.Hour), w.now)
	must(err)
	meta := store.RequestMeta{UserID: g.owner.ID, ProjectID: pid, CreatedAt: w.now, ExpiresAt: w.now.Add(time.Hour)}
	g.value, hash, _ = secret.NewToken()
	must(w.mem.CreateValueRequest(ctx, hash, store.ValueRequest{RequestMeta: meta, Set: "svc", Key: "NEW"}))
	g.file, hash, _ = secret.NewToken()
	must(w.mem.CreateFileRequest(ctx, hash, store.FileRequest{RequestMeta: meta, Name: "new.conf"}))
	g.database, hash, _ = secret.NewToken()
	must(w.mem.CreateDatabaseRequest(ctx, hash, store.DatabaseRequest{RequestMeta: meta, Kind: store.DatabaseRequestSetup, Name: "shop", Settings: db.DatabaseSettings}))
	g.volumeCopy, hash, _ = secret.NewToken()
	must(w.mem.CreateVolumeCopyRequest(ctx, hash, store.VolumeCopyRequest{RequestMeta: meta, VolumeCopyAsk: store.VolumeCopyAsk{
		Entry: "web", Volume: "data", ToVolume: "data", FromHostID: g.sc.host.ID, ToHostID: uuid.New(), Mode: store.VolumeCopyRehearsal}}))
	g.setup, hash, _ = secret.NewToken()
	must(w.mem.CreateSetupRequest(ctx, hash, store.SetupRequest{
		RequestMeta: store.RequestMeta{UserID: g.owner.ID, CreatedAt: w.now, ExpiresAt: w.now.Add(time.Hour)},
		OrgID:       org, HostID: idPtr(g.sc.host.ID), Projects: []store.SetupProject{{ID: pid, Name: "Proj", Slug: "proj"}},
		Steps: []store.SetupStep{{Step: store.StepHostAccess, State: store.StepProposed, Level: "metrics"}},
	}))
	g.removal, hash, _ = secret.NewToken()
	must(w.mem.CreateRemovalRequest(ctx, hash, store.RemovalRequest{
		RequestMeta: store.RequestMeta{UserID: g.owner.ID, CreatedAt: w.now, ExpiresAt: w.now.Add(time.Hour)},
		OrgID:       org, Items: []store.RemovalItem{{Kind: store.RemovalHost, ID: g.sc.host.ID, Name: g.sc.host.Name, State: store.RemovalProposed}},
	}))
	_, hash, _ = secret.NewToken()
	g.enroll = "BCDF-GHJK"
	_, _, err = w.mem.OpenEnrollRequest(ctx, store.EnrollRequest{ID: uuid.New(), Hash: hash, UserCode: g.enroll, Hostname: "pi0",
		OS: "linux", Arch: "arm64", AgentVersion: "0.2.22", RemoteAddr: "192.0.2.1", CreatedAt: w.now, ExpiresAt: w.now.Add(time.Hour)})
	must(err)
	_, hash, _ = secret.NewToken()
	waiting, _, err := w.mem.OpenEnrollRequest(ctx, store.EnrollRequest{ID: uuid.New(), Hash: hash, UserCode: "CDFG-HJKL", Hostname: "pi1",
		OS: "linux", Arch: "arm64", AgentVersion: "0.2.22", RemoteAddr: "192.0.2.2", CreatedAt: w.now, ExpiresAt: w.now.Add(time.Hour)})
	must(err)
	g.approval, hash, _ = secret.NewToken()
	_, err = w.mem.CreateHostApproval(ctx, hash, store.HostApprovalRequest{
		RequestMeta: store.RequestMeta{UserID: g.owner.ID, CreatedAt: w.now, ExpiresAt: w.now.Add(time.Hour)},
		OrgID:       org, Items: []store.HostApprovalItem{{Code: waiting.UserCode, EnrollID: waiting.ID, State: store.HostApprovalWaiting}},
	})
	must(err)
	g.github, _, err = w.srv.GitHubStates.Put(g.owner.ID, pid, w.now)
	must(err)
	return g
}

// passkey is the user's authenticator; the first call registers it on tok.
func (g *guardWorld) passkey(t *testing.T, user uuid.UUID, tok string) *passkeytest.Authenticator {
	t.Helper()
	if g.keys[user] == nil {
		g.keys[user] = passkeytest.New(testConsoleOrigin)
		addPasskey(t, g.world, tok, g.keys[user], "Phone")
	}
	return g.keys[user]
}

// checked is a console session of the user with a fresh passkey check.
func (g *guardWorld) checked(t *testing.T, user uuid.UUID) string {
	t.Helper()
	tok := g.token(user)
	if g.keys[user] == nil {
		g.passkey(t, user, tok)
		return tok
	}
	status, env := passkeyCheck(t, g.world, tok, g.keys[user])
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	return tok
}

// connect is a delegated session of a new agent connection of the user.
func (w *world) connect(t *testing.T, user uuid.UUID, name string, at time.Time) (string, uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	id := name + "-" + uuid.NewString()
	if err := w.mem.PutOAuthClient(ctx, store.OAuthClient{ID: id, Name: name, RedirectURIs: []string{"http://127.0.0.1/cb"}, Kind: "dynamic", CreatedAt: at}); err != nil {
		t.Fatal(err)
	}
	if err := w.mem.InsertOAuthRequest(ctx, store.OAuthRequest{ID: "req-" + id, ClientID: id, RedirectURI: "http://127.0.0.1/cb", Resource: "r", CreatedAt: at, ExpiresAt: at.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	_, code, _ := secret.NewToken()
	grant, err := w.mem.ApproveOAuth(ctx, store.ApproveCode{RequestID: "req-" + id, UserID: user, At: at, CodeHash: code, CodeExpires: at.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	plain, hash, _ := secret.NewToken()
	if _, err := w.mem.CreateBoundSession(ctx, store.BoundSession{UserID: user, TokenHash: hash, Kind: store.KindDelegated,
		ExpiresAt: at.Add(30 * 24 * time.Hour), At: at, GrantID: &grant.ID, ClientID: id}); err != nil {
		t.Fatal(err)
	}
	return plain, grant.ID
}

// unlock opens the project for the connection, as an approval does.
func (g *guardWorld) unlock(t *testing.T, project uuid.UUID, user, grant uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	_, hash, _ := secret.NewToken()
	if err := g.mem.CreateUnlockRequest(ctx, hash, store.UnlockRequest{
		RequestMeta: store.RequestMeta{UserID: user, ProjectID: project, Reason: "test", CreatedAt: g.at, ExpiresAt: g.at.Add(store.UnlockRequestTTL)},
		GrantID:     grant,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.mem.ApproveUnlockRequest(ctx, hash, user, g.at); err != nil {
		t.Fatal(err)
	}
}

// stored is everything in the store but the trail, the sessions and the
// connections' last use, to prove that a refusal changed nothing.
func stored(m *memstore.Mem) string {
	skip := []string{"mu", "audits", "nextAudit", "sessions", "sessionByHash", "oauthGrants", "oauthClients"}
	v := reflect.ValueOf(m).Elem()
	var b strings.Builder
	for i := range v.NumField() {
		if name := v.Type().Field(i).Name; !slices.Contains(skip, name) {
			fmt.Fprintf(&b, "%s=%+v\n", name, v.Field(i))
		}
	}
	return b.String()
}

func (g *guardWorld) fill(s string) string {
	return strings.NewReplacer(
		"{P}", "/v1/projects/"+g.sc.project.ID.String(), "{H}", "/v1/hosts/"+g.sc.host.ID.String(), "{O}", "/v1/orgs/"+g.sc.project.OrgID.String(),
		"{project}", g.sc.project.ID.String(), "{host}", g.sc.host.ID.String(), "{org}", g.sc.project.OrgID.String(),
		"{other}", g.other.ID.String(), "{svc}", g.sc.svc.ID.String(), "{join}", g.sc.join.ID.String(),
		"{admin}", g.admin.ID.String(), "{viewer}", g.viewer.ID.String(), "{spare}", g.sc.spare.ID.String(), "{domain}", g.domain.String(),
		"{invite}", g.invite.String(), "{inviteToken}", g.inviteToken, "{value}", g.value, "{file}", g.file, "{database}", g.database, "{copy}", g.volumeCopy,
		"{setup}", g.setup, "{removal}", g.removal, "{enroll}", g.enroll, "{github}", g.github, "{approval}", g.approval,
	).Replace(s)
}

func (g *guardWorld) run(t *testing.T, tok string, c guardCase) (int, envelope, string) {
	t.Helper()
	method, _, _ := strings.Cut(c.pattern, " ")
	return pkCall(t, g.world, tok, method, g.fill(c.path), g.fill(c.body))
}

var guardCases = []guardCase{
	// The project.
	{pattern: "PATCH /v1/projects/{id}", path: "{P}", body: `{"name":"Renamed"}`, open: 200},
	{pattern: "POST /v1/projects/{id}/members", path: "{P}/members", body: `{"email":"e@ex.com","role":"viewer"}`, open: 201},
	{pattern: "PATCH /v1/projects/{id}/members/{user_id}", path: "{P}/members/{viewer}", body: `{"role":"admin"}`, open: 200},
	{pattern: "DELETE /v1/projects/{id}/members/{user_id}", path: "{P}/members/{spare}", open: 200},
	{pattern: "PUT /v1/projects/{id}/visibility", path: "{P}/visibility", body: `{"visibility":"org_view"}`, open: 200},
	{pattern: "PUT /v1/projects/{id}/built-in", path: "{P}/built-in", body: `{"file_copy":false}`, open: 200},
	{pattern: "PUT /v1/projects/{id}/log-limit", path: "{P}/log-limit", body: `{"days":30,"hour":3,"tz":"UTC"}`, open: 200},
	{pattern: "POST /v1/projects/{id}/transfer-ownership", path: "{P}/transfer-ownership", body: `{"user_id":"{admin}"}`, open: 200},
	{pattern: "POST /v1/projects/{id}/join-tokens", path: "{P}/join-tokens", body: `{}`, open: 201},
	{pattern: "DELETE /v1/projects/{id}/join-tokens/{token_id}", path: "{P}/join-tokens/{join}", open: 200},
	{pattern: "POST /v1/projects/{id}/invites", path: "{P}/invites", body: `{"role":"viewer"}`, open: 201},
	{pattern: "DELETE /v1/projects/{id}/invites/{invite_id}", path: "{P}/invites/{invite}", open: 200},
	{pattern: "POST /v1/invites/accept", noAgent: "unauthorized", path: "/v1/invites/accept", body: `{"token":"{inviteToken}"}`, as: func(g *guardWorld) store.User { return g.extra }, open: 200},
	{pattern: "POST /v1/projects/{id}/catalog", path: "{P}/catalog", body: `{"name":"api","kind":"image","spec":{"kind":"service","image":"nginx"},"idempotency_key":"k1"}`, open: 201, agent: 202},
	{pattern: "PUT /v1/projects/{id}/catalog/{name}", path: "{P}/catalog/web", body: `{"kind":"image","spec":{"kind":"service","image":"nginx:1"},"idempotency_key":"k1"}`, open: 200, agent: 202},
	{pattern: "DELETE /v1/projects/{id}/catalog/{name}", path: "{P}/catalog/web", body: `{"idempotency_key":"k1"}`, open: 200, agent: 202},
	{pattern: "POST /v1/projects/{id}/catalog/{name}/clone", path: "{P}/catalog/web/clone", body: `{"name":"web2","idempotency_key":"k1"}`, open: 201, agent: 202},
	{pattern: "PUT /v1/projects/{id}/catalog/{name}/permissions", path: "{P}/catalog/job/permissions", body: `{"grants":[]}`, open: 200, agent: 403},
	{pattern: "POST /v1/projects/{id}/catalog/{name}/run", path: "{P}/catalog/job/run", body: `{"host_id":"{host}","idempotency_key":"k1"}`, open: 503},
	{pattern: "POST /v1/projects/{id}/catalog/{name}/stop", path: "{P}/catalog/job/stop", body: `{"host_id":"{host}","idempotency_key":"k1"}`, open: 503},
	{pattern: "POST /v1/projects/{id}/catalog/{name}/restart", path: "{P}/catalog/job/restart", body: `{"host_id":"{host}","idempotency_key":"k1"}`, open: 503},
	{pattern: "POST /v1/projects/{id}/catalog/{name}/deploy", path: "{P}/catalog/web/deploy", body: `{"host_id":"{host}","idempotency_key":"k1"}`, open: 503},
	{pattern: "POST /v1/projects/{id}/catalog/{name}/rollback", path: "{P}/catalog/web/rollback", body: `{"host_id":"{host}","idempotency_key":"k1","digest":"sha256:` + strings.Repeat("a", 64) + `"}`, open: 503},
	{pattern: "POST /v1/projects/{id}/catalog/{name}/remove", path: "{P}/catalog/web/remove", body: `{"host_id":"{host}","idempotency_key":"k1"}`, open: 503},
	{pattern: "POST /v1/projects/{id}/hosts/{host_id}/services/{entry}/remove", path: "{P}/hosts/{host}/services/old/remove", body: `{"idempotency_key":"k1"}`, open: 404},
	{pattern: "PUT /v1/projects/{id}/catalog/{name}/routes", path: "{P}/catalog/web/routes", body: `{"routes":[],"idempotency_key":"k1"}`, open: 202},
	{pattern: "POST /v1/projects/{id}/env-sets", path: "{P}/env-sets", body: `{"name":"fresh","keys":[{"key":"A","is_secret":true}],"idempotency_key":"k1"}`, open: 201, agent: 202},
	{pattern: "PUT /v1/projects/{id}/env-sets/{set}", path: "{P}/env-sets/svc", body: `{"dotenv":"A=1\n"}`, open: 200, agent: 403},
	{pattern: "PATCH /v1/projects/{id}/env-sets/{set}", path: "{P}/env-sets/svc", body: `{"add":[{"key":"B"}],"idempotency_key":"k1"}`, open: 202},
	{pattern: "DELETE /v1/projects/{id}/env-sets/{set}", path: "{P}/env-sets/spare", body: `{"idempotency_key":"k1"}`, open: 200, agent: 202},
	{pattern: "PUT /v1/projects/{id}/env-sets/{set}/keys/{key}", path: "{P}/env-sets/svc/keys/TOKEN", body: `{"value":"new"}`, open: 200},
	{pattern: "DELETE /v1/projects/{id}/env-sets/{set}/keys/{key}", path: "{P}/env-sets/svc/keys/TOKEN", open: 200},
	{pattern: "POST /v1/projects/{id}/env-sets/{set}/secret", path: "{P}/env-sets/svc/secret", body: `{"keys":["TOKEN"]}`, open: 200},
	{pattern: "POST /v1/projects/{id}/env-sets/{set}/keys/{key}/reveal", path: "{P}/env-sets/svc/keys/TOKEN/reveal", open: 200},
	{pattern: "POST /v1/projects/{id}/env-sets/{set}/keys/{key}/regenerate", path: "{P}/env-sets/svc/keys/MADE/regenerate", body: `{"generate":{"kind":"hex"}}`, open: 200},
	{pattern: "POST /v1/projects/{id}/catalog/{name}/private-keys/{key}/reveal", path: "{P}/catalog/web/private-keys/KEY/reveal", open: 200},
	{pattern: "POST /v1/projects/{id}/catalog/{name}/private-keys/{key}/regenerate", path: "{P}/catalog/web/private-keys/KEY/regenerate", body: `{"generate":{"kind":"hex"}}`, open: 200},
	{pattern: "POST /v1/value-requests/{request_id}/fill", path: "/v1/value-requests/{value}/fill", body: `{"value":"typed"}`, open: 200},
	{pattern: "PUT /v1/projects/{id}/databases/{name}", path: "{P}/databases/shop", body: `{}`, open: 400},
	{pattern: "DELETE /v1/projects/{id}/databases/{name}", path: "{P}/databases/shop", open: 200},
	{pattern: "POST /v1/database-requests/{request_id}/approve", path: "/v1/database-requests/{database}/approve", open: 200},
	// The project has no second host, so it goes no further than the guard.
	{pattern: "POST /v1/volume-copy-requests/{request_id}/approve", path: "/v1/volume-copy-requests/{copy}/approve", body: `{"stops":[]}`, open: 409},
	{pattern: "PUT /v1/projects/{id}/registries/{host}", path: "{P}/registries/registry.example.com", body: `{"username":"u","token":"q"}`, open: 200, agent: 403},
	{pattern: "DELETE /v1/projects/{id}/registries/{host}", path: "{P}/registries/registry.example.com", open: 200, agent: 403},
	{pattern: "POST /v1/projects/{id}/registries/github/start", path: "{P}/registries/github/start", open: 200},
	// The sign-in belongs to the person who started it.
	{pattern: "POST /v1/auth/github/callback", as: func(g *guardWorld) store.User { return g.owner }, path: "/v1/auth/github/callback", body: `{"code":"good-code","state":"{github}"}`, open: 200},
	{pattern: "DELETE /v1/projects/{id}/image-versions/{version_id}", path: "{P}/image-versions/1?image=ghcr.io/o/n",
		body: `{"digest":"sha256:` + strings.Repeat("a", 64) + `","confirm":"aaaaaaaaaaaa"}`, open: 503},
	{pattern: "PUT /v1/projects/{id}/files/{name}", path: "{P}/files/conf", body: `{"content":"y"}`, open: 200, noAgent: "forbidden"},
	{pattern: "DELETE /v1/projects/{id}/files/{name}", path: "{P}/files/conf", open: 200, noAgent: "forbidden"},
	{pattern: "POST /v1/file-requests/{request_id}/fill", path: "/v1/file-requests/{file}/fill", body: `{"content":"typed"}`, open: 200},
	{pattern: "PATCH /v1/services/{id}", path: "/v1/services/{svc}", body: `{"display_name":"Renamed"}`, open: 200},
	{pattern: "PUT /v1/services/{id}/health-checks", path: "/v1/services/{svc}/health-checks", body: `{"checks":[],"idempotency_key":"k1"}`, open: 200, agent: 202},
	// The hosts it runs on.
	{pattern: "PATCH /v1/hosts/{id}", path: "{H}", body: `{"name":"renamed"}`, open: 200},
	{pattern: "DELETE /v1/hosts/{id}/credential", path: "{H}/credential", open: 200},
	{pattern: "POST /v1/hosts/{id}/archive", path: "{H}/archive", open: 409},
	{pattern: "PUT /v1/hosts/{id}/access/{project_id}", path: "{H}/access/{other}", body: `{"level":"deploy"}`, open: 200},
	{pattern: "DELETE /v1/hosts/{id}/access/{project_id}", path: "{H}/access/{project}?reassign=org", open: 200},
	{pattern: "PUT /v1/hosts/{id}/edge", path: "{H}/edge", body: `{"enabled":true}`, open: 200},
	{pattern: "POST /v1/hosts/{id}/agent-upgrade", path: "{H}/agent-upgrade", body: `{"version":"0.0.1"}`, open: 400, agent: 400},
	{pattern: "PUT /v1/hosts/{id}/alert-settings", path: "{H}/alert-settings", body: `{"alerts_enabled":false}`, open: 200},
	{pattern: "POST /v1/hosts/{id}/cleanup/images", path: "{H}/cleanup/images", body: `{"ids":["sha256:` + strings.Repeat("a", 64) + `"]}`, open: 503},
	{pattern: "PUT /v1/orgs/{id}/hosts/{host_id}/files/{name}", path: "{O}/hosts/{host}/files/dd-policy", body: `{"content":"x"}`, open: 200},
	{pattern: "POST /v1/orgs/{id}/hosts/{host_id}/files/{name}/apply", path: "{O}/hosts/{host}/files/dd-policy/apply", body: `{"version":1}`, open: 503},
	{pattern: "POST /v1/orgs/{id}/hosts/{host_id}/policy", path: "{O}/hosts/{host}/policy", body: `{}`, open: 400},
	{pattern: "POST /v1/removal-requests/{request_id}/approve", path: "/v1/removal-requests/{removal}/approve", body: `{"items":["{host}"]}`, open: 200},
	{pattern: "POST /v1/setup-requests/{request_id}/approve", path: "/v1/setup-requests/{setup}/approve", body: `{"steps":["host_access"]}`, open: 200},
	{pattern: "POST /v1/enroll-requests/{user_code}/approve", path: "/v1/enroll-requests/{enroll}/approve",
		body: `{"org_id":"{org}","grants":[{"project_id":"{other}","level":"metrics"},{"project_id":"{project}","level":"deploy"}]}`, open: 200},
	{pattern: "POST /v1/host-approval-requests/{request_id}/approve", path: "/v1/host-approval-requests/{approval}/approve",
		body: `{"codes":["CDFG-HJKL"],"grants":[{"project_id":"{other}","level":"metrics"},{"project_id":"{project}","level":"deploy"}]}`, open: 200},
	// The organization around it.
	{pattern: "POST /v1/orgs/{id}/members", path: "{O}/members", body: `{"email":"e@ex.com","role":"member"}`, open: 201},
	{pattern: "PATCH /v1/orgs/{id}/members/{user_id}", path: "{O}/members/{admin}", body: `{"role":"admin"}`, open: 200},
	{pattern: "DELETE /v1/orgs/{id}/members/{user_id}", path: "{O}/members/{spare}", open: 200},
	{pattern: "POST /v1/orgs/{id}/convert", path: "{O}/convert", body: `{"handle":"proj-team"}`, open: 409},
	{pattern: "POST /v1/orgs/{id}/transfer-ownership", path: "{O}/transfer-ownership", body: `{"user_id":"{admin}"}`, open: 200},
	{pattern: "POST /v1/orgs/{id}/join-tokens", path: "{O}/join-tokens", body: `{"grant":{"project_id":"{project}","level":"deploy"}}`, open: 201},
	{pattern: "PUT /v1/orgs/{id}/domains/{domain_id}/assignments", path: "{O}/domains/{domain}/assignments", body: `{"assignments":[{"project_id":"{other}","pattern":"@"}]}`, open: 200},
	{pattern: "DELETE /v1/orgs/{id}/domains/{domain_id}", path: "{O}/domains/{domain}", body: `{"idempotency_key":"del-1"}`, open: 202},
}

// guardedElsewhere are guarded routes whose own test proves it.
var guardedElsewhere = map[string]string{
	"POST /v1/confirmations/{confirmation_id}": "TestProtectedConfirmations",
	"POST /v1/assistant/actions/{id}/confirm":  "TestAssistantChangesAProtectedProject",
}

var consoleRoute = regexp.MustCompile(`mux\.HandleFunc\("([A-Z]+ /[^"]*)"`)

func TestEveryChangingRouteIsGuardedOrNamed(t *testing.T) {
	src, err := os.ReadFile("console.go")
	if err != nil {
		t.Fatal(err)
	}
	patterns := Patterns()
	browser := (&Server{}).browserRoutes()
	if len(browser) < 13 {
		t.Fatalf("console.go: %d browser routes", len(browser))
	}
	for p := range browser {
		patterns = append(patterns, p)
	}
	// A route registered beside that table counts too.
	for _, m := range consoleRoute.FindAllStringSubmatch(string(src), -1) {
		patterns = append(patterns, m[1])
	}
	placed := map[string]int{}
	for p, why := range unguardedRoutes {
		if why == "" {
			t.Errorf("%s: no reason", p)
		}
		placed[p]++
	}
	for _, c := range guardCases {
		placed[c.pattern]++
	}
	for p := range guardedElsewhere {
		placed[p]++
	}
	for _, p := range patterns {
		if method, _, _ := strings.Cut(p, " "); !mutating(method) {
			continue
		}
		if placed[p] != 1 {
			t.Errorf("%s: placed %d times; guard it and add a case to guardCases, or name it in unguardedRoutes with the reason", p, placed[p])
		}
		delete(placed, p)
	}
	for p := range placed {
		t.Errorf("%s is not a changing route", p)
	}
}

func refusedByGuard(env envelope) bool {
	return env.Code == "step_up_required" || env.Code == "project_protected"
}

// TestGuardedRoutes: without a check nothing changes and the refusal is in
// the trail; a check of another session or older than 5 minutes does not
// count; the role comes first; with a check the change goes through.
func TestGuardedRoutes(t *testing.T) {
	policies := map[string]delegatedPolicy{}
	for _, rt := range contractRoutes() {
		policies[rt.pattern] = rt.delegated
	}
	for _, c := range guardCases {
		t.Run(c.pattern, func(t *testing.T) {
			t.Parallel()
			g := newGuardWorld(t)
			caller := g.owner
			if c.as != nil {
				caller = c.as(g)
			}
			tok := g.token(caller.ID)
			before := stored(g.mem)
			refused := func(tok, step, code, msg string) {
				t.Helper()
				before, rows := stored(g.mem), len(g.mem.AllAudits())
				status, env, raw := g.run(t, tok, c)
				if status != http.StatusForbidden || env.Code != code || env.Msg != msg {
					t.Fatalf("%s: %d %s", step, status, raw)
				}
				if stored(g.mem) != before {
					t.Fatalf("%s: a refused change changed something", step)
				}
				after := g.mem.AllAudits()[rows:]
				if len(after) != 1 || after[0].Decision != audit.DecisionDenied || after[0].ErrorCode == nil || *after[0].ErrorCode != code {
					t.Fatalf("%s: audit %+v", step, after)
				}
			}
			refused(tok, "no passkey", "step_up_required", errProtectedStepUp)
			if stored(g.mem) != before {
				t.Fatal("changed")
			}
			checked := g.checked(t, caller.ID)
			refused(tok, "another session's check", "step_up_required", errProtectedStepUp)
			g.advance(5*time.Minute + time.Second)
			refused(checked, "an old check", "step_up_required", errProtectedStepUp)

			// Someone without the role gets the answer of an unprotected project.
			if c.as == nil {
				if _, env, raw := g.run(t, g.token(g.viewer.ID), c); refusedByGuard(env) || env.Code == "ok" {
					t.Fatalf("viewer: %s", raw)
				}
			}

			agent, _ := g.connect(t, caller.ID, "claude", g.at)
			if policies[c.pattern] == delegatedDeny {
				if _, env, raw := g.run(t, agent, c); env.Code != "forbidden" {
					t.Fatalf("agent: %s", raw)
				}
			} else if c.noAgent != "" {
				if _, env, raw := g.run(t, agent, c); env.Code != c.noAgent {
					t.Fatalf("agent: %s", raw)
				}
			} else {
				refused(agent, "agent", "project_protected", errProjectProtected)
			}

			status, env, raw := g.run(t, g.checked(t, caller.ID), c)
			if status != c.open || refusedByGuard(env) {
				t.Fatalf("with a check: %d %s, want %d", status, raw, c.open)
			}
		})
	}
}

// TestGuardedRoutesForAgents: a route agents may call works inside an unlock
// of their own connection, and only there.
func TestGuardedRoutesForAgents(t *testing.T) {
	for _, rt := range contractRoutes() {
		i := slices.IndexFunc(guardCases, func(c guardCase) bool { return c.pattern == rt.pattern })
		if i < 0 || rt.delegated == delegatedDeny || guardCases[i].noAgent != "" {
			continue
		}
		c := guardCases[i]
		t.Run(c.pattern, func(t *testing.T) {
			t.Parallel()
			g := newGuardWorld(t)
			agent, grant := g.connect(t, g.owner.ID, "claude", g.at)
			second, _ := g.connect(t, g.owner.ID, "codex", g.at)
			g.unlock(t, g.sc.project.ID, g.owner.ID, grant)
			if _, env, raw := g.run(t, second, c); env.Code != "project_protected" {
				t.Fatalf("another connection: %s", raw)
			}
			g.advance(store.UnlockFor)
			if _, env, raw := g.run(t, agent, c); env.Code != "project_protected" {
				t.Fatalf("after the unlock: %s", raw)
			}
			g.unlock(t, g.sc.project.ID, g.owner.ID, grant)
			want := c.agent
			if want == 0 {
				want = c.open
			}
			if status, env, raw := g.run(t, agent, c); status != want || refusedByGuard(env) {
				t.Fatalf("inside the unlock: %d %s, want %d", status, raw, want)
			}
		})
	}
}

// decodePayload is the payload of an answer into v.
func decodePayload(t *testing.T, raw string, v any) {
	t.Helper()
	var body struct {
		Payload json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body.Payload, v); err != nil {
		t.Fatalf("%v in %s", err, raw)
	}
}
