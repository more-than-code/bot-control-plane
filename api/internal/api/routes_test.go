package api

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/more-than-code/bot-control-plane/api/internal/auth"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
)

func TestRouteTable(t *testing.T) {
	want := []string{
		"GET /health",
		"POST /hooks/github/agent-release",
		"GET /.well-known/oauth-authorization-server",
		"POST /oauth/register",
		"GET /oauth/authorize",
		"POST /oauth/token",
		"POST /oauth/revoke",
		"GET /v1/auth/google/start",
		"POST /v1/auth/google/callback",
		"POST /v1/auth/signout",
		"GET /v1/me",
		"GET /v1/users",
		"GET /v1/users/{id}/activity",
		"POST /v1/server-settings/challenge",
		"POST /v1/server-settings/read",
		"POST /v1/server-settings/save",
		"POST /v1/server-settings/clear",
		"POST /v1/server-settings/recovery-key",
		"POST /v1/assistant/chats/{id}/turns",
		"POST /v1/assistant/turns/{id}/stop",
		"GET /v1/assistant/chats",
		"GET /v1/assistant/chats/{id}",
		"DELETE /v1/assistant/chats/{id}",
		"POST /v1/assistant/actions/{id}/confirm",
		"POST /v1/assistant/actions/{id}/cancel",
		"POST /v1/reports",
		"GET /v1/reports",
		"POST /v1/reports/{id}/additions",
		"GET /v1/reports/{id}/pictures/{picture_id}",
		"DELETE /v1/reports/{id}",
		"GET /v1/feedback-connection",
		"POST /v1/feedback-connection/connect",
		"GET /v1/feedback-connection/callback",
		"DELETE /v1/feedback-connection",
		"GET /v1/feedback-connection/reports/{code}",
		"POST /v1/visitor-chats",
		"GET /v1/visitor-chats/open",
		"POST /v1/visitor-chats/spending",
		"POST /v1/visitor-chats/search",
		"DELETE /v1/visitor-chats/{id}",
		"DELETE /v1/visitor-chats",
		"GET /v1/visitor-chats/summaries",
		"GET /v1/visitor-chats/key",
		"POST /v1/visitor-chats/key",
		"DELETE /v1/visitor-chats/key",
		"GET /v1/oauth/requests/{id}",
		"POST /v1/oauth/requests/{id}/approve",
		"POST /v1/oauth/requests/{id}/deny",
		"GET /v1/me/requests",
		"POST /v1/requests/{request_id}/withdraw",
		"GET /v1/me/notifications",
		"POST /v1/me/notifications/read",
		"PUT /v1/me/problem-emails",
		"PUT /v1/me/language",
		"PUT /v1/me/profile",
		"PUT /v1/me/avatar",
		"DELETE /v1/me/avatar",
		"GET /v1/me/activity",
		"GET /v1/users/{id}/avatar",
		"GET /v1/me/passkeys",
		"POST /v1/me/passkeys/register/begin",
		"POST /v1/me/passkeys/register/finish",
		"POST /v1/me/passkeys/removal",
		"DELETE /v1/me/passkeys/removal",
		"DELETE /v1/me/passkeys/{id}",
		"POST /v1/me/passkey-prompt",
		"POST /v1/me/passkey-check/begin",
		"POST /v1/me/passkey-check/finish",
		"POST /v1/me/sessions/signout-all",
		"GET /v1/me/sign-in-methods",
		"POST /v1/me/sign-in-methods/{provider}",
		"DELETE /v1/me/sign-in-methods/{provider}",
		"POST /v1/me/sign-in-methods/email",
		"POST /v1/me/sign-in-methods/email/inspect",
		"POST /v1/me/sign-in-methods/email/confirm",
		"GET /v1/me/grants",
		"DELETE /v1/me/grants/{id}",
		"POST /v1/auth/device/code",
		"POST /v1/auth/device/token",
		"GET /v1/auth/device/{user_code}",
		"POST /v1/auth/device/{user_code}/approve",
		"POST /v1/auth/device/{user_code}/deny",
		"GET /v1/enroll-requests/{user_code}",
		"POST /v1/enroll-requests/{user_code}/approve",
		"POST /v1/enroll-requests/{user_code}/deny",
		"POST /v1/orgs",
		"GET /v1/orgs/{id}",
		"PATCH /v1/orgs/{id}",
		"PUT /v1/orgs/{id}/handle",
		"POST /v1/orgs/{id}/convert",
		"DELETE /v1/orgs/{id}",
		"GET /v1/orgs/{id}/members",
		"POST /v1/orgs/{id}/members",
		"PATCH /v1/orgs/{id}/members/{user_id}",
		"DELETE /v1/orgs/{id}/members/{user_id}",
		"POST /v1/orgs/{id}/transfer-ownership",
		"GET /v1/orgs/{id}/projects",
		"POST /v1/orgs/{id}/projects",
		"GET /v1/orgs/{id}/hosts",
		"POST /v1/orgs/{id}/join-tokens",
		"GET /v1/orgs/{id}/join-tokens",
		"DELETE /v1/orgs/{id}/join-tokens/{token_id}",
		"GET /v1/orgs/{id}/audit",
		"GET /v1/orgs/{id}/problems",
		"GET /v1/orgs/{id}/hosts/{host_id}/files",
		"GET /v1/orgs/{id}/hosts/{host_id}/files/{name}",
		"GET /v1/orgs/{id}/hosts/{host_id}/files/{name}/versions/{v}",
		"PUT /v1/orgs/{id}/hosts/{host_id}/files/{name}",
		"POST /v1/orgs/{id}/hosts/{host_id}/files/{name}/apply",
		"GET /v1/orgs/{id}/hosts/{host_id}/policy",
		"POST /v1/orgs/{id}/hosts/{host_id}/policy",
		"GET /v1/orgs/{id}/domains",
		"POST /v1/orgs/{id}/domains",
		"POST /v1/orgs/{id}/domains/{domain_id}/verify",
		"PUT /v1/orgs/{id}/domains/{domain_id}/assignments",
		"DELETE /v1/orgs/{id}/domains/{domain_id}",
		"POST /v1/projects",
		"GET /v1/projects",
		"GET /v1/projects/{id}",
		"PATCH /v1/projects/{id}",
		"DELETE /v1/projects/{id}",
		"PUT /v1/projects/{id}/visibility",
		"PUT /v1/projects/{id}/built-in",
		"GET /v1/projects/{id}/log-limit",
		"PUT /v1/projects/{id}/log-limit",
		"GET /v1/projects/{id}/member-candidates",
		"GET /v1/projects/{id}/members",
		"POST /v1/projects/{id}/protection/challenge",
		"PUT /v1/projects/{id}/protection",
		"POST /v1/projects/{id}/unlock-requests",
		"DELETE /v1/projects/{id}/unlock",
		"GET /v1/unlock-requests/{request_id}",
		"GET /v1/unlock-requests/{request_id}/page",
		"POST /v1/unlock-requests/{request_id}/challenge",
		"POST /v1/unlock-requests/{request_id}/approve",
		"POST /v1/unlock-requests/{request_id}/decline",
		"POST /v1/projects/{id}/members",
		"PATCH /v1/projects/{id}/members/{user_id}",
		"DELETE /v1/projects/{id}/members/{user_id}",
		"POST /v1/projects/{id}/transfer-ownership",
		"POST /v1/projects/{id}/join-tokens",
		"GET /v1/projects/{id}/join-tokens",
		"DELETE /v1/projects/{id}/join-tokens/{token_id}",
		"POST /v1/projects/{id}/invites",
		"GET /v1/projects/{id}/invites",
		"DELETE /v1/projects/{id}/invites/{invite_id}",
		"POST /v1/invites/lookup",
		"POST /v1/invites/accept",
		"POST /v1/projects/{id}/catalog/parse",
		"GET /v1/projects/{id}/catalog",
		"POST /v1/projects/{id}/catalog",
		"GET /v1/projects/{id}/catalog/{name}",
		"PUT /v1/projects/{id}/catalog/{name}",
		"DELETE /v1/projects/{id}/catalog/{name}",
		"POST /v1/projects/{id}/catalog/{name}/clone",
		"GET /v1/projects/{id}/catalog/{name}/permissions",
		"PUT /v1/projects/{id}/catalog/{name}/permissions",
		"POST /v1/projects/{id}/catalog/{name}/run",
		"POST /v1/projects/{id}/catalog/{name}/stop",
		"POST /v1/projects/{id}/catalog/{name}/restart",
		"POST /v1/projects/{id}/catalog/{name}/logs",
		"POST /v1/projects/{id}/catalog/{name}/status",
		"POST /v1/projects/{id}/catalog/{name}/deploy",
		"POST /v1/projects/{id}/catalog/{name}/rollback",
		"POST /v1/projects/{id}/catalog/{name}/remove",
		"POST /v1/projects/{id}/hosts/{host_id}/services/{entry}/remove",
		"GET /v1/projects/{id}/catalog/{name}/deploys",
		"GET /v1/projects/{id}/catalog/{name}/deploys/{deploy_id}",
		"GET /v1/projects/{id}/routes",
		"GET /v1/projects/{id}/catalog/{name}/routes",
		"PUT /v1/projects/{id}/catalog/{name}/routes",
		"GET /v1/projects/{id}/env-sets",
		"POST /v1/projects/{id}/env-sets",
		"GET /v1/projects/{id}/env-sets/{set}",
		"PUT /v1/projects/{id}/env-sets/{set}",
		"PATCH /v1/projects/{id}/env-sets/{set}",
		"DELETE /v1/projects/{id}/env-sets/{set}",
		"PUT /v1/projects/{id}/env-sets/{set}/keys/{key}",
		"DELETE /v1/projects/{id}/env-sets/{set}/keys/{key}",
		"POST /v1/projects/{id}/env-sets/{set}/secret",
		"POST /v1/projects/{id}/env-sets/{set}/keys/{key}/reveal",
		"POST /v1/projects/{id}/env-sets/{set}/keys/{key}/regenerate",
		"POST /v1/projects/{id}/env-sets/{set}/value-requests",
		"POST /v1/projects/{id}/catalog/{name}/value-requests",
		"POST /v1/projects/{id}/catalog/{name}/private-keys/{key}/reveal",
		"POST /v1/projects/{id}/catalog/{name}/private-keys/{key}/regenerate",
		"GET /v1/value-requests/{request_id}",
		"GET /v1/value-requests/{request_id}/fill",
		"POST /v1/value-requests/{request_id}/fill",
		"POST /v1/value-requests/{request_id}/decline",
		"POST /v1/projects/{id}/env-sets/{set}/copy-requests",
		"GET /v1/copy-requests/{request_id}",
		"GET /v1/copy-requests/{request_id}/page",
		"POST /v1/copy-requests/{request_id}/approve",
		"POST /v1/copy-requests/{request_id}/decline",
		"GET /v1/orgs/{id}/backup-storage",
		"PUT /v1/orgs/{id}/backup-storage",
		"DELETE /v1/orgs/{id}/backup-storage",
		"POST /v1/orgs/{id}/backup-storage/recovery-key",
		"GET /v1/projects/{id}/databases",
		"GET /v1/projects/{id}/databases/{name}",
		"PUT /v1/projects/{id}/databases/{name}",
		"DELETE /v1/projects/{id}/databases/{name}",
		"GET /v1/projects/{id}/databases/{name}/runs",
		"POST /v1/projects/{id}/databases/{name}/backup",
		"POST /v1/projects/{id}/databases/{name}/test",
		"POST /v1/projects/{id}/database-requests",
		"GET /v1/database-requests/{request_id}",
		"GET /v1/database-requests/{request_id}/page",
		"POST /v1/database-requests/{request_id}/approve",
		"POST /v1/database-requests/{request_id}/decline",
		"POST /v1/projects/{id}/volume-copy-requests",
		"GET /v1/volume-copy-requests/{request_id}",
		"GET /v1/volume-copy-requests/{request_id}/page",
		"POST /v1/volume-copy-requests/{request_id}/approve",
		"POST /v1/volume-copy-requests/{request_id}/decline",
		"POST /v1/volume-copy-jobs/current",
		"POST /v1/projects/{id}/databases/{name}/sql",
		"GET /v1/projects/{id}/databases/{name}/sql-runs",
		"GET /v1/projects/{id}/databases/{name}/tables",
		"GET /v1/sql-runs/{run_id}",
		"POST /v1/projects/{id}/sql-requests",
		"GET /v1/sql-requests/{request_id}",
		"GET /v1/sql-requests/{request_id}/page",
		"POST /v1/sql-requests/{request_id}/try",
		"POST /v1/sql-requests/{request_id}/challenge",
		"POST /v1/sql-requests/{request_id}/approve",
		"POST /v1/sql-requests/{request_id}/decline",
		"POST /v1/sql-requests/{request_id}/end",
		"GET /v1/orgs/{id}/relay",
		"PUT /v1/orgs/{id}/relay",
		"DELETE /v1/orgs/{id}/relay",
		"POST /v1/orgs/{id}/relay/left-hosts/done",
		"GET /v1/hosts/{id}/ssh-access",
		"POST /v1/hosts/{id}/ssh-access/off",
		"POST /v1/hosts/{id}/ssh-access/on/terms",
		"POST /v1/hosts/{id}/ssh-access/on",
		"POST /v1/hosts/{id}/session-requests",
		"POST /v1/hosts/{id}/terminals",
		"GET /v1/host-sessions/{id}/terminal",
		"GET /v1/host-sessions/{id}",
		"GET /v1/host-sessions/{id}/page",
		"POST /v1/host-sessions/{id}/terms",
		"POST /v1/host-sessions/{id}/approve",
		"POST /v1/host-sessions/{id}/decline",
		"POST /v1/host-sessions/{id}/end",
		"POST /v1/host-sessions/{id}/commands",
		"POST /v1/hosts/{id}/command-requests",
		"GET /v1/host-commands/{id}",
		"GET /v1/host-commands/{id}/page",
		"POST /v1/host-commands/{id}/terms",
		"POST /v1/host-commands/{id}/approve",
		"POST /v1/host-commands/{id}/decline",
		"POST /v1/host-commands/{id}/send",
		"POST /v1/host-commands/{id}/delete",
		"GET /v1/sql-jobs/current",
		"PUT /v1/sql-jobs/current",
		"GET /v1/projects/{id}/registries",
		"PUT /v1/projects/{id}/registries/{host}",
		"DELETE /v1/projects/{id}/registries/{host}",
		"POST /v1/projects/{id}/registries/github/start",
		"POST /v1/auth/github/callback",
		"POST /v1/projects/{id}/registries/github/requests",
		"GET /v1/registry-connect-requests/{request_id}",
		"GET /v1/registry-connect-requests/{request_id}/page",
		"POST /v1/registry-connect-requests/{request_id}/decline",
		"POST /v1/orgs/{id}/setup-requests",
		"GET /v1/setup-requests/{request_id}",
		"GET /v1/setup-requests/{request_id}/page",
		"POST /v1/setup-requests/{request_id}/approve",
		"POST /v1/setup-requests/{request_id}/decline",
		"POST /v1/orgs/{id}/removal-requests",
		"GET /v1/removal-requests/{request_id}",
		"GET /v1/removal-requests/{request_id}/page",
		"POST /v1/removal-requests/{request_id}/approve",
		"POST /v1/removal-requests/{request_id}/decline",
		"POST /v1/orgs/{id}/host-approval-requests",
		"GET /v1/host-approval-requests/{request_id}",
		"GET /v1/host-approval-requests/{request_id}/page",
		"POST /v1/host-approval-requests/{request_id}/approve",
		"POST /v1/host-approval-requests/{request_id}/decline",
		"GET /v1/projects/{id}/image-access",
		"GET /v1/projects/{id}/catalog/{name}/readiness",
		"POST /v1/projects/{id}/catalog/readiness",
		"GET /v1/projects/{id}/catalog/{name}/host-policy-snippet",
		"GET /v1/projects/{id}/hosts/{host_id}/network-snippet",
		"GET /v1/projects/{id}/image-tags",
		"GET /v1/projects/{id}/image-digest",
		"GET /v1/projects/{id}/image-versions",
		"DELETE /v1/projects/{id}/image-versions/{version_id}",
		"GET /v1/projects/{id}/files",
		"GET /v1/projects/{id}/files/{name}",
		"PUT /v1/projects/{id}/files/{name}",
		"DELETE /v1/projects/{id}/files/{name}",
		"POST /v1/projects/{id}/file-requests",
		"GET /v1/file-requests/{request_id}",
		"GET /v1/file-requests/{request_id}/fill",
		"POST /v1/file-requests/{request_id}/fill",
		"POST /v1/file-requests/{request_id}/decline",
		"GET /v1/projects/{id}/hosts",
		"GET /v1/projects/{id}/services",
		"GET /v1/projects/{id}/jobs",
		"GET /v1/hosts/{id}",
		"PATCH /v1/hosts/{id}",
		"DELETE /v1/hosts/{id}/credential",
		"POST /v1/hosts/{id}/archive",
		"GET /v1/hosts/{id}/access",
		"PUT /v1/hosts/{id}/access/{project_id}",
		"DELETE /v1/hosts/{id}/access/{project_id}",
		"GET /v1/hosts/{id}/edge",
		"PUT /v1/hosts/{id}/edge",
		"POST /v1/hosts/{id}/edge/logs",
		"POST /v1/hosts/{id}/agent-upgrade",
		"GET /v1/hosts/{id}/agent-upgrades",
		"GET /v1/hosts/{id}/alert-settings",
		"PUT /v1/hosts/{id}/alert-settings",
		"GET /v1/hosts/{id}/disks",
		"GET /v1/hosts/{id}/shares",
		"GET /v1/hosts/{id}/shares/{project_id}",
		"PUT /v1/hosts/{id}/shares/{project_id}",
		"DELETE /v1/hosts/{id}/shares/{project_id}",
		"GET /v1/hosts/{id}/catalog-approvals",
		"POST /v1/hosts/{id}/catalog-approvals",
		"DELETE /v1/hosts/{id}/catalog-approvals/{entry_id}",
		"GET /v1/hosts/{id}/services",
		"GET /v1/hosts/{id}/jobs",
		"GET /v1/services/{id}",
		"PATCH /v1/services/{id}",
		"PUT /v1/services/{id}/health-checks",
		"GET /v1/hosts/{id}/metrics",
		"GET /v1/hosts/{id}/processes",
		"GET /v1/services/{id}/health",
		"POST /v1/hosts/{id}/snapshot",
		"POST /v1/hosts/{id}/docker-usage",
		"POST /v1/hosts/{id}/check",
		"POST /v1/hosts/{id}/cleanup/images",
		"POST /v1/services/{id}/probe",
		"POST /v1/confirmations/{confirmation_id}",
		"GET /v1/projects/{id}/audit",
		"GET /v1/projects/{id}/problems",
	}
	got := Patterns()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("patterns:\n%s", strings.Join(got, "\n"))
	}
	h := testHandler(t)
	id := "11111111-1111-1111-1111-111111111111"
	for _, pattern := range want {
		method, path, _ := strings.Cut(pattern, " ")
		path = strings.ReplaceAll(path, "{project_id}", id)
		path = strings.ReplaceAll(path, "{id}", id)
		path = strings.ReplaceAll(path, "{user_id}", id)
		path = strings.ReplaceAll(path, "{token_id}", id)
		path = strings.ReplaceAll(path, "{invite_id}", id)
		path = strings.ReplaceAll(path, "{provider}", "google")
		path = strings.ReplaceAll(path, "{user_code}", "ABCD-EFGH")
		var body []byte
		switch pattern {
		case "POST /v1/auth/device/code", "POST /v1/auth/device/token":
			body = []byte(`{}`)
		}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		h.ServeHTTP(rec, req)
		// api-v1 v1.62: with no webhook secret (as here) the release
		// webhook answers 404 by design; TestAgentReleaseWebhook covers it.
		if pattern == "POST /hooks/github/agent-release" {
			if rec.Code != http.StatusNotFound {
				t.Fatalf("%s without a secret: %d", pattern, rec.Code)
			}
			continue
		}
		// A SQL job route is 404 without its one-time token (TestSQLJobToken), and
		// the demo server's three without its key (TestVisitorChatKey).
		if strings.HasSuffix(pattern, " /v1/sql-jobs/current") || pattern == "POST /v1/visitor-chats" || pattern == "GET /v1/visitor-chats/open" || pattern == "POST /v1/visitor-chats/spending" {
			if rec.Code != http.StatusNotFound {
				t.Fatalf("%s without a token: %d", pattern, rec.Code)
			}
			continue
		}
		if rec.Code == http.StatusNotFound {
			t.Fatalf("%s -> 404", pattern)
		}
		switch pattern {
		case "GET /health":
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"ok"`) {
				t.Fatalf("health: %d %s", rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), `"code"`) {
				t.Fatalf("health has an envelope: %s", rec.Body.String())
			}
		case "GET /v1/auth/google/start", "POST /v1/auth/google/callback":
			if rec.Code != http.StatusGone {
				t.Fatalf("%s: %d, want 410", pattern, rec.Code)
			}
		case "POST /v1/auth/device/code", "POST /v1/auth/device/token",
			"POST /v1/volume-copy-jobs/current", // by the token of a copy's container (TestVolumeCopyJobRefuses)
			"GET /.well-known/oauth-authorization-server", "POST /oauth/register", "GET /oauth/authorize", "POST /oauth/token", "POST /oauth/revoke":
			if rec.Code == http.StatusUnauthorized {
				t.Fatalf("%s should be public, got 401", pattern)
			}
		default:
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s: got %d %s, want 401", pattern, rec.Code, rec.Body.String())
			}
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/missing", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing: %d", rec.Code)
	}
}

func TestHandlersCallAuthorize(t *testing.T) {
	public := map[string]bool{
		"handleHealth":         true,
		"handleGoogleGone":     true,
		"handleDeviceCode":     true,
		"handleDeviceToken":    true,
		"handleNotFound":       true,
		"handleOAuthMetadata":  true,
		"handleOAuthRegister":  true,
		"handleOAuthAuthorize": true,
		"handleOAuthToken":     true,
		"handleOAuthRevoke":    true,
		// api-v1 v1.62: authenticated by the GitHub webhook signature.
		"handleAgentReleaseWebhook": true,
		// api-v1 v1.65, console host only: static files and the sign-in
		// routes; sign-out ends only the session in the caller's own cookie.
		"handleConsoleFile":           true,
		"handleConsoleSignIn":         true,
		"handleConsoleGoogleCallback": true,
		"handleConsoleGitHubCallback": true,
		"handleConsoleSignOut":        true,
		"handleAuthMethods":           true,
		"handleAccountRegister":       true,
		"handleAccountVerify":         true,
		"handleAccountVerifyInspect":  true,
		"handleAccountResend":         true,
		"handleAccountSignIn":         true,
		"handleAccountForgot":         true,
		"handleAccountReset":          true,
		"handleAccountResetInspect":   true,
		// api-v1 v1.129: a run's container, by its one-time token.
		"handleSQLJobGet": true,
		"handleSQLJobPut": true,
		// api-v1 v1.141: a copy's container, by the token of its side.
		"handleVolumeCopyJob": true,
		// api-v1 v1.133: the demo server, by the key of the Visitor questions page.
		"handleVisitorChatSave":  true,
		"handleVisitorChatsOpen": true,
		"handleVisitorSpending":  true, // v1.138
		// api-v1 v1.148: the caller's own request, by its whole id; closing it gives nothing away.
		"handleRequestWithdraw": true,
	}
	// The removed v1.24 routes answer 410 to any signed-in caller.
	gone := map[string]bool{"handleSharesGone": true, "handleApprovalsGone": true}
	matches, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	fset := token.NewFileSet()
	for _, name := range matches {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			fd, ok := n.(*ast.FuncDecl)
			if !ok || fd.Recv == nil || fd.Body == nil || !strings.HasPrefix(fd.Name.Name, "handle") {
				return true
			}
			seen[fd.Name.Name] = true
			if gone[fd.Name.Name] {
				return true
			}
			has := callsAuthorize(fd.Body)
			if public[fd.Name.Name] {
				if has {
					t.Errorf("%s is public but calls Authorize", fd.Name.Name)
				}
				return true
			}
			if !has {
				t.Errorf("%s does not call authz.Authorize", fd.Name.Name)
			}
			return true
		})
	}
	if len(seen) < 20 {
		t.Fatalf("parsed %d handlers", len(seen))
	}
}

func callsAuthorize(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if ok && (sel.Sel.Name == "Authorize" || sel.Sel.Name == "AuthorizeHost" || sel.Sel.Name == "AuthorizeAccessRemove" || sel.Sel.Name == "gateHost" || sel.Sel.Name == "orgGate" || sel.Sel.Name == "projectOrgAdmin" || sel.Sel.Name == "fileProject" || sel.Sel.Name == "hostFileGate" || sel.Sel.Name == "enrollCaller" || sel.Sel.Name == "catalogRead") {
			found = true
		}
		// loadOwnRequest (requests.go) calls authz.Authorize for every request handler.
		if id, ok := n.(*ast.Ident); ok && id.Name == "loadOwnRequest" {
			found = true
		}
		// loadOwnSetup (setup_requests.go) checks that the requester is still
		// owner or admin of the request's org (api-v1 v1.76). loadOwnCopy
		// (copy_requests.go) checks the requester's rights on both projects.
		// loadOwnRemoval (removal_requests.go) is loadOwnSetup for a removal
		// request (v1.101), and loadOwnHostApproval (host_approvals.go) for a
		// host approval request (v1.104).
		if sel, ok := n.(*ast.SelectorExpr); ok && (sel.Sel.Name == "loadOwnSetup" || sel.Sel.Name == "loadOwnRemoval" || sel.Sel.Name == "loadOwnHostApproval" || sel.Sel.Name == "loadOwnCopy") {
			found = true
		}
		// loadOwnHostSession and openHostSessionRequest (host_sessions.go) check
		// that the requester is still owner or admin of the organization;
		// turnOnHost (relay_on.go) starts with sshAccessHost. loadOwnCommand and
		// openOwnCommandRequest (own_commands.go) check that the requester still
		// owns the server and the organization.
		// relayOwner and sshAccessHost (relay_http.go) are orgGate and gateHost
		// (v1.135).
		if sel, ok := n.(*ast.SelectorExpr); ok && (sel.Sel.Name == "loadOwnHostSession" || sel.Sel.Name == "openHostSessionRequest" || sel.Sel.Name == "relayOwner" || sel.Sel.Name == "sshAccessHost" || sel.Sel.Name == "turnOnHost" ||
			sel.Sel.Name == "loadOwnCommand" || sel.Sel.Name == "openOwnCommandRequest") {
			found = true
		}
		// actionOf (assistant_actions.go) lets only the caller's own card through.
		if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "actionOf" {
			found = true
		}
		// databaseCaller and storageWriter (databases.go, backup_storage.go)
		// check the caller's role in the project or the organization, and
		// loadOwnDatabaseRequest and loadOwnVolumeCopyRequest the requester's
		// role in the project.
		if sel, ok := n.(*ast.SelectorExpr); ok && (sel.Sel.Name == "databaseCaller" || sel.Sel.Name == "storageWriter" || sel.Sel.Name == "loadOwnDatabaseRequest" || sel.Sel.Name == "loadOwnVolumeCopyRequest") {
			found = true
		}
		// protectionCaller, loadOwnUnlock and openUnlockRequest (protection.go)
		// check the caller's role in the project (v1.103).
		if sel, ok := n.(*ast.SelectorExpr); ok && (sel.Sel.Name == "protectionCaller" || sel.Sel.Name == "loadOwnUnlock" || sel.Sel.Name == "openUnlockRequest") {
			found = true
		}
		// visitorOwner and visitorOwnerStep (visitor_chats.go) let only the
		// server's owner through (v1.133).
		if sel, ok := n.(*ast.SelectorExpr); ok && (sel.Sel.Name == "visitorOwner" || sel.Sel.Name == "visitorOwnerStep") {
			found = true
		}
		// sqlCaller (sql_http.go) checks the caller's role in the project, and
		// loadOwnSQL and openSQLRequest (sql_requests.go) the requester's
		// (v1.129).
		if sel, ok := n.(*ast.SelectorExpr); ok && (sel.Sel.Name == "sqlCaller" || sel.Sel.Name == "loadOwnSQL" || sel.Sel.Name == "openSQLRequest") {
			found = true
		}
		return true
	})
	return found
}

func TestEnvelopeStatus(t *testing.T) {
	cases := []struct {
		code string
		want int
	}{
		{"ok", 200},
		{"bad_request", 400},
		{"unauthorized", 401},
		{"forbidden", 403},
		{"not_found", 404},
		{"conflict", 409},
		{"unavailable", 503},
		{"timeout", 504},
		{"error", 500},
		{"authorization_pending", 400},
		{"slow_down", 400},
		{"expired_token", 400},
		{"access_denied", 400},
		{"invalid_token", 401},
		{"rate_limited", 429},
		{"not_implemented", 501},
		{"registry_unavailable", 502},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		writeCode(rec, tc.code, "")
		if rec.Code != tc.want {
			t.Fatalf("%s: http %d", tc.code, rec.Code)
		}
		var env envelope
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatal(err)
		}
		if env.Code != tc.code || env.Payload != nil {
			t.Fatalf("%s: %#v", tc.code, env)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatal("missing nosniff")
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("missing no-store")
		}
	}
	rec := httptest.NewRecorder()
	writeOK(rec, http.StatusCreated, map[string]string{"id": "x"})
	if rec.Code != http.StatusCreated {
		t.Fatal(rec.Code)
	}
}

func testHandler(t *testing.T) http.Handler {
	t.Helper()
	cfg := config.Config{
		GoogleClientID:        "dummy-google-client-id",
		GoogleClientSecret:    "dummy-google-client-secret",
		GoogleIssuer:          "https://accounts.google.com",
		OAuthRedirectURIs:     []string{"http://127.0.0.1/callback"},
		DeviceVerificationURI: "http://127.0.0.1/device",
		AgentWSURL:            "ws://127.0.0.1/agent/v1/ws",
	}
	st := memstore.New()
	srv := &Server{
		Store:      st,
		Auth:       auth.New(st, cfg, nil),
		AgentWSURL: cfg.AgentWSURL,
	}
	return srv.Handler()
}
