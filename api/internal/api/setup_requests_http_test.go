package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/hostpolicy"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Setup requests (api-v1 v1.76, docs/spec-setup-requests.md).

type setupCast struct {
	*hfCast
	org      string // /v1/orgs/<org id>
	agentTok string // owner, api_delegated
	domain   store.OrgDomain
}

func newSetupCast(t *testing.T, programs map[string]any) *setupCast {
	t.Helper()
	c := newPolicyCast(t, programs)
	c.w.srv.ConsoleOrigin = "http://console.test/"
	ctx := context.Background()
	d, err := c.w.mem.CreateOrgDomain(ctx, c.sc.project.OrgID, "tutored.app", strings.Repeat("t", 43), c.owner.ID, c.w.now)
	if err != nil {
		t.Fatal(err)
	}
	if d, err = c.w.mem.MarkDomainVerified(ctx, c.sc.project.OrgID, d.ID, c.w.now); err != nil {
		t.Fatal(err)
	}
	return &setupCast{
		hfCast: c, org: "/v1/orgs/" + c.sc.project.OrgID.String(),
		agentTok: tokenKind(t, c.w, c.owner.ID, store.KindDelegated), domain: d,
	}
}

// fullBody proposes the four steps for a new project Tutored Ops.
func (c *setupCast) fullBody() string {
	b, _ := json.Marshal(map[string]any{
		"project": map[string]any{"name": "Tutored Ops"},
		"host_id": c.sc.host.ID.String(),
		"access":  "deploy",
		"policy":  map[string]any{"project": true, "images": []string{"ghcr.io/binartist/ttd-ops"}},
		"domain":  map[string]any{"domain_id": c.domain.ID.String(), "pattern": "ops"},
		"reason":  "Deploy Tutored Ops to pi4",
	})
	return string(b)
}

func (c *setupCast) call(t *testing.T, tok, method, path, body string, want int, code string) envelope {
	t.Helper()
	status, env := c.w.do(tok, method, path, body)
	if status != want || env.Code != code {
		t.Fatalf("%s %s: %d %s %q, want %d %s", method, path, status, env.Code, env.Msg, want, code)
	}
	return env
}

// create proposes body as tok and returns the request id.
func (c *setupCast) create(t *testing.T, tok, body string) (string, map[string]any) {
	t.Helper()
	got := objectPayload(t, c.call(t, tok, http.MethodPost, c.org+"/setup-requests", body, http.StatusCreated, "ok"))
	id, _ := got["request_id"].(string)
	if !requestIDPattern.MatchString(id) || got["url"] != "http://console.test/setup/"+id {
		t.Fatalf("create %v", got)
	}
	return id, got
}

func stepStates(t *testing.T, payload map[string]any) string {
	t.Helper()
	steps, _ := payload["steps"].([]any)
	parts := make([]string, 0, len(steps))
	for _, s := range steps {
		m := s.(map[string]any)
		parts = append(parts, m["step"].(string)+"="+m["state"].(string))
	}
	return strings.Join(parts, " ")
}

func approveBody(steps ...string) string {
	b, _ := json.Marshal(map[string]any{"steps": steps})
	return string(b)
}

var allSetupSteps = []string{store.StepCreateProject, store.StepHostAccess, store.StepDomain, store.StepHostPolicy}

