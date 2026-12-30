package api

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/agentws"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// enrollAsk sends one enroll_request on a fresh agent socket and returns
// the answer frame.
func (w *world) enrollAsk(reqSecret, hostname string) map[string]any {
	w.t.Helper()
	c := w.dial("")
	defer c.CloseNow()
	writeFrame(w.t, c, map[string]any{
		"v": 1, "type": "enroll_request", "request_secret": reqSecret,
		"hostname": hostname, "agent_version": "0.2.22", "os": "linux", "arch": "arm64", "always_on": true,
	})
	return readFrame(w.t, c)
}

func enrollWorld(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.srv.EnrollApproval = true
	w.hub.SetEnroll(agentws.EnrollConfig{VerificationURI: "https://console.example.test/enroll"})
	return w
}

// TestEnrollRequestHTTP: the console approval routes from an agent's
// request to its credential (api-v1 v1.70).
func TestEnrollRequestHTTP(t *testing.T) {
	w := enrollWorld(t)
	ctx := context.Background()
	owner, other := w.user("owner@ex.com", "Owner"), w.user("other@ex.com", "Other")
	org := w.mem.PersonalOrg(owner.ID)
	pr, err := seedProject(ctx, w.mem, org, owner.ID, "Proj", "proj", w.now)
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := seedProject(ctx, w.mem, w.mem.PersonalOrg(other.ID), other.ID, "Foreign", "foreign", w.now)
	if err != nil {
		t.Fatal(err)
	}
	tok, otherTok := w.token(owner.ID), w.token(other.ID)

	plain, _, _ := secret.NewToken()
	pending := w.enrollAsk(plain, "pi0")
	code, _ := pending["user_code"].(string)
	if pending["type"] != "enroll_pending" || code == "" {
		t.Fatalf("pending %#v", pending)
	}
	path := "/v1/enroll-requests/" + strings.ToLower(strings.ReplaceAll(code, "-", ""))

	status, env := w.do(tok, http.MethodGet, path, "")
	if status != http.StatusOK {
		t.Fatalf("get %d %+v", status, env)
	}
	view := env.Payload.(map[string]any)
	if view["user_code"] != code || view["hostname"] != "pi0" || view["status"] != "pending" || view["remote_addr"] != "127.0.0.1" {
		t.Fatalf("view %#v", view)
	}
	// No session, and an MCP session, are refused before any lookup.
	if status, _ := w.do("", http.MethodGet, path, ""); status != http.StatusUnauthorized {
		t.Fatalf("anonymous %d", status)
	}

	// Approve into an org the caller does not administer: forbidden.
	status, env = w.do(otherTok, http.MethodPost, path+"/approve", `{"org_id":"`+org.String()+`"}`)
	mustHTTP(t, status, env, http.StatusForbidden, "forbidden", "forbidden")
	for _, body := range []string{
		`{}`,
		`{"org_id":"` + org.String() + `","name":"Bad Name"}`,
		`{"org_id":"` + org.String() + `","grant":{"project_id":"` + pr.ID.String() + `","level":"root"}}`,
		`{"org_id":"` + org.String() + `","extra":1}`,
	} {
		if status, env := w.do(tok, http.MethodPost, path+"/approve", body); status != http.StatusBadRequest {
			t.Fatalf("%s: %d %+v", body, status, env)
		}
	}
	status, env = w.do(tok, http.MethodPost, path+"/approve", `{"org_id":"`+org.String()+`","grant":{"project_id":"`+foreign.ID.String()+`","level":"deploy"}}`)
	if status != http.StatusNotFound {
		t.Fatalf("foreign project %d %+v", status, env)
	}
	status, env = w.do(tok, http.MethodPost, path+"/approve", `{"org_id":"`+org.String()+`","name":"edge","grant":{"project_id":"`+pr.ID.String()+`","level":"deploy"}}`)
	if status != http.StatusOK || env.Payload.(map[string]any)["status"] != "approved" {
		t.Fatalf("approve %d %+v", status, env)
	}
	status, env = w.do(tok, http.MethodPost, path+"/approve", `{"org_id":"`+org.String()+`"}`)
	mustHTTP(t, status, env, http.StatusConflict, "conflict", "this enrol request is approved")
	// Someone else's later approve or deny learns the request was taken (DD cfv3).
	otherOrg := w.mem.PersonalOrg(other.ID)
	status, env = w.do(otherTok, http.MethodPost, path+"/approve", `{"org_id":"`+otherOrg.String()+`"}`)
	mustHTTP(t, status, env, http.StatusConflict, "conflict", enrollTakenText)
	status, env = w.do(otherTok, http.MethodPost, path+"/deny", "")
	mustHTTP(t, status, env, http.StatusConflict, "conflict", enrollTakenText)
	// A co-admin of the org the host went to is not warned (DD z0f9).
	coadmin := w.user("coadmin@ex.com", "Coadmin")
	if _, err := seedOrgMember(ctx, w.mem, org, coadmin.ID, "admin", owner.ID, w.now); err != nil {
		t.Fatal(err)
	}
	status, env = w.do(w.token(coadmin.ID), http.MethodPost, path+"/approve", `{"org_id":"`+org.String()+`"}`)
	mustHTTP(t, status, env, http.StatusConflict, "conflict", "this enrol request is approved")

	enrolled := w.enrollAsk(plain, "pi0")
	if enrolled["type"] != "enrolled" {
		t.Fatalf("enrolled %#v", enrolled)
	}
	hostID := enrolled["host_id"].(string)
	host, err := w.mem.GetHost(ctx, uuid.MustParse(hostID))
	if err != nil || host.Name != "edge" || host.OrgID != org {
		t.Fatalf("host %+v %v", host, err)
	}
	// Decided: the approving org's admin sees the host, anyone else only the status.
	_, env = w.do(tok, http.MethodGet, path, "")
	if v := env.Payload.(map[string]any); v["status"] != "consumed" || v["host_id"] != hostID || v["hostname"] != nil {
		t.Fatalf("consumed view %#v", v)
	}
	_, env = w.do(otherTok, http.MethodGet, path, "")
	if v := env.Payload.(map[string]any); v["status"] != "consumed" || v["host_id"] != nil {
		t.Fatalf("other's view %#v", v)
	}

	// Audit: the approval in the org, with the grant project and no secret.
	var approve, enroll *store.AuditEntry
	for _, a := range w.mem.AllAudits() {
		a := a
		switch a.Action {
		case audit.ActionEnrollApprove:
			if a.Decision == audit.DecisionAllowed {
				approve = &a
			}
		case audit.ActionHostEnroll:
			enroll = &a
		}
	}
	if approve == nil || approve.OrgID == nil || *approve.OrgID != org || approve.ProjectID == nil || *approve.ProjectID != pr.ID ||
		!strings.Contains(string(approve.Detail), code) {
		t.Fatalf("approve audit %+v", approve)
	}
	if enroll == nil || !strings.Contains(string(enroll.Detail), `"via":"approval"`) || strings.Contains(string(enroll.Detail), plain) {
		t.Fatalf("enroll audit %+v", enroll)
	}

	// Deny.
	plain2, _, _ := secret.NewToken()
	code2 := w.enrollAsk(plain2, "pi1")["user_code"].(string)
	if status, env := w.do(otherTok, http.MethodPost, "/v1/enroll-requests/"+code2+"/deny", ""); status != http.StatusOK {
		t.Fatalf("deny %d %+v", status, env)
	}
	if got := w.enrollAsk(plain2, "pi1"); got["error_code"] != "access_denied" {
		t.Fatalf("after deny %#v", got)
	}
	status, env = w.do(tok, http.MethodPost, "/v1/enroll-requests/"+code2+"/approve", `{"org_id":"`+org.String()+`"}`)
	mustHTTP(t, status, env, http.StatusConflict, "conflict", "this enrol request is denied")
}

