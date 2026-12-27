package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Setup requests for several hosts (api-v1 v1.105,
// docs/spec-setup-several-hosts.md).

// joinHost enrols one more host in org; the returned cast connects it.
func joinHost(t *testing.T, w *world, org, creator uuid.UUID, name string) *hfCast {
	t.Helper()
	ctx := context.Background()
	_, join, _ := secret.NewToken()
	if _, err := w.mem.CreateJoinToken(ctx, org, join, nil, nil, creator, w.now.Add(time.Hour), w.now); err != nil {
		t.Fatal(err)
	}
	plain, hash, _ := secret.NewToken()
	credID := uuid.New()
	host, err := w.mem.ConsumeJoinToken(ctx, join, store.EnrollInput{Name: name, NodeType: "vps", OS: "linux", Arch: "arm64", AlwaysOn: true, AgentVersion: "0.2.12"}, credID, hash, w.now)
	if err != nil {
		t.Fatal(err)
	}
	c := &hfCast{w: w, sc: scene{host: host, credPlain: plain, credID: credID}}
	c.setReply(succeed(`{"state":"accepted","new_hash":"` + policyNew + `"}`))
	return c
}

// fleet is n hosts named arm-1 to arm-n, online with programs unless nil.
func (c *setupCast) fleet(t *testing.T, n int, programs map[string]any) []*hfCast {
	t.Helper()
	out := make([]*hfCast, n)
	for i := range out {
		out[i] = joinHost(t, c.w, c.sc.project.OrgID, c.owner.ID, "arm-"+string(rune('1'+i)))
		if programs != nil {
			out[i].connect(t, programs)
		}
	}
	return out
}

func hostIDs(hosts []*hfCast) []string {
	out := make([]string, len(hosts))
	for i, h := range hosts {
		out[i] = h.sc.host.ID.String()
	}
	return out
}

// onHosts is the create body for projects on hosts, with extra fields.
func onHosts(projects any, hosts []string, extra map[string]any) string {
	body := map[string]any{"hosts": hosts}
	switch p := projects.(type) {
	case []map[string]any:
		body["projects"] = p
	default:
		body["project"] = p
	}
	for k, v := range extra {
		body[k] = v
	}
	b, _ := json.Marshal(body)
	return string(b)
}

func deployAndPolicy() map[string]any {
	return map[string]any{"access": "deploy", "policy": map[string]any{"project": true, "images": []string{"docker.io/library/nginx"}}}
}

func removeHost(t *testing.T, w *world, host uuid.UUID) {
	t.Helper()
	if err := w.mem.RevokeHost(context.Background(), host, w.now); err != nil {
		t.Fatal(err)
	}
}

func (c *setupCast) approve(t *testing.T, id string, steps ...string) map[string]any {
	t.Helper()
	return objectPayload(t, c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id+"/approve", approveBody(steps...), http.StatusOK, "ok"))
}

func (c *setupCast) page(t *testing.T, id string) map[string]any {
	t.Helper()
	return objectPayload(t, c.call(t, c.ownerTok, http.MethodGet, "/v1/setup-requests/"+id+"/page", "", http.StatusOK, "ok"))
}