func TestSetupRequestApproveAll(t *testing.T) {
	c := newSetupCast(t, managedPrograms(policyBase, "ghcr.io/acme/*"))
	id, created := c.create(t, c.agentTok, c.fullBody())
	if got := stepStates(t, created); got != "create_project=proposed host_access=proposed domain=proposed host_policy=proposed" {
		t.Fatalf("steps %s", got)
	}
	// The agent reads its request; the page, approve and decline are the person's.
	got := objectPayload(t, c.call(t, c.agentTok, http.MethodGet, "/v1/setup-requests/"+id, "", http.StatusOK, "ok"))
	if got["state"] != "pending" || got["project_id"] != nil || got["project_name"] != "Tutored Ops" || got["reason"] != "Deploy Tutored Ops to pi4" {
		t.Fatalf("read %v", got)
	}
	c.call(t, c.agentTok, http.MethodGet, "/v1/setup-requests/"+id+"/page", "", http.StatusForbidden, "forbidden")
	c.call(t, c.agentTok, http.MethodPost, "/v1/setup-requests/"+id+"/approve", approveBody(allSetupSteps...), http.StatusForbidden, "forbidden")

	page := objectPayload(t, c.call(t, c.ownerTok, http.MethodGet, "/v1/setup-requests/"+id+"/page", "", http.StatusOK, "ok"))
	if page["org_name"] == "" || page["project_slug"] != "tutored-ops" || page["host"].(map[string]any)["status"] != "online" {
		t.Fatalf("page %v", page)
	}
	policy := page["steps"].([]any)[3].(map[string]any)
	now := policy["now"].(map[string]any)
	adds := now["adds"].(map[string]any)
	if now["can_run"] != true || now["managed"] != true || len(adds["images"].([]any)) != 1 || adds["projects"].([]any)[0] != "tutored-ops" {
		t.Fatalf("policy now %v", now)
	}
	domain := page["steps"].([]any)[2].(map[string]any)["now"].(map[string]any)
	if domain["name"] != "ops.tutored.app" {
		t.Fatalf("domain now %v", domain)
	}

	got = objectPayload(t, c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id+"/approve", approveBody(allSetupSteps...), http.StatusOK, "ok"))
	if s := stepStates(t, got); s != "create_project=done host_access=done domain=done host_policy=done" || got["state"] != "approved" || got["project_id"] == nil {
		t.Fatalf("approve %s %v", s, got)
	}
	projectID := uuid.MustParse(got["project_id"].(string))
	ctx := context.Background()
	proj, err := c.w.mem.GetProject(ctx, projectID)
	if err != nil || proj.Slug != "tutored-ops" || proj.OrgID != c.sc.project.OrgID {
		t.Fatalf("project %+v %v", proj, err)
	}
	if level, _ := c.w.srv.currentAccess(ctx, c.sc.host.ID, projectID); level != "deploy" {
		t.Fatalf("access %q", level)
	}
	d, _ := c.w.mem.GetOrgDomain(ctx, c.sc.project.OrgID, c.domain.ID)
	if !hasAssignment(d, projectID, "ops") {
		t.Fatalf("domain rows %+v", d.Assignments)
	}
	specs := c.taskSpecs()
	if len(specs) != 1 || specs[0]["base_hash"] != policyBase {
		t.Fatalf("specs %v", specs)
	}
	b, _ := json.Marshal(specs[0])
	if !strings.Contains(string(b), `"projects":["proj","tutored-ops"]`) || !strings.Contains(string(b), `"images":["ghcr.io/acme/*","ghcr.io/binartist/ttd-ops"]`) {
		t.Fatalf("policy spec %s", b)
	}
	// Each step wrote its usual row, marked as done by this request.
	for _, action := range []string{audit.ActionProjectCreate, audit.ActionHostAccessGrant, audit.ActionDomainAssign, audit.ActionHostPolicyApply} {
		rows := auditsOf(c.hfCast, action)
		if len(rows) != 1 || !strings.Contains(string(rows[0].Detail), `"via":"setup_request"`) || !strings.Contains(string(rows[0].Detail), `"setup_request":"`) {
			t.Fatalf("%s rows %+v", action, rows)
		}
	}
	if rows := auditsOf(c.hfCast, audit.ActionSetupRequestCreate); len(rows) != 1 || rows[0].Via != audit.ViaMCP || strings.Contains(string(rows[0].Detail), id) {
		t.Fatalf("create audit %+v", rows)
	}
	if rows := auditsOf(c.hfCast, audit.ActionSetupRequestApprove); len(rows) != 1 || rows[0].Decision != audit.DecisionAllowed {
		t.Fatalf("approve audit %+v", rows)
	}
	// Approved is final.
	c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id+"/approve", approveBody(allSetupSteps...), http.StatusConflict, "conflict")
	c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id+"/decline", "", http.StatusConflict, "conflict")
	if got := objectPayload(t, c.call(t, c.agentTok, http.MethodGet, "/v1/setup-requests/"+id, "", http.StatusOK, "ok")); got["state"] != "approved" || got["done_at"] == nil {
		t.Fatalf("read after %v", got)
	}
}

func TestSetupRequestAlreadyTrue(t *testing.T) {
	c := newSetupCast(t, managedPrograms(policyBase, "ghcr.io/acme/*"))
	// The scene's project already has deploy access and is in the policy.
	body := `{"project":{"id":"` + c.sc.project.ID.String() + `"},"host_id":"` + c.sc.host.ID.String() + `","access":"metrics","policy":{"project":true,"images":["ghcr.io/acme/*"]}}`
	got := objectPayload(t, c.call(t, c.agentTok, http.MethodPost, c.org+"/setup-requests", body, http.StatusOK, "ok"))
	if got["request_id"] != nil || got["url"] != nil || stepStates(t, got) != "host_access=already host_policy=already" {
		t.Fatalf("all already %v", got)
	}
	if rows := auditsOf(c.hfCast, audit.ActionSetupRequestCreate); len(rows) != 0 {
		t.Fatalf("audited %+v", rows)
	}
	// One step left: the domain.
	body = `{"project":{"id":"` + c.sc.project.ID.String() + `"},"host_id":"` + c.sc.host.ID.String() + `","access":"deploy","domain":{"domain_id":"` + c.domain.ID.String() + `","pattern":"@"}}`
	_, created := c.create(t, c.agentTok, body)
	if s := stepStates(t, created); s != "host_access=already domain=proposed" {
		t.Fatalf("steps %s", s)
	}
}

