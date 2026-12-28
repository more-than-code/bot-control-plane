package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Accounts, organization members first and a project's visibility (api-v1
// v1.126, docs/spec-personal-spaces.md).

// spaceFX is an organization with one person of each standing on its project,
// which "Organization can view" opens.
type spaceFX struct {
	*world
	sc    scene
	who   map[string]store.User
	token map[string]string
	base  string
}

const (
	spaceImage  = "registry.example.com/shop/web:1.4.2"
	spaceSecret = "tok-in-a-setting"
)

func newSpaceFX(t *testing.T) *spaceFX {
	t.Helper()
	w, ctx := newWorld(t), context.Background()
	f := &spaceFX{world: w, who: map[string]store.User{}, token: map[string]string{}}
	for _, n := range []string{"boss", "lead", "view", "spare", "stranger", "orgadmin", "plain", "outside"} {
		f.who[n] = w.user(n+"@ex.com", "N "+n)
		f.token[n] = w.token(f.who[n].ID)
	}
	f.sc = w.scene(f.who["boss"], f.who["lead"], f.who["view"], f.who["spare"], f.who["stranger"])
	f.base = "/v1/projects/" + f.sc.project.ID.String()
	for n, role := range map[string]string{"orgadmin": store.OrgRoleAdmin, "plain": store.OrgRoleMember} {
		if _, err := seedOrgMember(ctx, w.mem, f.sc.project.OrgID, f.who[n].ID, role, f.who["boss"].ID, w.now); err != nil {
			t.Fatal(err)
		}
	}
	w.mem.SetOutside(f.sc.project.ID, f.who["outside"].ID, "admin")
	for name, grants := range map[string][]store.CatalogGrant{
		"web": {
			{Subject: "role:viewer", Actions: []string{"run", "stop", "restart", "deploy", "logs", "status"}},
			{Subject: "user:" + f.who["plain"].ID.String(), Actions: []string{"run", "deploy", "logs"}},
		},
		"quiet":  {{Subject: "role:viewer", Actions: []string{"status"}}},
		"hidden": {{Subject: "user:" + f.who["plain"].ID.String(), Actions: []string{"run", "deploy", "logs", "status"}}},
	} {
		if _, err := w.mem.CreateCatalogEntry(ctx, f.sc.project.ID, store.CatalogWrite{
			Name: name, Kind: "image", ImageRaw: json.RawMessage(`{"kind":"server","image":"` + spaceImage + `","command":["--key=` + spaceSecret + `"],"env":{"KEY":"` + spaceSecret + `"}}`),
			SpecHash: "h", CommandDisplay: "web --key=" + spaceSecret, Actor: f.who["boss"].ID, At: w.now,
		}); err != nil {
			t.Fatal(err)
		}
		if err := w.mem.ReplaceCatalogGrants(ctx, f.sc.project.ID, name, grants); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f *spaceFX) as(who, method, path, body string) (int, envelope) {
	f.t.Helper()
	return f.do(f.token[who], method, path, body)
}

func (f *spaceFX) want(what string, status int, code string, got int, env envelope) {
	f.t.Helper()
	if got != status || env.Code != code {
		f.t.Errorf("%s: %d %s %q, want %d %s", what, got, env.Code, env.Msg, status, code)
	}
}

func (f *spaceFX) open() {
	f.t.Helper()
	code, env := f.as("lead", http.MethodPut, f.base+"/visibility", `{"visibility":"org_view"}`)
	f.want("a project admin opens the project", http.StatusOK, "ok", code, env)
}

func text(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func answerOf(t *testing.T, env envelope) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(text(t, env.Payload)), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func keys(m map[string]any) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// visibilityRoutes is what the visibility of a project opens. A route joins it
// only with a line in the spec's table.
var visibilityRoutes = []string{
	"GET /v1/projects/{id}",
	"GET /v1/projects/{id}/members",
	"GET /v1/projects/{id}/catalog",
	"GET /v1/projects/{id}/catalog/{name}",
	"POST /v1/projects/{id}/catalog/{name}/logs",
	"POST /v1/projects/{id}/catalog/{name}/status",
	"GET /v1/projects/{id}/catalog/{name}/deploys",
	"GET /v1/projects/{id}/catalog/{name}/deploys/{deploy_id}",
	"GET /v1/projects/{id}/routes",
	"GET /v1/projects/{id}/catalog/{name}/routes",
	"GET /v1/projects/{id}/hosts",
	"GET /v1/projects/{id}/services",
}

// Every route that names a project or a host, as a member of the organization
// without a role: nothing while the project is private, and the list above
// once it is open.
func TestVisibilityOpensOnlyItsRoutes(t *testing.T) {
	f := newSpaceFX(t)
	fill := func(pattern string) (method, path string) {
		method, path, _ = strings.Cut(pattern, " ")
		path = strings.Replace(path, "/v1/projects/{id}", f.base, 1)
		path = strings.Replace(path, "/v1/hosts/{id}", "/v1/hosts/"+f.sc.host.ID.String(), 1)
		path = strings.Replace(path, "/v1/services/{id}", "/v1/services/"+f.sc.svc.ID.String(), 1)
		path = strings.NewReplacer("{name}", "web", "{project_id}", f.sc.project.ID.String(), "{host_id}", f.sc.host.ID.String(),
			"{user_id}", f.who["view"].ID.String()).Replace(path)
		return method, pathParam.ReplaceAllString(path, uuid.NewString()) + "?host_id=" + f.sc.host.ID.String()
	}
	walked := 0
	for _, open := range []bool{false, true} {
		if open {
			f.open()
		}
		for _, rt := range contractRoutes() {
			if !strings.Contains(rt.pattern, "/v1/projects/{id}") && !strings.Contains(rt.pattern, "/v1/hosts/{id}") && !strings.Contains(rt.pattern, "/v1/services/{id}") {
				continue
			}
			walked++
			method, path := fill(rt.pattern)
			body := ""
			if method != http.MethodGet {
				body = `{"host_id":"` + f.sc.host.ID.String() + `"}`
			}
			if strings.HasSuffix(path, "/edge") || strings.Contains(path, "/edge?") {
				body = `{"enabled":true}` // its body is read before the host is
			}
			code, env := f.as("plain", method, path, body)
			gone := code == http.StatusGone
			listed := slices.Contains(visibilityRoutes, rt.pattern)
			switch {
			case !open && code != http.StatusNotFound && !gone:
				t.Errorf("private, %s: %d %s", rt.pattern, code, env.Code)
			case open && listed && (code == http.StatusForbidden || code == http.StatusUnauthorized):
				t.Errorf("open, %s: %d %s, want an answer", rt.pattern, code, env.Code)
			case open && !listed && code != http.StatusForbidden && code != http.StatusNotFound && !gone:
				t.Errorf("open, %s: %d %s, want a refusal", rt.pattern, code, env.Code)
			case open && !listed && strings.Contains(rt.pattern, "/v1/projects/{id}") && code == http.StatusNotFound:
				t.Errorf("open, %s: %d, want forbidden", rt.pattern, code)
			}
			if s := text(t, env.Payload); strings.Contains(s, spaceSecret) || strings.Contains(s, "@ex.com") && !strings.Contains(s, "plain@ex.com") {
				t.Errorf("%s shows a setting or an email: %s", rt.pattern, s)
			}
		}
	}
	if walked < 160 {
		t.Fatalf("walked only %d", walked)
	}
}

func TestVisibilityAnswers(t *testing.T) {
	f := newSpaceFX(t)
	ctx := context.Background()
	entry, err := f.mem.GetCatalogEntry(ctx, f.sc.project.ID, "web")
	if err != nil {
		t.Fatal(err)
	}
	dep, err := f.mem.BeginImageOp(ctx, entry.ID, f.sc.host.ID, "h", f.who["boss"].ID, "console", f.now, f.now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.mem.FinishImageDeploy(ctx, dep.ID, "deployed", nil, nil, f.now); err != nil {
		t.Fatal(err)
	}
	f.open()

	_, env := f.as("plain", http.MethodGet, f.base, "")
	if p := answerOf(t, env); p["role"] != "viewer" || p["via"] != "visibility" || p["visibility"] != "org_view" {
		t.Errorf("project %v", p)
	}
	_, env = f.as("plain", http.MethodGet, f.base+"/catalog", "")
	items := answerOf(t, env)["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("entries %s", text(t, items))
	}
	for _, i := range items {
		e := i.(map[string]any)
		if got := strings.Join(keys(e), ","); got != "id,image,kind,last_deployed_at,limited,my_actions,name" || e["image"] != spaceImage {
			t.Errorf("entry %s: %v", got, e)
		}
		want := map[string]string{"web": `["status","logs"]`, "quiet": `["status"]`}[e["name"].(string)]
		if got := text(t, e["my_actions"]); got != want && got != `["logs","status"]` {
			t.Errorf("%v may %s, want %s", e["name"], got, want)
		}
	}
	// An entry that gives viewers nothing is not there, a grant to the person or not.
	host := f.sc.host.ID.String()
	for _, pattern := range visibilityRoutes {
		method, path, _ := strings.Cut(pattern, " ")
		if !strings.Contains(path, "{name}") {
			continue
		}
		body := ""
		if method == http.MethodPost {
			body = `{"host_id":"` + host + `"}`
		}
		path = strings.NewReplacer("/v1/projects/{id}", f.base, "{deploy_id}", uuid.NewString()).Replace(path) + "?host_id=" + host
		hidden, _ := f.as("plain", method, strings.Replace(path, "{name}", "hidden", 1), body)
		missing, _ := f.as("plain", method, strings.Replace(path, "{name}", "missing", 1), body)
		if hidden != http.StatusNotFound || missing != hidden {
			t.Errorf("%s: %d for an entry that is not for viewers, %d for none", pattern, hidden, missing)
		}
	}
	code, env := f.as("plain", http.MethodPost, f.base+"/catalog/quiet/logs", `{"host_id":"`+f.sc.host.ID.String()+`"}`)
	f.want("logs that viewers do not get", http.StatusForbidden, "forbidden", code, env)
	_, env = f.as("plain", http.MethodGet, f.base+"/catalog/web/deploys?host_id="+f.sc.host.ID.String(), "")
	deploys := answerOf(t, env)["items"].([]any)
	if len(deploys) != 1 || strings.Join(keys(deploys[0].(map[string]any)), ",") != "digest,entry_id,finished_at,host_id,id,limited,outcome,started_at" {
		t.Errorf("deploys %s", text(t, deploys))
	}
	_, env = f.as("plain", http.MethodGet, f.base+"/hosts", "")
	hosts := answerOf(t, env)["items"].([]any)
	if len(hosts) != 1 || strings.Join(keys(hosts[0].(map[string]any)), ",") != "id,limited,name,status" {
		t.Errorf("hosts %s", text(t, hosts))
	}

	// What runs, of the entries for viewers only, and no name, port or check.
	if err := f.mem.SetHostPrograms(ctx, f.sc.host.ID, &store.HostPrograms{Enabled: true, RunAs: []string{"joe"}, Projects: []string{f.sc.project.Slug}}); err != nil {
		t.Fatal(err)
	}
	unit, account := "secret-unit.service", "secretuser"
	found := []store.Discovered{{Name: "loose", Kind: "process", OwnerUser: &account}}
	for _, name := range []string{"web", "hidden"} {
		found = append(found, store.Discovered{Name: name, Kind: "process", Ports: []int{8443}, SystemdUnit: &unit, OwnerUser: &account,
			Owner: &store.DiscoveredOwner{Kind: "image", Project: f.sc.project.Slug, Entry: name}})
	}
	if err := f.mem.UpsertDiscovered(ctx, f.sc.host.ID, found, f.now, true, true); err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string]int{"": 1, "?include=health_checks": 1, "?q=web": 1, "?q=hidden": 0, "?q=" + account: 0} {
		code, env := f.as("plain", http.MethodGet, f.base+"/services"+q, "")
		p := answerOf(t, env)
		rows := p["items"].([]any)
		if code != http.StatusOK || len(rows) != want || p["total"] != float64(want) {
			t.Errorf("services %q: %d %s", q, code, text(t, p))
			continue
		}
		for _, r := range rows {
			row := r.(map[string]any)
			if got := strings.Join(keys(row), ","); got != "catalog_entry,gone_at,health,host_id,host_name,host_status,id,kind,last_seen_at,limited,project_id" || row["catalog_entry"] != "web" {
				t.Errorf("service %s: %v", got, row)
			}
			if got := strings.Join(keys(row["health"].(map[string]any)), ","); got != "status" {
				t.Errorf("health %s", got)
			}
		}
	}
	if _, env := f.as("view", http.MethodGet, f.base+"/services", ""); !strings.Contains(text(t, env.Payload), "8443") {
		t.Errorf("a project viewer reads less than before: %s", text(t, env.Payload))
	}

	// The lists show the project, and nothing else of theirs changes.
	for path, want := range map[string]bool{"/v1/projects": true, "/v1/orgs/" + f.sc.project.OrgID.String() + "/projects": true, "/v1/me": true,
		"/v1/problems": false, "/v1/me/notifications": false, "/v1/hosts": false} {
		code, env := f.as("plain", http.MethodGet, path, "")
		if code == http.StatusNotFound && !want {
			continue
		}
		if got := strings.Contains(text(t, env.Payload), f.sc.project.ID.String()); code != http.StatusOK || got != want {
			t.Errorf("%s: %d, shows the project %v, want %v", path, code, got, want)
		}
	}
	for _, uses := range []func() ([]store.Project, error){
		func() ([]store.Project, error) { return f.mem.ListAllProjects(ctx, f.who["plain"].ID) },
		func() ([]store.Project, error) {
			return f.mem.ListOrgProjects(ctx, f.sc.project.OrgID, f.who["plain"].ID)
		},
	} {
		if list, err := uses(); err != nil || len(list) != 0 {
			t.Errorf("a list that is used without a check has %d projects, %v", len(list), err)
		}
	}
	// Private again: closed at once.
	code, env = f.as("orgadmin", http.MethodPut, f.base+"/visibility", `{"visibility":"private"}`)
	f.want("an organization admin closes it", http.StatusOK, "ok", code, env)
	if code, _ := f.as("plain", http.MethodGet, f.base, ""); code != http.StatusNotFound {
		t.Errorf("after closing: %d", code)
	}
	if !auditHas(f.mem.AllAudits(), audit.ActionProjectVisibility, "allowed", "console") {
		t.Error("the change is not in the audit log")
	}
}

// Whose email each list shows to whom.
func TestMemberListEmails(t *testing.T) {
	f := newSpaceFX(t)
	f.open()
	emails := func(who, path string) string {
		t.Helper()
		code, env := f.as(who, http.MethodGet, path, "")
		if code != http.StatusOK {
			return fmt.Sprint(code)
		}
		var out []string
		for _, i := range answerOf(t, env)["items"].([]any) {
			if e, ok := i.(map[string]any)["email"].(string); ok {
				out = append(out, strings.TrimSuffix(e, "@ex.com"))
			}
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	org, project := "/v1/orgs/"+f.sc.project.OrgID.String()+"/members", f.base+"/members"
	allOrg, allProject := "boss lead orgadmin plain spare view", "boss lead outside spare view"
	for _, c := range []struct{ who, org, project string }{
		{"boss", allOrg, allProject}, {"orgadmin", allOrg, allProject}, {"lead", "lead", allProject},
		{"view", "view", "view"}, {"plain", "plain", ""}, {"outside", "404", "outside"}, {"stranger", "404", "404"},
	} {
		if got := emails(c.who, org); got != c.org {
			t.Errorf("%s in the organization's list sees %q, want %q", c.who, got, c.org)
		}
		if got := emails(c.who, project); got != c.project {
			t.Errorf("%s in the project's list sees %q, want %q", c.who, got, c.project)
		}
	}
}

func TestAddPeople(t *testing.T) {
	f := newSpaceFX(t)
	f.srv.ConsoleOrigin = "http://console.test"
	ctx := context.Background()
	add := func(who, body string) (int, envelope) { return f.as(who, http.MethodPost, f.base+"/members", body) }
	byID := func(n string) string { return `{"user_id":"` + f.who[n].ID.String() + `","role":"viewer"}` }
	for _, c := range []struct {
		what, who, body string
		status          int
		code            string
	}{
		{"a project admin, by a known address", "lead", `{"email":"stranger@ex.com","role":"viewer"}`, 403, "forbidden"},
		{"a project admin, by an unknown address", "lead", `{"email":"nobody@ex.com","role":"viewer"}`, 403, "forbidden"},
		{"an outside admin", "outside", byID("plain"), 403, "forbidden"},
		{"somebody outside, by id", "boss", byID("stranger"), 409, "not_in_org"},
		{"an unknown id", "boss", `{"user_id":"` + uuid.NewString() + `","role":"viewer"}`, 409, "not_in_org"},
		{"somebody with a role", "boss", byID("view"), 409, "already_project_member"},
		{"a viewer", "view", byID("plain"), 403, "forbidden"},
		{"a member without a role", "plain", byID("plain"), 404, "not_found"},
		{"an id and an address", "boss", `{"user_id":"` + f.who["plain"].ID.String() + `","email":"plain@ex.com","role":"viewer"}`, 400, "bad_request"},
	} {
		code, env := add(c.who, c.body)
		f.want(c.what, c.status, c.code, code, env)
	}
	code, env := f.as("lead", http.MethodGet, f.base+"/member-candidates", "")
	f.want("candidates", 200, "ok", code, env)
	if s := text(t, env.Payload); strings.Contains(s, "@") || strings.Count(s, "user_id") != 2 || !strings.Contains(s, "N plain") || !strings.Contains(s, "N orgadmin") {
		t.Errorf("candidates %s", s)
	}
	code, env = add("lead", byID("plain"))
	f.want("a project admin adds from the organization", 201, "ok", code, env)
	code, env = add("orgadmin", `{"email":"stranger@ex.com","role":"viewer"}`)
	f.want("an organization admin adds somebody new", 201, "ok", code, env)
	if role, err := f.mem.OrgRole(ctx, f.sc.project.OrgID, f.who["stranger"].ID); err != nil || role != store.OrgRoleMember {
		t.Errorf("in the organization as %q, %v", role, err)
	}

	// An account takes nobody.
	own, err := f.mem.CreateProject(ctx, f.mem.AccountOf(f.who["plain"].ID), f.who["plain"].ID, "Own", "own-x", f.now)
	if err != nil {
		t.Fatal(err)
	}
	path := "/v1/projects/" + own.ID.String()
	for what, c := range map[string][3]string{
		"add":     {http.MethodPost, path + "/members", `{"email":"view@ex.com","role":"viewer"}`},
		"open":    {http.MethodPut, path + "/visibility", `{"visibility":"org_view"}`},
		"link":    {http.MethodPost, path + "/invites", `{"role":"viewer"}`},
		"org add": {http.MethodPost, "/v1/orgs/" + own.OrgID.String() + "/members", `{"email":"view@ex.com","role":"member"}`},
	} {
		code, env := f.as("plain", c[0], c[1], c[2])
		f.want("in an account, "+what, 409, "personal_org", code, env)
	}
}

// The rights that stay with the project's owner are Deploybot's, not the
// kit's, which sees an admin: a project admin has none of them.
func TestProjectAdminIsNotOwner(t *testing.T) {
	f := newSpaceFX(t)
	owner := f.who["boss"].ID.String()
	for what, c := range map[string][3]string{
		"delete":            {http.MethodDelete, f.base, `{"name":"Proj"}`},
		"hand over":         {http.MethodPost, f.base + "/transfer-ownership", `{"user_id":"` + f.who["lead"].ID.String() + `"}`},
		"protect":           {http.MethodPost, f.base + "/protection/challenge", `{"on":true}`},
		"change protection": {http.MethodPut, f.base + "/protection", `{"on":true}`},
	} {
		if code, env := f.as("lead", c[0], c[1], c[2]); code != http.StatusForbidden {
			t.Errorf("a project admin may %s: %d %s", what, code, env.Code)
		}
	}
	for what, c := range map[string][3]string{
		"change the owner's role": {http.MethodPatch, f.base + "/members/" + owner, `{"role":"viewer"}`},
		"remove the owner":        {http.MethodDelete, f.base + "/members/" + owner, ""},
	} {
		if code, env := f.as("orgadmin", c[0], c[1], c[2]); code == http.StatusOK || code == http.StatusNoContent {
			t.Errorf("an organization admin may %s: %s", what, env.Code)
		}
	}
	pa, err := f.mem.ProjectAccess(context.Background(), f.sc.project.ID, f.who["boss"].ID)
	if err != nil || pa.MemberRole != "owner" {
		t.Fatalf("the owner is %q, %v", pa.MemberRole, err)
	}
	// Nor to somebody outside, whom the owner may not choose either.
	if code, _ := f.as("boss", http.MethodPost, f.base+"/transfer-ownership", `{"user_id":"`+f.who["outside"].ID.String()+`"}`); code == http.StatusOK {
		t.Error("an outside person owns the project")
	}
}

func TestInviteLinks(t *testing.T) {
	f := newSpaceFX(t)
	ctx := context.Background()
	link_ := func(who, role string) (int, envelope) {
		return f.as(who, http.MethodPost, f.base+"/invites", `{"role":"`+role+`","max_uses":5}`)
	}
	f.srv.ConsoleOrigin = "http://console.test"
	code, env := link_("lead", "viewer")
	f.want("a project admin makes a link", 403, "forbidden", code, env)
	code, env = link_("orgadmin", "viewer")
	f.want("an organization admin makes a link", 201, "ok", code, env)
	link := answerOf(t, env)["token"].(string)
	body := `{"token":"` + link + `"}`
	_, env = f.as("stranger", http.MethodPost, "/v1/invites/lookup", body)
	if p := answerOf(t, env); p["joins_org"] != true || p["org_name"] == "" {
		t.Errorf("lookup %v", p)
	}
	code, env = f.as("stranger", http.MethodPost, "/v1/invites/accept", body)
	f.want("accept", 200, "ok", code, env)
	if role, err := f.mem.OrgRole(ctx, f.sc.project.OrgID, f.who["stranger"].ID); err != nil || role != store.OrgRoleMember {
		t.Fatalf("in the organization as %q, %v", role, err)
	}
	// The link ends with its maker's right to make it, and stays ended.
	org := "/v1/orgs/" + f.sc.project.OrgID.String() + "/members/" + f.who["orgadmin"].ID.String()
	code, env = f.as("boss", http.MethodPatch, org, `{"role":"member"}`)
	f.want("demote", 200, "ok", code, env)
	if _, err := seedOrgMember(ctx, f.mem, f.sc.project.OrgID, f.who["orgadmin"].ID, store.OrgRoleAdmin, f.who["boss"].ID, f.now); err != nil {
		t.Fatal(err)
	}
	fresh := f.user("fresh@ex.com", "Fresh")
	code, env = f.do(f.world.token(fresh.ID), http.MethodPost, "/v1/invites/accept", body)
	if code != http.StatusNotFound {
		t.Errorf("a link of a demoted and promoted maker: %d %s", code, env.Code)
	}
	if _, err := f.mem.OrgRole(ctx, f.sc.project.OrgID, fresh.ID); err == nil {
		t.Error("the refused link let them into the organization")
	}
}

// Leaving an organization ends every role in it, passes what the person owned
// to the organization's owner, and tells both.
func TestLeaveOrganization(t *testing.T) {
	f := newSpaceFX(t)
	ctx := context.Background()
	theirs, err := seedProject(ctx, f.mem, f.sc.project.OrgID, f.who["lead"].ID, "Theirs", "theirs", f.now)
	if err != nil {
		t.Fatal(err)
	}
	code, env := f.as("boss", http.MethodDelete, "/v1/orgs/"+f.sc.project.OrgID.String()+"/members/"+f.who["lead"].ID.String(), "")
	if code >= 300 {
		t.Fatalf("remove: %d %s", code, env.Code)
	}
	for _, id := range []uuid.UUID{f.sc.project.ID, theirs.ID} {
		if code, _ := f.as("lead", http.MethodGet, "/v1/projects/"+id.String(), ""); code != http.StatusNotFound {
			t.Errorf("after leaving: %d", code)
		}
	}
	if pa, err := f.mem.ProjectAccess(ctx, theirs.ID, f.who["boss"].ID); err != nil || pa.MemberRole != "owner" {
		t.Errorf("the project went to nobody: %+v, %v", pa, err)
	}
	for who, kind := range map[string]string{"boss": "project_received", "lead": "project_passed"} {
		_, env := f.as(who, http.MethodGet, "/v1/me/notifications", "")
		if !strings.Contains(text(t, env.Payload), kind) {
			t.Errorf("%s has no %s notice", who, kind)
		}
	}
	// Back in the organization with nothing: no old role returns.
	if _, err := seedOrgMember(ctx, f.mem, f.sc.project.OrgID, f.who["lead"].ID, store.OrgRoleMember, f.who["boss"].ID, f.now); err != nil {
		t.Fatal(err)
	}
	if code, _ := f.as("lead", http.MethodGet, f.base, ""); code != http.StatusNotFound {
		t.Errorf("an old role came back: %d", code)
	}
}

func TestConvertAccount(t *testing.T) {
	f := newSpaceFX(t)
	ctx := context.Background()
	id := f.mem.AccountOf(f.who["plain"].ID)
	p, err := f.mem.CreateProject(ctx, id, f.who["plain"].ID, "Own", "own-y", f.now)
	if err != nil {
		t.Fatal(err)
	}
	path := "/v1/orgs/" + id.String() + "/convert"
	code, env := f.as("boss", http.MethodPost, path, `{"handle":"acme-shop"}`)
	f.want("somebody else's account", 404, "not_found", code, env)
	code, env = f.as("boss", http.MethodPost, "/v1/orgs/"+f.sc.project.OrgID.String()+"/convert", `{"handle":"acme-shop"}`)
	f.want("an ordinary organization", 409, "not_personal_org", code, env)
	code, env = f.as("plain", http.MethodPost, path, `{"handle":"acme-shop","name":"Acme Shop"}`)
	f.want("convert", 200, "ok", code, env)
	made := answerOf(t, env)
	org, account := made["org"].(map[string]any), made["account"].(map[string]any)
	if org["id"] != id.String() || org["personal"] != false || org["name"] != "Acme Shop" || org["handle"] != "acme-shop" || account["personal"] != true || account["id"] == org["id"] {
		t.Fatalf("made %v", made)
	}
	code, env = f.as("plain", http.MethodPost, "/v1/projects/"+p.ID.String()+"/members", `{"email":"view@ex.com","role":"viewer"}`)
	f.want("the project came along and takes people", 201, "ok", code, env)
	_, env = f.as("plain", http.MethodGet, "/v1/me", "")
	if orgs := answerOf(t, env)["orgs"].([]any); orgs[0].(map[string]any)["personal"] != true {
		t.Errorf("the account is not first in /v1/me: %v", orgs[0])
	}
}

// Every new way into an organization with a protected project asks for its
// unlock, and turning protection on ends the organization's open links.
func TestProtectedProjectGuardsTheOrganization(t *testing.T) {
	f := newSpaceFX(t)
	ctx := context.Background()
	f.srv.ConsoleOrigin = "http://console.test"
	other, err := f.mem.CreateProject(ctx, f.sc.project.OrgID, f.who["boss"].ID, "Other", "other", f.now)
	if err != nil {
		t.Fatal(err)
	}
	path := "/v1/projects/" + other.ID.String()
	_, env := f.as("boss", http.MethodPost, path+"/invites", `{"role":"viewer"}`)
	link := answerOf(t, env)["token"].(string)
	if _, err := f.mem.SetProjectProtected(ctx, f.sc.project.ID, true, f.now); err != nil {
		t.Fatal(err)
	}
	if code, _ := f.as("stranger", http.MethodPost, "/v1/invites/accept", `{"token":"`+link+`"}`); code != http.StatusNotFound {
		t.Errorf("a link from before protection: %d", code)
	}
	for what, c := range map[string][3]string{
		"a link for another project": {http.MethodPost, path + "/invites", `{"role":"viewer"}`},
		"somebody new by address":    {http.MethodPost, path + "/members", `{"email":"stranger@ex.com","role":"viewer"}`},
		"removal of a role holder":   {http.MethodDelete, "/v1/orgs/" + f.sc.project.OrgID.String() + "/members/" + f.who["view"].ID.String(), ""},
	} {
		code, env := f.as("boss", c[0], c[1], c[2])
		f.want(what, http.StatusForbidden, "step_up_required", code, env)
	}
	code, env := f.as("boss", http.MethodPost, path+"/members", `{"user_id":"`+f.who["plain"].ID.String()+`","role":"viewer"}`)
	f.want("a member of the organization, on the other project", 201, "ok", code, env)
}

// A role from before does not count when its holder joins the organization:
// the project they owned passes on, and both people and the audit log hear it.
func TestOwnershipPassedIsAudited(t *testing.T) {
	for what, join := range map[string]func(f *spaceFX) (int, envelope){
		"by address": func(f *spaceFX) (int, envelope) {
			return f.as("boss", http.MethodPost, f.base+"/members", `{"email":"stranger@ex.com","role":"viewer"}`)
		},
		"to the organization": func(f *spaceFX) (int, envelope) {
			return f.as("boss", http.MethodPost, "/v1/orgs/"+f.sc.project.OrgID.String()+"/members", `{"email":"stranger@ex.com","role":"member"}`)
		},
		"by a link": func(f *spaceFX) (int, envelope) {
			_, env := f.as("boss", http.MethodPost, f.base+"/invites", `{"role":"viewer","max_uses":5}`)
			return f.as("stranger", http.MethodPost, "/v1/invites/accept", `{"token":"`+answerOf(f.t, env)["token"].(string)+`"}`)
		},
		"removed": func(f *spaceFX) (int, envelope) {
			f.mem.PutOrgMember(f.sc.project.OrgID, f.who["stranger"].ID, store.OrgRoleMember, f.now)
			f.mem.SetOutside(f.sc.project.ID, f.who["stranger"].ID, "owner")
			return f.as("boss", http.MethodDelete, f.base+"/members/"+f.who["stranger"].ID.String(), "")
		},
	} {
		t.Run(what, func(t *testing.T) {
			f := newSpaceFX(t)
			f.t, f.srv.ConsoleOrigin = t, "http://console.test"
			f.mem.LeaveRole(f.sc.project.ID, f.who["boss"].ID, "viewer")
			f.mem.LeaveRole(f.sc.project.ID, f.who["stranger"].ID, "owner")
			if code, env := join(f); code >= 300 {
				t.Fatalf("%d %s", code, env.Code)
			}
			var detail map[string]string
			for _, row := range f.mem.AllAudits() {
				if row.Action == audit.ActionProjectPassed {
					if detail != nil {
						t.Error("audited twice")
					}
					if err := json.Unmarshal([]byte(text(t, row.Detail)), &detail); err != nil {
						t.Fatal(err)
					}
				}
			}
			if detail["from"] != f.who["stranger"].ID.String() || detail["to"] != f.who["boss"].ID.String() {
				t.Errorf("audit %v", detail)
			}
			if _, env := f.as("boss", http.MethodGet, "/v1/me/notifications", ""); !strings.Contains(text(t, env.Payload), "project_received") {
				t.Error("the new owner has no notice")
			}
		})
	}
}

// An outside person who takes the same role by a link joins the organization,
// and the project's audit log says that they accepted.
func TestOutsidePersonAcceptsTheSameRole(t *testing.T) {
	f := newSpaceFX(t)
	f.srv.ConsoleOrigin = "http://console.test"
	f.mem.SetOutside(f.sc.project.ID, f.who["outside"].ID, "viewer")
	_, env := f.as("boss", http.MethodPost, f.base+"/invites", `{"role":"viewer","max_uses":5}`)
	code, env := f.as("outside", http.MethodPost, "/v1/invites/accept", `{"token":"`+answerOf(t, env)["token"].(string)+`"}`)
	f.want("accept", 200, "ok", code, env)
	if n := countAction(auditRows(t, f.world, f.sc.project.ID), audit.ActionInviteAccept); n != 1 {
		t.Errorf("%d rows for the accepted link", n)
	}
}

// An account is not an organization to delete.
func TestAccountIsNotDeleted(t *testing.T) {
	f := newSpaceFX(t)
	id := f.mem.AccountOf(f.who["plain"].ID).String()
	code, env := f.as("plain", http.MethodDelete, "/v1/orgs/"+id, `{"confirm_name":"x"}`)
	f.want("delete an account", 409, "personal_org", code, env)
	code, _ = f.as("boss", http.MethodDelete, "/v1/orgs/"+id, `{"confirm_name":"x"}`)
	if code != http.StatusNotFound {
		t.Errorf("somebody else's account: %d", code)
	}
}