func TestSetupRequestSeveralHosts(t *testing.T) {
	c := newSetupCast(t, managedPrograms(policyBase))
	arms := c.fleet(t, 3, managedPrograms(policyBase))
	ids := hostIDs(arms)
	extra := deployAndPolicy()
	extra["domain"] = map[string]any{"domain_id": c.domain.ID.String(), "pattern": "arm"}
	id, created := c.create(t, c.agentTok, onHosts(map[string]any{"name": "ARM64 test"}, ids, extra))
	want := []string{"create_project"}
	for _, h := range ids {
		want = append(want, "host_access@"+h)
	}
	want = append(want, "domain")
	for _, h := range ids {
		want = append(want, "host_policy@"+h)
	}
	if got := stepIDs(t, created); !slices.Equal(got, want) {
		t.Fatalf("ids %v", got)
	}
	steps := created["steps"].([]any)
	if first := steps[1].(map[string]any); first["host"] != ids[0] {
		t.Fatalf("access step %v", first)
	}
	if _, has := steps[0].(map[string]any)["host"]; has {
		t.Fatal("create_project has a host")
	}
	read := objectPayload(t, c.call(t, c.agentTok, http.MethodGet, "/v1/setup-requests/"+id, "", http.StatusOK, "ok"))
	hosts := read["hosts"].([]any)
	if read["host_id"] != nil || len(hosts) != 3 || hosts[1].(map[string]any)["host_id"] != ids[1] || hosts[1].(map[string]any)["name"] != "arm-2" {
		t.Fatalf("read %v", read)
	}
	// Nothing with a bare step name runs.
	c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id+"/approve", approveBody("host_access"), http.StatusBadRequest, "bad_request")

	got := c.approve(t, id, want...)
	if s := stepStates(t, got); strings.Count(s, "=done") != 8 || got["state"] != "approved" {
		t.Fatalf("approve %s", s)
	}
	pid := uuid.MustParse(got["project_id"].(string))
	for _, h := range arms {
		if level, _ := c.w.srv.currentAccess(context.Background(), h.sc.host.ID, pid); level != "deploy" {
			t.Fatalf("%s access %q", h.sc.host.Name, level)
		}
		specs := h.taskSpecs()
		if len(specs) != 1 {
			t.Fatalf("%s got %d policy tasks, want 1", h.sc.host.Name, len(specs))
		}
		if b, _ := json.Marshal(specs[0]); !strings.Contains(string(b), `"projects":["proj","arm64-test"]`) || !strings.Contains(string(b), "docker.io/library/nginx") {
			t.Fatalf("spec %s", b)
		}
	}
	if len(c.taskSpecs()) != 0 {
		t.Fatal("a host outside the request was changed")
	}
	// Both rows name every host, so each host's history finds the approval.
	for _, action := range []string{audit.ActionSetupRequestCreate, audit.ActionSetupRequestApprove} {
		rows := auditsOf(c.hfCast, action)
		if len(rows) != 1 || rows[0].HostID != nil {
			t.Fatalf("%s rows %+v", action, rows)
		}
		for _, h := range ids {
			if !strings.Contains(string(rows[0].Detail), `"hosts":[`) || !strings.Contains(string(rows[0].Detail), h) {
				t.Fatalf("%s detail %s", action, rows[0].Detail)
			}
		}
	}
}

func TestSetupRequestHostsRefusals(t *testing.T) {
	c := newSetupCast(t, managedPrograms(policyBase))
	arms := hostIDs(c.fleet(t, 3, nil))
	foreign := joinHost(t, c.w, c.w.mem.PersonalOrg(c.sc.extra.ID), c.sc.extra.ID, "theirs")
	gone := joinHost(t, c.w, c.sc.project.OrgID, c.owner.ID, "gone")
	removeHost(t, c.w, gone.sc.host.ID)
	proj := map[string]any{"name": "New"}
	access := map[string]any{"access": "deploy"}
	many := make([]string, 17)
	for i := range many {
		many[i] = uuid.NewString()
	}
	elevens := make([]map[string]any, 11)
	for i := range elevens {
		elevens[i] = map[string]any{"name": "Demo " + string(rune('a'+i))}
	}
	cases := []struct {
		name, body string
		want       int
		code, msg  string
	}{
		{"host_id and hosts", onHosts(proj, arms, map[string]any{"access": "deploy", "host_id": arms[0]}), 400, "bad_request", "either host_id or hosts"},
		{"none", onHosts(proj, []string{}, access), 400, "bad_request", "either host_id or hosts"},
		{"17", onHosts(proj, many, access), 400, "bad_request", "1 to 16"},
		{"a host twice", onHosts(proj, []string{arms[0], arms[1], strings.ToUpper(arms[0])}, access), 400, "bad_request", "arm-1 is listed twice"},
		{"not an id", onHosts(proj, []string{arms[0], "arm-2"}, access), 400, "bad_request", "invalid host_id"},
		{"another org's host", onHosts(proj, []string{arms[0], foreign.sc.host.ID.String()}, access), 404, "not_found", ""},
		{"a removed host", onHosts(proj, []string{arms[0], gone.sc.host.ID.String()}, access), 404, "not_found", ""},
		{"33 pairs", onHosts(elevens, arms, access), 400, "bad_request", "at most 32 project and host pairs"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := c.call(t, c.agentTok, http.MethodPost, c.org+"/setup-requests", tc.body, tc.want, tc.code)
			if !strings.Contains(env.Msg, tc.msg) {
				t.Fatalf("msg %q", env.Msg)
			}
		})
	}
	// 30 pairs fit: access per project on one host, then the next host.
	_, created := c.create(t, c.agentTok, onHosts(elevens[:10], arms, access))
	ids := stepIDs(t, created)
	if len(ids) != 40 || ids[10] != "host_access:demo-a@"+arms[0] || ids[39] != "host_access:demo-j@"+arms[2] {
		t.Fatalf("ids %v", ids)
	}
}