func TestSetupRequestCreateRefusals(t *testing.T) {
	c := newSetupCast(t, managedPrograms(policyBase))
	host := c.sc.host.ID.String()
	ctx := context.Background()
	other, err := seedProject(ctx, c.w.mem, c.w.mem.PersonalOrg(c.sc.extra.ID), c.sc.extra.ID, "Foreign", "foreign", c.w.now)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := c.w.mem.CreateOrgDomain(ctx, c.sc.project.OrgID, "pending.example", strings.Repeat("p", 43), c.owner.ID, c.w.now)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, body string
		want       int
		code       string
	}{
		{"no project", `{"host_id":"` + host + `","access":"deploy"}`, 400, "bad_request"},
		{"id and name", `{"project":{"id":"` + c.sc.project.ID.String() + `","name":"X"}}`, 400, "bad_request"},
		{"project by id alone", `{"project":{"id":"` + c.sc.project.ID.String() + `"}}`, 400, "bad_request"},
		{"another org's project", `{"project":{"id":"` + other.ID.String() + `"},"host_id":"` + host + `","access":"deploy"}`, 404, "not_found"},
		{"unknown host", `{"project":{"name":"New"},"host_id":"` + uuid.NewString() + `","access":"deploy"}`, 404, "not_found"},
		{"access without host", `{"project":{"name":"New"},"access":"deploy"}`, 400, "bad_request"},
		{"bad level", `{"project":{"name":"New"},"host_id":"` + host + `","access":"admin"}`, 400, "bad_request"},
		{"reserved slug", `{"project":{"name":"Edge"}}`, 400, "bad_request"},
		{"taken slug", `{"project":{"name":"Proj"}}`, 409, "conflict"},
		{"bad image", `{"project":{"name":"New"},"host_id":"` + host + `","policy":{"images":["ghcr.io/Bad"]}}`, 400, "bad_request"},
		{"too many images", `{"project":{"name":"New"},"host_id":"` + host + `","policy":{"images":["a.io/a","a.io/b","a.io/c","a.io/d","a.io/e","a.io/f","a.io/g","a.io/h","a.io/i"]}}`, 400, "bad_request"},
		{"unverified domain", `{"project":{"name":"New"},"domain":{"domain_id":"` + pending.ID.String() + `","pattern":"@"}}`, 400, "bad_request"},
		{"bad pattern", `{"project":{"name":"New"},"domain":{"domain_id":"` + c.domain.ID.String() + `","pattern":"a b"}}`, 400, "bad_request"},
		{"unknown key", `{"project":{"name":"New"},"remove":true}`, 400, "bad_request"},
		{"reason with a line break", `{"project":{"name":"New"},"reason":"a\nb"}`, 400, "bad_request"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c.call(t, c.agentTok, http.MethodPost, c.org+"/setup-requests", tc.body, tc.want, tc.code)
		})
	}
	// Only org owners and admins may propose; a project admin who is a plain member may not.
	c.call(t, c.projTok, http.MethodPost, c.org+"/setup-requests", `{"project":{"name":"New"}}`, http.StatusForbidden, "forbidden")
	c.call(t, c.memberTok, http.MethodPost, c.org+"/setup-requests", `{"project":{"name":"New"}}`, http.StatusForbidden, "forbidden")
	// No console address, no link.
	c.w.srv.ConsoleOrigin = ""
	c.call(t, c.agentTok, http.MethodPost, c.org+"/setup-requests", `{"project":{"name":"New"}}`, http.StatusServiceUnavailable, "unavailable")
}

func TestSetupRequestOnlyRequester(t *testing.T) {
	c := newSetupCast(t, managedPrograms(policyBase))
	id, _ := c.create(t, c.agentTok, `{"project":{"name":"New"}}`)
	// Another org admin, and anyone else, sees nothing.
	for _, tok := range []string{c.adminTok, c.memberTok, c.extraTok} {
		c.call(t, tok, http.MethodGet, "/v1/setup-requests/"+id, "", http.StatusNotFound, "not_found")
		c.call(t, tok, http.MethodGet, "/v1/setup-requests/"+id+"/page", "", http.StatusNotFound, "not_found")
		c.call(t, tok, http.MethodPost, "/v1/setup-requests/"+id+"/approve", approveBody(store.StepCreateProject), http.StatusNotFound, "not_found")
	}
	// The org admin's own request stops working once they are demoted.
	adminID := c.w.user("orgadmin@ex.com", "OrgAdmin").ID
	adminAgent := tokenKind(t, c.w, adminID, store.KindDelegated)
	aid, _ := c.create(t, adminAgent, `{"project":{"name":"Other"}}`)
	if _, err := c.w.mem.UpdateOrgMemberRole(context.Background(), c.sc.project.OrgID, adminID, store.OrgRoleMember, time.Now()); err != nil {
		t.Fatal(err)
	}
	c.call(t, c.adminTok, http.MethodGet, "/v1/setup-requests/"+aid+"/page", "", http.StatusNotFound, "not_found")
	c.call(t, c.adminTok, http.MethodPost, "/v1/setup-requests/"+aid+"/approve", approveBody(store.StepCreateProject), http.StatusNotFound, "not_found")
	// A malformed id is not_found; the agent read takes no handle.
	c.call(t, c.agentTok, http.MethodGet, "/v1/setup-requests/nope", "", http.StatusNotFound, "not_found")
}

