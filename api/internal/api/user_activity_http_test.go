package api

import (
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// How far each user got (api-v1 v1.113, docs/spec-user-activity.md).

// TestActivityKinds: every audit action has a kind or is marked as left out.
func TestActivityKinds(t *testing.T) {
	files, err := filepath.Glob("../audit/*.go")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, path := range files {
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			spec, ok := n.(*ast.ValueSpec)
			if !ok || !strings.HasPrefix(spec.Names[0].Name, "Action") {
				return true
			}
			action, err := strconv.Unquote(spec.Values[0].(*ast.BasicLit).Value)
			if err != nil {
				t.Fatal(err)
			}
			found++
			if _, ok := activityKinds[action]; !ok {
				t.Errorf("%s: give it a kind in activityKinds, or mark it as left out", spec.Names[0].Name)
			}
			return true
		})
	}
	if found < 150 || found != len(activityKinds) {
		t.Fatalf("%d actions, %d placed", found, len(activityKinds))
	}
	if activityKind("something.new") != kindOther {
		t.Fatal("an unknown action is not counted as other")
	}
}

func TestUserActivityRefused(t *testing.T) {
	w := newWorld(t)
	alex, mira := w.user("alex@ex.com", "Alex"), w.user("mira@ex.com", "Mira")
	alexTok, miraTok := w.token(alex.ID), w.token(mira.ID)
	path := "/v1/users/" + mira.ID.String() + "/activity"
	refused := func(what, tok, path string) {
		t.Helper()
		_, _, unknown := mustCall(t, w, tok, http.MethodGet, "/v1/no-such-route", "")
		status, _, raw := mustCall(t, w, tok, http.MethodGet, path, "")
		if status != http.StatusNotFound || raw != unknown {
			t.Fatalf("%s: %d %s, want %s", what, status, raw, unknown)
		}
	}
	refused("no owner set", alexTok, path)
	if err := w.mem.SetServerOwner(alex.ID); err != nil {
		t.Fatal(err)
	}
	refused("about oneself", miraTok, path)
	refused("not an id", miraTok, "/v1/users/x/activity")
	if status, _ := w.do("", http.MethodGet, path, ""); status != http.StatusUnauthorized {
		t.Fatalf("signed out %d", status)
	}
	for _, id := range []uuid.UUID{alex.ID, mira.ID} {
		if status, env := w.do(tokenKind(t, w, id, store.KindDelegated), http.MethodGet, path, ""); status != http.StatusForbidden || env.Code != "forbidden" {
			t.Fatalf("an agent session %d %s", status, env.Code)
		}
	}
	for _, id := range []string{uuid.NewString(), "x"} {
		if status, env := w.do(alexTok, http.MethodGet, "/v1/users/"+id+"/activity", ""); status != http.StatusNotFound || env.Code != "not_found" {
			t.Fatalf("no account %d %s", status, env.Code)
		}
	}
	if rows := activityReads(t, w, alex.ID); len(rows) != 0 {
		t.Fatalf("refused reads on record: %v", rows)
	}
}

// activityReads is the viewed account of each users.activity_read row.
func activityReads(t *testing.T, w *world, by uuid.UUID) []string {
	t.Helper()
	out := []string{}
	for _, a := range w.mem.AllAudits() {
		if a.Action != audit.ActionUsersActivityRead {
			continue
		}
		var detail map[string]string
		if err := json.Unmarshal(a.Detail, &detail); err != nil || len(detail) != 1 || a.ActorUserID == nil || *a.ActorUserID != by {
			t.Fatalf("row %+v %v", a, err)
		}
		out = append(out, detail["user"])
	}
	return out
}