// Each host has its own limit of 32 projects in the policy.
func TestSetupRequestHostsOwnPolicyLimit(t *testing.T) {
	c := newSetupCast(t, nil)
	arms := c.fleet(t, 2, nil)
	arms[0].connect(t, managedPrograms(policyBase))
	full := managedPrograms(policyBase)
	slugs := make([]string, 32)
	for i := range slugs {
		slugs[i] = "old-" + string(rune('a'+i/26)) + string(rune('a'+i%26))
	}
	full["projects"] = slugs
	arms[1].connect(t, full)
	env := c.call(t, c.agentTok, http.MethodPost, c.org+"/setup-requests",
		onHosts(map[string]any{"name": "New"}, hostIDs(arms), deployAndPolicy()), http.StatusBadRequest, "bad_request")
	if !strings.HasPrefix(env.Msg, "arm-2 would have ") || !strings.Contains(env.Msg, "at most 32 projects") {
		t.Fatalf("msg %q", env.Msg)
	}
}

// D3: one host that fails does not hold back the others.
func TestSetupRequestHostsFailThenRetry(t *testing.T) {
	c := newSetupCast(t, nil)
	arms := c.fleet(t, 4, nil)
	for _, i := range []int{0, 2} {
		arms[i].connect(t, managedPrograms(policyBase))
	}
	arms[3].connect(t, allowPrograms(false)) // its root has not allowed console_policy
	ids := hostIDs(arms)
	id, created := c.create(t, c.agentTok, onHosts(map[string]any{"name": "New"}, ids, deployAndPolicy()))
	all := stepIDs(t, created)
	// arm-3's policy is left out: it is skipped, not kept for later.
	first := slices.DeleteFunc(slices.Clone(all), func(s string) bool { return s == "host_policy@"+ids[2] })
	got := c.approve(t, id, first...)
	want := "create_project=done host_access=done host_access=done host_access=done host_access=done " +
		"host_policy=done host_policy=failed host_policy=skipped host_policy=needs_root"
	if s := stepStates(t, got); s != want || got["state"] != "pending" {
		t.Fatalf("first %s %v", s, got["state"])
	}
	if failed := got["steps"].([]any)[6].(map[string]any); failed["error_code"] != "host_offline" || failed["host"] != ids[1] {
		t.Fatalf("failed %v", failed)
	}
	if root := got["steps"].([]any)[8].(map[string]any)["detail"].(map[string]any); !strings.Contains(root["snippet"].(string), "nginx") {
		t.Fatalf("needs_root %v", root)
	}
	arms[1].connect(t, managedPrograms(policyBase))
	// The second Approve runs what is left, once, and cannot bring arm-3 back.
	got = c.approve(t, id, all...)
	want = strings.Replace(want, "host_policy=failed", "host_policy=done", 1)
	if s := stepStates(t, got); s != want || got["state"] != "approved" {
		t.Fatalf("second %s", s)
	}
	for i, n := range []int{1, 1, 0, 0} {
		if len(arms[i].taskSpecs()) != n {
			t.Fatalf("%s got %d tasks, want %d", arms[i].sc.host.Name, len(arms[i].taskSpecs()), n)
		}
	}
	if rows := auditsOf(c.hfCast, audit.ActionHostAccessGrant); len(rows) != 4 {
		t.Fatalf("access granted %d times", len(rows))
	}
}