func TestSetupRequestFailThenRetry(t *testing.T) {
	// The host is offline: the steps before the policy run, the policy fails.
	c := newSetupCast(t, nil)
	id, _ := c.create(t, c.agentTok, c.fullBody())
	page := objectPayload(t, c.call(t, c.ownerTok, http.MethodGet, "/v1/setup-requests/"+id+"/page", "", http.StatusOK, "ok"))
	if now := page["steps"].([]any)[3].(map[string]any)["now"].(map[string]any); now["can_run"] != false || !strings.Contains(now["reason"].(string), "offline") {
		t.Fatalf("policy now %v", now)
	}
	got := objectPayload(t, c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id+"/approve", approveBody(allSetupSteps...), http.StatusOK, "ok"))
	if s := stepStates(t, got); s != "create_project=done host_access=done domain=done host_policy=failed" || got["state"] != "pending" {
		t.Fatalf("first approve %s %v", s, got)
	}
	failed := got["steps"].([]any)[3].(map[string]any)
	if failed["error_code"] != "host_offline" {
		t.Fatalf("failed step %v", failed)
	}
	// Back online: approve again runs only the failed step.
	c.connect(t, managedPrograms(policyBase))
	got = objectPayload(t, c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id+"/approve", approveBody(allSetupSteps...), http.StatusOK, "ok"))
	if s := stepStates(t, got); s != "create_project=done host_access=done domain=done host_policy=done" || got["state"] != "approved" {
		t.Fatalf("retry %s %v", s, got)
	}
	for _, action := range []string{audit.ActionProjectCreate, audit.ActionHostAccessGrant, audit.ActionDomainAssign} {
		if rows := auditsOf(c.hfCast, action); len(rows) != 1 {
			t.Fatalf("%s ran %d times", action, len(rows))
		}
	}
}

func TestSetupRequestNeedsRoot(t *testing.T) {
	c := newSetupCast(t, allowPrograms(false))
	id, _ := c.create(t, c.agentTok, c.fullBody())
	page := objectPayload(t, c.call(t, c.ownerTok, http.MethodGet, "/v1/setup-requests/"+id+"/page", "", http.StatusOK, "ok"))
	now := page["steps"].([]any)[3].(map[string]any)["now"].(map[string]any)
	if now["can_run"] != false || !strings.Contains(now["snippet"].(string), `projects = ["tutored-ops"]`) {
		t.Fatalf("policy now %v", now)
	}
	got := objectPayload(t, c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id+"/approve", approveBody(allSetupSteps...), http.StatusOK, "ok"))
	if s := stepStates(t, got); s != "create_project=done host_access=done domain=done host_policy=needs_root" || got["state"] != "approved" {
		t.Fatalf("approve %s %v", s, got)
	}
	detail := got["steps"].([]any)[3].(map[string]any)["detail"].(map[string]any)
	if !strings.Contains(detail["snippet"].(string), `images = ["ghcr.io/binartist/ttd-ops"]`) {
		t.Fatalf("detail %v", detail)
	}
	if len(c.taskSpecs()) != 0 {
		t.Fatal("sent a policy task")
	}
}

func TestSetupRequestUntick(t *testing.T) {
	c := newSetupCast(t, managedPrograms(policyBase))
	id, _ := c.create(t, c.agentTok, c.fullBody())
	// Unticking the domain skips only it.
	got := objectPayload(t, c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id+"/approve",
		approveBody(store.StepCreateProject, store.StepHostAccess, store.StepHostPolicy), http.StatusOK, "ok"))
	if s := stepStates(t, got); s != "create_project=done host_access=done domain=skipped host_policy=done" || got["state"] != "approved" {
		t.Fatalf("approve %s", s)
	}
	// Unticking the project skips every step that needs it.
	id2, _ := c.create(t, c.agentTok, strings.Replace(c.fullBody(), "Tutored Ops", "Second", 1))
	got = objectPayload(t, c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id2+"/approve",
		approveBody(store.StepHostAccess), http.StatusOK, "ok"))
	if s := stepStates(t, got); s != "create_project=skipped host_access=skipped domain=skipped host_policy=skipped" {
		t.Fatalf("approve %s", s)
	}
	c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id2+"/approve", approveBody("delete_host"), http.StatusConflict, "conflict")
	id3, _ := c.create(t, c.agentTok, strings.Replace(c.fullBody(), "Tutored Ops", "Third", 1))
	c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id3+"/approve", approveBody("delete_host"), http.StatusBadRequest, "bad_request")
}

