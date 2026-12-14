package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
)

// api-v1 v1.75 (DD 5uk3): a policy_denied refusal records the host's
// policy_hash, and readiness reports host_policy missing only while the host
// still runs that runner.toml.
func TestPolicyRefusalForgottenAfterRunnerChange(t *testing.T) {
	w := newWorld(t)
	owner := w.user("owner@ex.com", "Owner")
	sc := w.scene(owner, w.user("a@ex.com", "A"), w.user("v@ex.com", "V"), w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	project, host := sc.project.ID.String(), sc.host.ID.String()
	tok := w.token(owner.ID)
	createImage(t, w, tok, sc.project.ID, "web", `{"kind":"service","image":"ghcr.io/joe/app"}`)

	var code atomic.Value
	code.Store("bad_spec")
	reject := func(msg map[string]any) map[string]any {
		return map[string]any{"v": 1, "type": "task_reject", "task_id": msg["task_id"], "error_code": code.Load()}
	}
	before := allowImages()
	before["policy_hash"] = strings.Repeat("a", 64)
	watchTasks(t, helloAgent(t, w, sc.host, sc.credPlain, sc.credID, before, nil), reject)

	latest := func() map[string]any {
		t.Helper()
		var got map[string]any
		for _, a := range w.mem.AllAudits() {
			if a.Action == audit.ActionCatalogDeploy && a.Decision == audit.DecisionDenied {
				got = map[string]any{}
				_ = json.Unmarshal(a.Detail, &got)
			}
		}
		return got
	}
	hostPolicy := func() readinessCheck {
		t.Helper()
		_, checks, _ := readinessOf(t, w, tok, project, "web", host)
		return findCheck(t, checks, "host_policy")
	}

	// A refusal for another reason records no policy_hash.
	if status, _, _ := postImage(t, w, tok, project, "web", "deploy", host, "d-1", nil); status == http.StatusOK {
		t.Fatal("deploy not refused")
	}
	if d := latest(); d == nil || d["policy_hash"] != nil {
		t.Fatalf("bad_spec row %v", d)
	}

	// A policy refusal records the policy it was refused under; readiness
	// says missing while the host keeps it.
	code.Store("policy_denied")
	postImage(t, w, tok, project, "web", "deploy", host, "d-2", nil)
	if d := latest(); d["policy_hash"] != before["policy_hash"] {
		t.Fatalf("policy_denied row %v", d)
	}
	if c := hostPolicy(); c.Status != "missing" || c.Fix["action"] != "host_policy_snippet" {
		t.Fatalf("same policy %+v", c)
	}

	// The root edits runner.toml and restarts the agent: a new hash.
	after := allowImages()
	after["policy_hash"] = strings.Repeat("b", 64)
	watchTasks(t, helloAgent(t, w, sc.host, sc.credPlain, sc.credID, after, nil), reject)
	if c := hostPolicy(); c.Status != "unknown" || c.Message != "the host's runner.toml changed since the last refusal; the allowlist is checked at deploy" || c.Fix["action"] != "none" {
		t.Fatalf("changed policy %+v", c)
	}

	// The snippet names the exact check and restart commands.
	status, env, _ := mustCall(t, w, tok, http.MethodGet, "/v1/projects/"+project+"/catalog/web/host-policy-snippet?host_id="+host, "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	note, _ := objectPayload(t, env)["note"].(string)
	if !strings.Contains(note, "sudo bot-agent policy check /etc/bot-agent/runner.toml") || !strings.Contains(note, "sudo systemctl restart bot-agent") {
		t.Fatalf("note %q", note)
	}
}