func TestUserActivity(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	alex, mira := w.user("alex@ex.com", "Alex"), w.user("mira@ex.com", "Mira")
	tok := w.token(alex.ID)
	if err := w.mem.SetServerOwner(alex.ID); err != nil {
		t.Fatal(err)
	}
	orgs, err := w.mem.ListUserOrgs(ctx, mira.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.mem.CreateProject(ctx, orgs[0].ID, mira.ID, "shop", "shop", w.now); err != nil {
		t.Fatal(err)
	}
	act := func(action, decision, code string, days int) {
		t.Helper()
		row := store.AuditRow{At: w.now.AddDate(0, 0, -days), ActorUserID: &mira.ID, Via: "mcp", Action: action, Decision: decision,
			Detail: map[string]any{"entry": "hidden-entry", "host": "hidden-host", "reason": "hidden-reason", "key": "HIDDEN_KEY"}}
		if code != "" {
			row.ErrorCode, row.Result = &code, &code
		}
		if err := w.mem.InsertAudit(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	act("catalog.create", "allowed", "", 1)
	act("catalog.deploy", "allowed", "failed", 0)
	act("catalog.deploy", "denied", "policy_denied", 0)
	act("env_set.key_put", "allowed", "", 0)
	act("env_set.merge", "allowed", "", 0)
	act("env_set.get", "allowed", "", 0)          // a read
	act("something.new", "allowed", "", 0)        // no kind yet
	act("project.create", "allowed", "", 40)      // too long ago for the days
	act("domain.add", "denied", "hidden-code", 0) // a code nobody knows
	act("domain.verify", "denied", "hidden-code", 0)
	act("member.add", "denied", "step_up_required", 0)
	act("member.add", "denied", "step_up_required", 0)
	act("member.add", "denied", "step_up_required", 0)

	status, env, raw := mustCall(t, w, tok, http.MethodGet, "/v1/users/"+mira.ID.String()+"/activity", "")
	if status != http.StatusOK {
		t.Fatalf("%d %s", status, raw)
	}
	for _, never := range []string{"hidden", "HIDDEN", "something.new", "catalog.", "domain.add"} {
		if strings.Contains(raw, never) {
			t.Errorf("the answer holds %q: %s", never, raw)
		}
	}
	got := payloadMap(env)
	user, _ := got["user"].(map[string]any)
	progress, _ := user["progress"].(map[string]any)
	problem, _ := progress["problem"].(map[string]any)
	if progress["steps"] != 6.0 || progress["got_to"] != "service_added" || progress["next"] != "agent_connected" || len(progress["reached"].([]any)) != 3 {
		t.Fatalf("progress %v", progress)
	}
	if problem["kind"] != "refused" || problem["action"] != kindDomainChanged || problem["error_code"] != "error" || problem["count"] != 2.0 || problem["outcome"] != nil {
		t.Fatalf("problem %v", problem)
	}
	if counts, _ := got["counts"].(map[string]any); len(counts) != 8 || counts["projects"] != 1.0 || counts["orgs"] != 1.0 || counts["hosts_online"] != 0.0 {
		t.Fatalf("counts %v", got["counts"])
	}
	projects, _ := got["projects"].([]any)
	if len(projects) != 1 || projects[0].(map[string]any)["name"] != "shop" || projects[0].(map[string]any)["role"] != "owner" {
		t.Fatalf("projects %v", projects)
	}
	days, _ := json.Marshal(got["days"])
	today, before := w.now.UTC().Format(time.DateOnly), w.now.UTC().AddDate(0, 0, -1).Format(time.DateOnly)
	want := `[{"day":"` + today + `","events":[` +
		`{"count":2,"failed":2,"kind":"deploy","via":["mcp"]},` +
		`{"count":2,"failed":2,"kind":"domain_changed","via":["mcp"]},` +
		`{"count":2,"failed":0,"kind":"secret_saved","via":["mcp"]},` +
		`{"count":3,"failed":3,"kind":"people_changed","via":["mcp"]},` +
		`{"count":1,"failed":0,"kind":"other","via":["mcp"]}]},` +
		`{"day":"` + before + `","events":[{"count":1,"failed":0,"kind":"service_added","via":["mcp"]}]}]`
	if string(days) != want {
		t.Fatalf("days %s\nwant %s", days, want)
	}
	if reads := activityReads(t, w, alex.ID); !slices.Equal(reads, []string{mira.ID.String()}) {
		t.Fatalf("on record: %v", reads)
	}
}

func TestProgressWords(t *testing.T) {
	at := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	later := at.Add(time.Hour)
	none := viewProgress(store.ListedUser{})
	if none.GotTo != nil || none.Next == nil || *none.Next != "email_confirmed" || none.Problem != nil || none.LastActiveAt != nil || none.Reached == nil {
		t.Fatalf("no step %+v", none)
	}
	all := store.UserProgress{EmailConfirmedAt: &at, AgentConnectedAt: &at, ProjectMadeAt: &at, HostConnectedAt: &at, ServiceAddedAt: &at, DeployWorkedAt: &at, LastActionAt: &later}
	got := viewProgress(store.ListedUser{LastUsedAt: &at, Progress: all})
	if got.Next != nil || got.GotTo == nil || *got.GotTo != "deploy_worked" || len(got.Reached) != 6 || !got.LastActiveAt.Equal(later) {
		t.Fatalf("all steps %+v", got)
	}
	// Skipping the agent leaves a gap and does not pull "got to" back.
	all.AgentConnectedAt = nil
	if got = viewProgress(store.ListedUser{Progress: all}); *got.Next != "agent_connected" || *got.GotTo != "deploy_worked" {
		t.Fatalf("a gap %+v", got)
	}
	// A failed deploy comes before refusals, whatever their number.
	all.Failed = store.DeployFailures{Count: 1, LastAt: at, LastOutcome: "rollback_failed"}
	all.Refused = []store.RefusedAction{{Action: "domain.add", Code: "forbidden", Count: 9, LastAt: later}}
	if p := viewProgress(store.ListedUser{Progress: all}).Problem; p == nil || p.Kind != "deploy_failed" || p.Outcome != "failed" || p.Action != "" {
		t.Fatalf("problem %+v", p)
	}
	for in, want := range map[string]string{"timeout": "timeout", "image_unavailable": "image_unavailable", "rolled_back": "rolled_back", "refused": "refused", "conflict": "refused", "forbidden_spec": "refused", "new": "failed"} {
		if got := failedOutcome(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}

func TestViewActivityLimits(t *testing.T) {
	w := newWorld(t)
	a := store.UserActivity{}
	for i := range 60 {
		a.Projects = append(a.Projects, store.UserProject{Name: strconv.Itoa(i)})
		a.Agents = append(a.Agents, strings.Repeat("爱", 70))
	}
	got := w.srv.viewActivity(a, uuid.Nil)
	agents, projects, counts := got["agents"].([]string), got["projects"].([]activityProject), got["counts"].(map[string]int)
	if name := agentName("Cla\u202eude\n\x1b[1m\u200b Code"); name != "Claude[1m Code" {
		t.Fatalf("agent name %q", name)
	}
	if len(agents) != 10 || agents[0] != strings.Repeat("爱", 60) || len(projects) != 50 || counts["projects"] != 60 || counts["agents"] != 60 {
		t.Fatalf("%d agents, %d projects, %v", len(agents), len(projects), counts)
	}
}

type auditDown struct{ store.Store }

func (auditDown) InsertAudit(context.Context, store.AuditRow) error { return errors.New("down") }

// A look that cannot be put on record is refused, and no answer is cached.
func TestUserActivityOnRecord(t *testing.T) {
	w := newWorld(t)
	alex := w.user("alex@ex.com", "Alex")
	tok := w.token(alex.ID)
	if err := w.mem.SetServerOwner(alex.ID); err != nil {
		t.Fatal(err)
	}
	path := "/v1/users/" + alex.ID.String() + "/activity"
	for _, p := range []string{"/v1/users", path} {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		w.srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: %d %v", p, rec.Code, rec.Header())
		}
	}
	w.srv.Store = auditDown{w.mem}
	if status, env := w.do(tok, http.MethodGet, path, ""); status != http.StatusInternalServerError || env.Payload != nil {
		t.Fatalf("%d %v", status, env)
	}
}