func TestSetupRequestDeclineReplaceExpire(t *testing.T) {
	c := newSetupCast(t, managedPrograms(policyBase))
	first, _ := c.create(t, c.agentTok, c.fullBody())
	// Asking again for the same project and host replaces the first link.
	second, _ := c.create(t, c.agentTok, c.fullBody())
	if got := objectPayload(t, c.call(t, c.agentTok, http.MethodGet, "/v1/setup-requests/"+first, "", http.StatusOK, "ok")); got["state"] != "expired" {
		t.Fatalf("first %v", got["state"])
	}
	c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+first+"/approve", approveBody(allSetupSteps...), http.StatusConflict, "conflict")
	// The console's Requests page lists the open one.
	list := objectPayload(t, c.call(t, c.ownerTok, http.MethodGet, "/v1/me/requests", "", http.StatusOK, "ok"))
	items := list["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("items %v", items)
	}
	item := items[0].(map[string]any)
	if item["type"] != "setup" || item["project_id"] != nil || item["project_name"] != "Tutored Ops" || item["subject"] != "pi4" {
		t.Fatalf("item %v", item)
	}
	// The page takes the handle.
	c.call(t, c.ownerTok, http.MethodGet, "/v1/setup-requests/h-"+item["handle"].(string)+"/page", "", http.StatusOK, "ok")
	c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+second+"/decline", "", http.StatusOK, "ok")
	if got := objectPayload(t, c.call(t, c.agentTok, http.MethodGet, "/v1/setup-requests/"+second, "", http.StatusOK, "ok")); got["state"] != "declined" {
		t.Fatalf("second %v", got["state"])
	}
	if rows := auditsOf(c.hfCast, audit.ActionSetupRequestDecline); len(rows) != 1 {
		t.Fatalf("decline audit %+v", rows)
	}
	// 24 hours later a pending request has expired.
	third, _ := c.create(t, c.agentTok, strings.Replace(c.fullBody(), "Tutored Ops", "Third", 1))
	later := c.w.now.Add(store.SetupRequestTTL)
	c.w.srv.Now = func() time.Time { return later }
	c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+third+"/approve", approveBody(allSetupSteps...), http.StatusConflict, "conflict")
	if got := objectPayload(t, c.call(t, c.agentTok, http.MethodGet, "/v1/setup-requests/"+third, "", http.StatusOK, "ok")); got["state"] != "expired" {
		t.Fatalf("third %v", got["state"])
	}
}

func TestSetupRequestPolicyAddOnly(t *testing.T) {
	cur := hostpolicy.Policy{Edge: true, Images: []string{"ghcr.io/acme/*"}, Projects: []string{"proj"}}
	next := policyNext(cur, store.SetupStep{Step: store.StepHostPolicy, Project: true, Images: []string{"ghcr.io/acme/*", "ghcr.io/o/n"}}, []string{"new"})
	change := policyAdd(cur, store.SetupStep{Step: store.StepHostPolicy, Project: true, Images: []string{"ghcr.io/o/n"}}, []string{"new"})
	if !next.Edge || strings.Join(next.Images, ",") != "ghcr.io/acme/*,ghcr.io/o/n" || strings.Join(next.Projects, ",") != "proj,new" {
		t.Fatalf("next %+v", next)
	}
	if len(change.ImagesRemoved) != 0 || len(change.ProjectsRemoved) != 0 || change.EdgeFrom != change.EdgeTo {
		t.Fatalf("change %+v", change)
	}
	for p, wide := range map[string]bool{"ghcr.io/*": true, "ghcr.io/app": true, "ghcr.io/acme/*": true, "ghcr.io/acme/app": false} {
		if widePattern(p) != wide {
			t.Fatalf("widePattern(%s) = %v", p, !wide)
		}
	}
}

// DD tb70: Decline while an approval of the same request runs answers
// conflict, so the request never reads declined after its steps ran.
func TestSetupRequestDeclineWhileApproving(t *testing.T) {
	c := newSetupCast(t, managedPrograms(policyBase))
	id, _ := c.create(t, c.agentTok, c.fullBody())
	hash, _ := requestHash(id, false)
	if !c.w.srv.setupRuns.begin(hash) {
		t.Fatal("begin")
	}
	c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id+"/decline", "", http.StatusConflict, "conflict")
	c.w.srv.setupRuns.end(hash)
	if got := objectPayload(t, c.call(t, c.agentTok, http.MethodGet, "/v1/setup-requests/"+id, "", http.StatusOK, "ok")); got["state"] != "pending" {
		t.Fatalf("state %v", got["state"])
	}
	// Once the approval is over, Decline works.
	c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id+"/decline", "", http.StatusOK, "ok")
}

// failSaveStore fails SaveSetupRequest from its failFrom-th call on.
type failSaveStore struct {
	store.Store
	calls, failFrom int
}

func (f *failSaveStore) SaveSetupRequest(ctx context.Context, hash []byte, userID uuid.UUID, projects []store.SetupProject, steps []store.SetupStep, approved bool, at time.Time) error {
	f.calls++
	if f.calls >= f.failFrom {
		return errors.New("save failed")
	}
	return f.Store.SaveSetupRequest(ctx, hash, userID, projects, steps, approved, at)
}

// DD tb70: each step's result is kept as it runs, so a save that fails
// later does not lose a created project, and a retry does not try to
// create it again (the slug would be taken).
func TestSetupRequestKeepsStepResults(t *testing.T) {
	c := newSetupCast(t, managedPrograms(policyBase))
	id, _ := c.create(t, c.agentTok, c.fullBody())
	wrapped := &failSaveStore{Store: c.w.srv.Store, failFrom: 2}
	c.w.srv.Store = wrapped
	status, _ := c.w.do(c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id+"/approve", approveBody(allSetupSteps...))
	if status == http.StatusOK {
		t.Fatal("approve answered ok although a save failed")
	}
	c.w.srv.Store = wrapped.Store
	got := objectPayload(t, c.call(t, c.agentTok, http.MethodGet, "/v1/setup-requests/"+id, "", http.StatusOK, "ok"))
	if s := stepStates(t, got); !strings.HasPrefix(s, "create_project=done") || got["project_id"] == nil || got["state"] != "pending" {
		t.Fatalf("after failed save %s %v", s, got)
	}
	// The retry runs the rest and does not create the project again. The
	// access grant ran before the failed save, so it now reads already.
	got = objectPayload(t, c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id+"/approve", approveBody(allSetupSteps...), http.StatusOK, "ok"))
	if s := stepStates(t, got); s != "create_project=done host_access=already domain=done host_policy=done" || got["state"] != "approved" {
		t.Fatalf("retry %s %v", s, got)
	}
	if rows := auditsOf(c.hfCast, audit.ActionProjectCreate); len(rows) != 1 {
		t.Fatalf("project created %d times", len(rows))
	}
}