// TestEnrollRequestSeveralProjects: grants names several projects, each once
// and in the org, or nothing is approved; the one grant of older clients
// answers as before (api-v1 v1.146).
func TestEnrollRequestSeveralProjects(t *testing.T) {
	w := enrollWorld(t)
	ctx := context.Background()
	owner, other := w.user("owner@ex.com", "Owner"), w.user("other@ex.com", "Other")
	org := w.mem.PersonalOrg(owner.ID)
	project := func(org uuid.UUID, by store.User, slug string) string {
		pr, err := seedProject(ctx, w.mem, org, by.ID, slug, slug, w.now)
		if err != nil {
			t.Fatal(err)
		}
		return pr.ID.String()
	}
	a, b, gone, foreign := project(org, owner, "a"), project(org, owner, "b"), project(org, owner, "gone"), project(w.mem.PersonalOrg(other.ID), other, "foreign")
	if err := w.mem.DeleteProject(ctx, uuid.MustParse(gone), w.now); err != nil {
		t.Fatal(err)
	}
	tok := w.token(owner.ID)
	grant := func(id, level string) string { return `{"project_id":"` + id + `","level":"` + level + `"}` }
	body := func(rest string) string { return `{"org_id":"` + org.String() + `"` + rest + `}` }
	codes := []string{"BCDF-GHJB", "BCDF-GHJC", "BCDF-GHJD", "BCDF-GHJF", "BCDF-GHJG", "BCDF-GHJH", "BCDF-GHJK"}
	path := func() string {
		_, hash, _ := secret.NewToken()
		code := codes[0]
		codes = codes[1:]
		if _, _, err := w.mem.OpenEnrollRequest(ctx, store.EnrollRequest{ID: uuid.New(), Hash: hash, UserCode: code, Hostname: "pi0", OS: "linux",
			Arch: "arm64", AgentVersion: "0.2.22", RemoteAddr: "192.0.2.1", CreatedAt: w.now, ExpiresAt: w.now.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		return "/v1/enroll-requests/" + code
	}

	p := path()
	for name, tc := range map[string]struct {
		rest   string
		status int
	}{
		"both forms":    {`,"grant":` + grant(a, "deploy") + `,"grants":[` + grant(b, "deploy") + `]`, http.StatusBadRequest},
		"both, no list": {`,"grant":` + grant(a, "deploy") + `,"grants":[]`, http.StatusBadRequest},
		"twice":         {`,"grants":[` + grant(a, "deploy") + `,` + grant(a, "metrics") + `]`, http.StatusBadRequest},
		"bad level":     {`,"grants":[` + grant(a, "deploy") + `,` + grant(b, "root") + `]`, http.StatusBadRequest},
		"no project":    {`,"grants":[{"level":"deploy"}]`, http.StatusBadRequest},
		"a foreign one": {`,"grants":[` + grant(a, "deploy") + `,` + grant(foreign, "deploy") + `]`, http.StatusNotFound},
		"a deleted one": {`,"grants":[` + grant(a, "deploy") + `,` + grant(gone, "deploy") + `]`, http.StatusNotFound},
		"old bad level": {`,"grant":` + grant(a, "root"), http.StatusBadRequest},
		"not a list":    {`,"grants":` + grant(a, "deploy"), http.StatusBadRequest},
		"unknown field": {`,"grants":[{"project_id":"` + a + `","level":"deploy","x":1}]`, http.StatusBadRequest},
	} {
		if status, env := w.do(tok, http.MethodPost, p+"/approve", body(tc.rest)); status != tc.status {
			t.Fatalf("%s: %d %+v", name, status, env)
		}
		if _, env := w.do(tok, http.MethodGet, p, ""); env.Payload.(map[string]any)["status"] != "pending" {
			t.Fatalf("%s approved the host", name)
		}
	}

	for name, tc := range map[string]struct{ rest, grant, grants, audit string }{
		"none":    {``, `null`, `[]`, ``},
		"empty":   {`,"grants":[]`, `null`, `[]`, ``},
		"nulls":   {`,"grant":null,"grants":null`, `null`, `[]`, ``},
		"old one": {`,"grant":` + grant(a, "deploy"), grant(a, "deploy"), `[` + grant(a, "deploy") + `]`, `"level":"deploy"`},
		"one":     {`,"grants":[` + grant(a, "deploy") + `]`, grant(a, "deploy"), `[` + grant(a, "deploy") + `]`, `"level":"deploy"`},
		"several": {`,"grants":[` + grant(b, "metrics") + `,` + grant(a, "deploy") + `]`, `null`, `[` + grant(b, "metrics") + `,` + grant(a, "deploy") + `]`,
			`"grants":[` + grant(b, "metrics") + `,` + grant(a, "deploy") + `]`},
	} {
		p := path()
		status, env := w.do(tok, http.MethodPost, p+"/approve", body(tc.rest))
		if status != http.StatusOK {
			t.Fatalf("%s: %d %+v", name, status, env)
		}
		got := env.Payload.(map[string]any)
		if !isJSON(t, got["grant"], tc.grant) || !isJSON(t, got["grants"], tc.grants) {
			t.Fatalf("%s: grant %v grants %v", name, got["grant"], got["grants"])
		}
		var row *store.AuditEntry
		for _, e := range w.mem.AllAudits() {
			if e.Action == audit.ActionEnrollApprove && e.Decision == audit.DecisionAllowed && strings.Contains(string(e.Detail), strings.TrimPrefix(p, "/v1/enroll-requests/")) {
				row = &e
			}
		}
		if row == nil || !strings.Contains(string(row.Detail), tc.audit) || (row.ProjectID != nil) != (tc.grant != "null") {
			t.Fatalf("%s: audit %+v", name, row)
		}
	}
}

// isJSON reports whether a decoded answer is the JSON want.
func isJSON(t *testing.T, got any, want string) bool {
	t.Helper()
	var w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(got, w)
}

// TestEnrollRequestGuessing: unknown codes count per user; after 20, the
// lookup is rate limited even for a real code.
func TestEnrollRequestGuessing(t *testing.T) {
	w := enrollWorld(t)
	owner := w.user("owner@ex.com", "Owner")
	tok := w.token(owner.ID)
	plain, _, _ := secret.NewToken()
	code := w.enrollAsk(plain, "pi0")["user_code"].(string)
	for i := 0; i < enrollMissLimit; i++ {
		bad := "BBBB-BBB" + string("BCDFGHJKLMNPQRSTVWXZ"[i])
		if bad == code {
			continue
		}
		status, env := w.do(tok, http.MethodGet, "/v1/enroll-requests/"+bad, "")
		mustHTTP(t, status, env, http.StatusNotFound, "not_found", "no enrol request has this code")
	}
	status, env := w.do(tok, http.MethodGet, "/v1/enroll-requests/"+code, "")
	mustHTTP(t, status, env, http.StatusTooManyRequests, "rate_limited", "too many unknown codes; wait a few minutes")
	// Another user is not affected.
	other := w.token(w.user("other@ex.com", "Other").ID)
	if status, _ := w.do(other, http.MethodGet, "/v1/enroll-requests/"+code, ""); status != http.StatusOK {
		t.Fatalf("other user %d", status)
	}
	// Malformed codes count too.
	if status, _ := w.do(other, http.MethodGet, "/v1/enroll-requests/nope", ""); status != http.StatusNotFound {
		t.Fatalf("malformed %d", status)
	}
}

// TestEnrollRequestOff: with enrol by approval off, the routes are not found.
func TestEnrollRequestOff(t *testing.T) {
	w := newWorld(t)
	tok := w.token(w.user("owner@ex.com", "Owner").ID)
	status, env := w.do(tok, http.MethodGet, "/v1/enroll-requests/BCDF-GHJK", "")
	mustHTTP(t, status, env, http.StatusNotFound, "not_found", "not found")
}