// A host removed before Approve: its access step fails, its policy step waits
// behind it, and the other host is set up.
// The steps left out are kept as skipped before anything runs, so an Approve
// that a failed save cuts short does not offer them again.
func TestSetupRequestHostsLeftOutStaysOut(t *testing.T) {
	for failFrom, want := range map[int]string{
		1: "host_access=proposed host_access=proposed host_access=proposed", // nothing ran
		2: "host_access=proposed host_access=proposed host_access=skipped",
		3: "host_access=done host_access=proposed host_access=skipped",
	} {
		c := newSetupCast(t, nil)
		ids := hostIDs(c.fleet(t, 3, nil))
		id, created := c.create(t, c.agentTok, onHosts(map[string]any{"id": c.sc.project.ID.String()}, ids, map[string]any{"access": "deploy"}))
		wrapped := &failSaveStore{Store: c.w.srv.Store, failFrom: failFrom}
		c.w.srv.Store = wrapped
		status, _ := c.w.do(c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id+"/approve", approveBody(stepIDs(t, created)[:2]...))
		c.w.srv.Store = wrapped.Store
		if status == http.StatusOK {
			t.Fatalf("save %d: approve answered ok although a save failed", failFrom)
		}
		if s := stepStates(t, c.page(t, id)); s != want {
			t.Errorf("save %d: %s, want %s", failFrom, s, want)
		}
		ran := len(auditsOf(c.hfCast, audit.ActionHostAccessGrant))
		if (failFrom == 1) != (ran == 0) {
			t.Errorf("save %d: %d steps ran", failFrom, ran)
		}
	}
}

func TestSetupRequestHostRemoved(t *testing.T) {
	c := newSetupCast(t, nil)
	arms := c.fleet(t, 2, managedPrograms(policyBase))
	ids := hostIDs(arms)
	id, created := c.create(t, c.agentTok, onHosts(map[string]any{"id": c.sc.project.ID.String()}, ids, deployAndPolicy()))
	removeHost(t, c.w, arms[0].sc.host.ID)
	page := c.page(t, id)
	if h := page["hosts"].([]any)[0].(map[string]any); h["status"] != "removed" || h["name"] != "arm-1" {
		t.Fatalf("host %v", h)
	}
	if now := page["steps"].([]any)[0].(map[string]any)["now"].(map[string]any); now["can_run"] != false || now["reason"] != msgSetupHostGone {
		t.Fatalf("now %v", now)
	}
	got := c.approve(t, id, stepIDs(t, created)...)
	if s := stepStates(t, got); s != "host_access=failed host_access=done host_policy=proposed host_policy=done" || got["state"] != "pending" {
		t.Fatalf("approve %s", s)
	}
	if failed := got["steps"].([]any)[0].(map[string]any); failed["error_code"] != "not_found" || failed["message"] != msgSetupHostGone {
		t.Fatalf("failed %v", failed)
	}
	// Leaving the removed host out finishes the request.
	if got = c.approve(t, id, "host_policy@"+ids[1]); got["state"] != "approved" {
		t.Fatalf("second %v", got)
	}
}

func TestSetupRequestHostsSubject(t *testing.T) {
	c := newSetupCast(t, nil)
	ids := hostIDs(c.fleet(t, 3, nil))
	access := map[string]any{"access": "deploy"}
	proj := map[string]any{"id": c.sc.project.ID.String()}
	state := func(id string) any {
		return objectPayload(t, c.call(t, c.agentTok, http.MethodGet, "/v1/setup-requests/"+id, "", http.StatusOK, "ok"))["state"]
	}
	first, _ := c.create(t, c.agentTok, onHosts(proj, ids, access))
	two, _ := c.create(t, c.agentTok, onHosts(proj, ids[:2], access))
	one, _ := c.create(t, c.agentTok, onHosts(proj, ids[:1], access))
	// The same hosts in another order are the same subject.
	c.create(t, c.agentTok, onHosts(proj, []string{ids[2], ids[0], ids[1]}, access))
	if state(first) != "expired" || state(two) != "pending" || state(one) != "pending" {
		t.Fatalf("states %v %v %v", state(first), state(two), state(one))
	}
	items := objectPayload(t, c.call(t, c.ownerTok, http.MethodGet, "/v1/me/requests", "", http.StatusOK, "ok"))["items"].([]any)
	if len(items) != 3 || !slices.ContainsFunc(items, func(it any) bool { return it.(map[string]any)["subject"] == "arm-3, arm-1, arm-2" }) {
		t.Fatalf("items %v", items)
	}
}