// several proposes four steps for each of the named projects (api-v1
// v1.100): the policy step is one for all.
func (c *setupCast) several(names ...string) string {
	projects := []map[string]any{}
	for _, name := range names {
		projects = append(projects, map[string]any{"name": name, "domain": map[string]any{"pattern": store.Slug(name)}})
	}
	b, _ := json.Marshal(map[string]any{
		"projects": projects, "host_id": c.sc.host.ID.String(), "access": "deploy",
		"policy": map[string]any{"project": true, "images": []string{"ghcr.io/acme/demo"}, "edge": true},
		"domain": map[string]any{"domain_id": c.domain.ID.String()},
	})
	return string(b)
}

func stepIDs(t *testing.T, payload map[string]any) []string {
	t.Helper()
	var ids []string
	for _, s := range payload["steps"].([]any) {
		ids = append(ids, s.(map[string]any)["id"].(string))
	}
	return ids
}

func TestSetupRequestSeveralProjects(t *testing.T) {
	c := newSetupCast(t, managedPrograms(policyBase, "ghcr.io/acme/*"))
	id, created := c.create(t, c.agentTok, c.several("Demo S01", "Demo S02"))
	ids := stepIDs(t, created)
	want := "create_project:demo-s01 create_project:demo-s02 host_access:demo-s01 host_access:demo-s02 domain:demo-s01 domain:demo-s02 host_policy"
	if strings.Join(ids, " ") != want {
		t.Fatalf("ids %v", ids)
	}
	page := objectPayload(t, c.call(t, c.ownerTok, http.MethodGet, "/v1/setup-requests/"+id+"/page", "", http.StatusOK, "ok"))
	if page["project_id"] != nil || page["project_name"] != "" || page["project_slug"] != "" || len(page["projects"].([]any)) != 2 {
		t.Fatalf("page %v", page)
	}
	policy := page["steps"].([]any)[6].(map[string]any)
	adds, _ := json.Marshal(policy["now"].(map[string]any)["adds"])
	if policy["project"] != nil || string(adds) != `{"edge":true,"images":["ghcr.io/acme/demo"],"projects":["demo-s01","demo-s02"]}` {
		t.Fatalf("policy %v adds %s", policy, adds)
	}
	if first := page["steps"].([]any)[0].(map[string]any); first["project"] != "demo-s01" || first["step"] != "create_project" {
		t.Fatalf("first %v", first)
	}
	// A bare step name is not an id here.
	c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id+"/approve", approveBody("host_access"), http.StatusBadRequest, "bad_request")

	got := objectPayload(t, c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id+"/approve", approveBody(ids...), http.StatusOK, "ok"))
	if s := stepStates(t, got); strings.Count(s, "=done") != 7 || got["state"] != "approved" {
		t.Fatalf("approve %s", s)
	}
	for i, slug := range []string{"demo-s01", "demo-s02"} {
		pid := uuid.MustParse(got["projects"].([]any)[i].(map[string]any)["project_id"].(string))
		if level, _ := c.w.srv.currentAccess(context.Background(), c.sc.host.ID, pid); level != "deploy" {
			t.Fatalf("%s access %q", slug, level)
		}
		d, _ := c.w.mem.GetOrgDomain(context.Background(), c.sc.project.OrgID, c.domain.ID)
		if !hasAssignment(d, pid, slug) {
			t.Fatalf("%s domain rows %+v", slug, d.Assignments)
		}
	}
	// One policy change for both.
	specs := c.taskSpecs()
	if len(specs) != 1 {
		t.Fatalf("%d policy tasks, want 1", len(specs))
	}
	if b, _ := json.Marshal(specs[0]); !strings.Contains(string(b), `"projects":["proj","demo-s01","demo-s02"]`) {
		t.Fatalf("policy spec %s", b)
	}
	if rows := auditsOf(c.hfCast, audit.ActionSetupRequestApprove); len(rows) != 1 || rows[0].ProjectID != nil || !strings.Contains(string(rows[0].Detail), "host_access:demo-s02") {
		t.Fatalf("approve audit %+v", rows)
	}
}

func TestSetupRequestSeveralUntick(t *testing.T) {
	c := newSetupCast(t, managedPrograms(policyBase))
	id, created := c.create(t, c.agentTok, c.several("Demo S01", "Demo S02"))
	// Leaving one project out leaves out its access, its name and its policy line.
	var ticked []string
	for _, step := range stepIDs(t, created) {
		if step != "create_project:demo-s01" {
			ticked = append(ticked, step)
		}
	}
	got := objectPayload(t, c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id+"/approve", approveBody(ticked...), http.StatusOK, "ok"))
	if s := stepStates(t, got); s != "create_project=skipped create_project=done host_access=skipped host_access=done domain=skipped domain=done host_policy=done" {
		t.Fatalf("approve %s", s)
	}
	if b, _ := json.Marshal(c.taskSpecs()[0]); !strings.Contains(string(b), `"projects":["proj","demo-s02"]`) {
		t.Fatalf("policy spec %s", b)
	}
}

func TestSetupRequestSeveralFailThenRetry(t *testing.T) {
	c := newSetupCast(t, nil)
	id, created := c.create(t, c.agentTok, c.several("Demo S01", "Demo S02"))
	ids := stepIDs(t, created)
	got := objectPayload(t, c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id+"/approve", approveBody(ids...), http.StatusOK, "ok"))
	if s := stepStates(t, got); strings.Count(s, "=done") != 6 || !strings.HasSuffix(s, "host_policy=failed") || got["state"] != "pending" {
		t.Fatalf("first %s", s)
	}
	c.connect(t, managedPrograms(policyBase))
	got = objectPayload(t, c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id+"/approve", approveBody(ids...), http.StatusOK, "ok"))
	if s := stepStates(t, got); strings.Count(s, "=done") != 7 || got["state"] != "approved" {
		t.Fatalf("retry %s", s)
	}
	if rows := auditsOf(c.hfCast, audit.ActionProjectCreate); len(rows) != 2 {
		t.Fatalf("created %d projects", len(rows))
	}
}

// Slugs are unique across organizations, so creating one project can number its
// slug to the one another project of the request would get. The step ids stay
// those of the proposal, and the other project is numbered in its turn.
func TestSetupRequestSeveralSlugNumbered(t *testing.T) {
	c := newSetupCast(t, managedPrograms(policyBase))
	other := c.w.mem.PersonalOrg(c.sc.extra.ID)
	if _, err := seedProject(context.Background(), c.w.mem, other, c.sc.extra.ID, "Demo A", "demo-a", c.w.now); err != nil {
		t.Fatal(err)
	}
	id, created := c.create(t, c.agentTok, c.several("Demo A", "Demo A 2"))
	ids := stepIDs(t, created)
	get := func() map[string]any {
		t.Helper()
		page := objectPayload(t, c.call(t, c.ownerTok, http.MethodGet, "/v1/setup-requests/"+id+"/page", "", http.StatusOK, "ok"))
		if got := stepIDs(t, page); strings.Join(got, " ") != strings.Join(ids, " ") {
			t.Fatalf("ids changed: %v, proposed %v", got, ids)
		}
		return page
	}
	// The second project fails once: the page stays whole, and leaving it out
	// takes out its own policy line and no other.
	hash, _ := requestHash(id, true)
	req, err := c.w.mem.GetSetupRequest(context.Background(), hash)
	if err != nil {
		t.Fatal(err)
	}
	made, err := seedProject(context.Background(), c.w.mem, c.sc.project.OrgID, c.owner.ID, "Demo A", "demo-a", c.w.now)
	if err != nil {
		t.Fatal(err)
	}
	req.Projects[0].ID, req.Projects[0].Slug, req.Steps[0].State = made.ID, made.Slug, store.StepDone
	req.Steps[1].State = store.StepFailed
	if err := c.w.mem.SaveSetupRequest(context.Background(), hash, c.owner.ID, req.Projects, req.Steps, false, c.w.now); err != nil {
		t.Fatal(err)
	}
	page := get()
	second := page["steps"].([]any)[1].(map[string]any)
	if second["now"].(map[string]any)["can_run"] != true || second["project"] != "demo-a-2" {
		t.Fatalf("second %v", second)
	}
	for i, want := range []string{"demo-a", "demo-a-2"} {
		if p := page["projects"].([]any)[i].(map[string]any); p["key"] != want || p["slug"] != "demo-a-2" {
			t.Fatalf("project %d %v", i, p)
		}
	}
	req.Steps[1].State = store.StepSkipped
	if slugs := policySlugs(&req, req.Steps[len(req.Steps)-1]); len(slugs) != 1 || slugs[0] != "demo-a-2" {
		t.Fatalf("policy without the second %v", slugs)
	}

	got := objectPayload(t, c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id+"/approve", approveBody(ids...), http.StatusOK, "ok"))
	if s := stepStates(t, got); strings.Count(s, "=done") != 7 || got["state"] != "approved" {
		t.Fatalf("approve %s", s)
	}
	page = get()
	a, b := page["projects"].([]any)[0].(map[string]any), page["projects"].([]any)[1].(map[string]any)
	if a["slug"] != "demo-a-2" || b["slug"] == a["slug"] || b["key"] != "demo-a-2" || a["project_id"] == b["project_id"] {
		t.Fatalf("projects %v %v", a, b)
	}
	if spec, _ := json.Marshal(c.taskSpecs()[0]); !strings.Contains(string(spec), `"projects":["proj","demo-a-2","`+b["slug"].(string)+`"]`) {
		t.Fatalf("policy spec %s", spec)
	}
}