// A request with one host reads as before v1.105, also when it came as a list.
func TestSetupRequestOneHostUnchanged(t *testing.T) {
	c := newSetupCast(t, managedPrograms(policyBase))
	host := c.sc.host.ID.String()
	body := onHosts(map[string]any{"name": "New"}, []string{host}, deployAndPolicy())
	byList, _ := c.create(t, c.agentTok, body)
	list := c.page(t, byList)
	byID, _ := c.create(t, c.agentTok, strings.Replace(body, `"hosts":["`+host+`"]`, `"host_id":"`+host+`"`, 1))
	single := c.page(t, byID)
	a, _ := json.Marshal(list)
	b, _ := json.Marshal(single)
	if string(a) != string(b) {
		t.Fatalf("list of one:\n%s\nhost_id:\n%s", a, b)
	}
	if _, has := single["hosts"]; has || single["host_id"] != host {
		t.Fatalf("page %s", b)
	}
	keys := []string{}
	for k := range single["steps"].([]any)[1].(map[string]any) {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if strings.Join(keys, " ") != "detail error_code id message now project state step" || stepIDs(t, single)[1] != "host_access" {
		t.Fatalf("step keys %v", keys)
	}
}

func TestSetupRequestHostsPage(t *testing.T) {
	c := newSetupCast(t, managedPrograms(policyBase))
	arm := c.fleet(t, 1, nil)[0]
	ctx := context.Background()
	id, _ := c.create(t, c.agentTok, onHosts(map[string]any{"name": "New"}, []string{arm.sc.host.ID.String(), c.sc.host.ID.String()}, map[string]any{"access": "deploy"}))
	if _, err := c.w.mem.SetProjectProtected(ctx, c.sc.project.ID, true, c.w.now); err != nil {
		t.Fatal(err)
	}
	c.call(t, c.ownerTok, http.MethodPatch, "/v1/hosts/"+arm.sc.host.ID.String(), `{"name":"arm-prod"}`, http.StatusOK, "ok")
	page := c.page(t, id)
	if page["host"] != nil {
		t.Fatalf("host %v", page["host"])
	}
	hosts := page["hosts"].([]any)
	first, used := hosts[0].(map[string]any), hosts[1].(map[string]any)
	if first["name"] != "arm-prod" || first["asked_name"] != "arm-1" || len(first["projects"].([]any)) != 0 || first["guarded"] != nil {
		t.Fatalf("renamed %v", first)
	}
	projects := used["projects"].([]any)
	if used["status"] != "online" || used["guarded"] != "Proj" || len(projects) != 1 {
		t.Fatalf("used %v", used)
	}
	if p := projects[0].(map[string]any); p["name"] != "Proj" || p["level"] != "deploy" || p["protected"] != true {
		t.Fatalf("project %v", p)
	}
}

// One guarded host among several is enough to ask for the passkey, before any
// step runs; without that host nothing is asked.
func TestSetupRequestHostsGuard(t *testing.T) {
	g := newGuardWorld(t)
	org := g.sc.project.OrgID
	arm := joinHost(t, g.world, org, g.owner.ID, "arm-1").sc.host.ID.String()
	agent, _ := g.connect(t, g.owner.ID, "claude", g.at)
	create := func(name string) (string, []string) {
		env := objectPayload(t, func() envelope {
			status, env := g.do(agent, http.MethodPost, "/v1/orgs/"+org.String()+"/setup-requests",
				onHosts(map[string]any{"name": name}, []string{arm, g.sc.host.ID.String()}, map[string]any{"access": "deploy"}))
			if status != http.StatusCreated {
				t.Fatalf("create %d %+v", status, env)
			}
			return env
		}())
		return env["request_id"].(string), stepIDs(t, env)
	}
	id, steps := create("First")
	approve := func(tok, id string, steps ...string) (int, envelope) {
		return g.do(tok, http.MethodPost, "/v1/setup-requests/"+id+"/approve", approveBody(steps...))
	}
	tok := g.token(g.owner.ID)
	if status, env := approve(tok, id, steps...); status != http.StatusForbidden || env.Code != "step_up_required" {
		t.Fatalf("without a check %d %+v", status, env)
	}
	if n := len(auditsOf(&hfCast{w: g.world}, audit.ActionProjectCreate)); n != 0 {
		t.Fatal("a step ran before the check")
	}
	if status, env := approve(g.checked(t, g.owner.ID), id, steps...); status != http.StatusOK || strings.Count(stepStates(t, objectPayload(t, env)), "=done") != 3 {
		t.Fatalf("with a check %d %+v", status, env)
	}
	id, steps = create("Second")
	if status, env := approve(tok, id, steps[:2]...); status != http.StatusOK || stepStates(t, objectPayload(t, env)) != "create_project=done host_access=done host_access=skipped" {
		t.Fatalf("without the guarded host %d %+v", status, env)
	}
}