// The same through Approve alone, as an agent and a person would do it.
func TestSetupRequestSeveralSlugNumberedInOneApprove(t *testing.T) {
	c := newSetupCast(t, managedPrograms(policyBase))
	other := c.w.mem.PersonalOrg(c.sc.extra.ID)
	if _, err := seedProject(context.Background(), c.w.mem, other, c.sc.extra.ID, "Demo A", "demo-a", c.w.now); err != nil {
		t.Fatal(err)
	}
	id, created := c.create(t, c.agentTok, c.several("Demo A", "Demo A 2"))
	got := objectPayload(t, c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+id+"/approve", approveBody(stepIDs(t, created)...), http.StatusOK, "ok"))
	if s := stepStates(t, got); strings.Count(s, "=done") != 7 || got["state"] != "approved" || strings.Join(stepIDs(t, got), " ") != strings.Join(stepIDs(t, created), " ") {
		t.Fatalf("approve %s %v", s, stepIDs(t, got))
	}
}

func TestSetupRequestSeveralRefusals(t *testing.T) {
	c := newSetupCast(t, managedPrograms(policyBase))
	host, dom := c.sc.host.ID.String(), c.domain.ID.String()
	other, err := seedProject(context.Background(), c.w.mem, c.w.mem.PersonalOrg(c.sc.extra.ID), c.sc.extra.ID, "Foreign", "foreign", c.w.now)
	if err != nil {
		t.Fatal(err)
	}
	many := func(n int) string {
		names := make([]string, n)
		for i := range names {
			names[i] = `{"name":"Demo ` + string(rune('a'+i)) + `"}`
		}
		return `[` + strings.Join(names, ",") + `]`
	}
	cases := []struct {
		name, body string
		want       int
		code       string
	}{
		{"project and projects", `{"project":{"name":"A"},"projects":[{"name":"B"}]}`, 400, "bad_request"},
		{"none", `{"projects":[]}`, 400, "bad_request"},
		{"17", `{"projects":` + many(17) + `}`, 400, "bad_request"},
		{"a slug twice", `{"projects":[{"name":"Demo A"},{"name":"demo a"}]}`, 400, "bad_request"},
		{"id and name", `{"projects":[{"name":"A"},{"name":"B","id":"` + c.sc.project.ID.String() + `"}]}`, 400, "bad_request"},
		{"another org's project", `{"projects":[{"name":"A"},{"id":"` + other.ID.String() + `"}]}`, 404, "not_found"},
		{"taken slug", `{"projects":[{"name":"A"},{"name":"Proj"}]}`, 409, "conflict"},
		{"shared pattern", `{"projects":[{"name":"A"},{"name":"B"}],"domain":{"domain_id":"` + dom + `","pattern":"x"}}`, 400, "bad_request"},
		{"no pattern", `{"projects":[{"name":"A"},{"name":"B"}],"domain":{"domain_id":"` + dom + `"}}`, 400, "bad_request"},
		{"pattern without domain", `{"projects":[{"name":"A","domain":{"pattern":"a"}},{"name":"B"}]}`, 400, "bad_request"},
		{"pattern in project", `{"project":{"name":"A","domain":{"pattern":"a"}},"domain":{"domain_id":"` + dom + `","pattern":"a"}}`, 400, "bad_request"},
		{"bad pattern", `{"projects":[{"name":"A","domain":{"pattern":"a b"}},{"name":"B"}],"domain":{"domain_id":"` + dom + `"}}`, 400, "bad_request"},
		{"no pattern in project", `{"project":{"name":"A"},"domain":{"domain_id":"` + dom + `"}}`, 400, "bad_request"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c.call(t, c.agentTok, http.MethodPost, c.org+"/setup-requests", tc.body, tc.want, tc.code)
		})
	}
	// 16 fit; on a host that already allows 20 projects they do not.
	c.create(t, c.agentTok, `{"projects":`+many(16)+`,"host_id":"`+host+`","policy":{"project":true}}`)
	programs := managedPrograms(policyBase)
	slugs := []string{}
	for i := range 20 {
		slugs = append(slugs, "old-"+string(rune('a'+i)))
	}
	programs["projects"] = slugs
	full := newSetupCast(t, programs)
	env := full.call(t, full.agentTok, http.MethodPost, full.org+"/setup-requests", `{"projects":`+many(16)+`,"host_id":"`+full.sc.host.ID.String()+`","policy":{"project":true}}`, http.StatusBadRequest, "bad_request")
	if !strings.Contains(env.Msg, "at most 32 projects") {
		t.Fatalf("msg %q", env.Msg)
	}
}

// One entry in projects reads as a request for one project.
func TestSetupRequestListOfOne(t *testing.T) {
	c := newSetupCast(t, managedPrograms(policyBase))
	id, created := c.create(t, c.agentTok, c.several("Tutored Ops"))
	if ids := stepIDs(t, created); strings.Join(ids, " ") != strings.Join(allSetupSteps, " ") {
		t.Fatalf("ids %v", ids)
	}
	got := objectPayload(t, c.call(t, c.agentTok, http.MethodGet, "/v1/setup-requests/"+id, "", http.StatusOK, "ok"))
	if got["project_name"] != "Tutored Ops" {
		t.Fatalf("read %v", got)
	}
}
