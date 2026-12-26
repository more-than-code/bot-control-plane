package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/handle"
)

func wantCode(t *testing.T, status int, env envelope, want int, code string) {
	t.Helper()
	if status != want || env.Code != code {
		t.Fatalf("status %d code %s msg %s, want %d %s", status, env.Code, env.Msg, want, code)
	}
}

// handleAudits are the audit rows of action, oldest first, as
// "decision detail".
func handleAudits(t *testing.T, w *world, orgID uuid.UUID, action string) []string {
	t.Helper()
	var out []string
	for _, a := range w.mem.AllAudits() {
		if a.Action != action || a.OrgID == nil || *a.OrgID != orgID {
			continue
		}
		var detail map[string]any
		if len(a.Detail) > 0 {
			if err := json.Unmarshal(a.Detail, &detail); err != nil {
				t.Fatal(err)
			}
		}
		raw, _ := json.Marshal(detail)
		out = append(out, a.Decision+" "+string(raw))
	}
	return out
}

// TestOrgHandlePut covers PUT /v1/orgs/{id}/handle (api-v1 v1.85): the first
// name, a change, the 30-day rule, the way back, the roles and the audit.
func TestOrgHandlePut(t *testing.T) {
	fx := newAccessFixture(t)
	id := fx.home.OrgID
	org := "/v1/orgs/" + id.String()
	put := func(actor, name string) (int, envelope) {
		return fx.do(actor, http.MethodPut, org+"/handle", `{"handle":"`+name+`"}`)
	}
	is := func(status int, env envelope, want any) {
		t.Helper()
		wantCode(t, status, env, http.StatusOK, "ok")
		got, present := objectPayload(t, env)["handle"]
		if !present || got != want {
			t.Fatalf("handle %#v (present %v), want %#v", got, present, want)
		}
	}
	status, env := fx.do(actOwnerOwner, http.MethodGet, org, "")
	is(status, env, nil)

	// Only the owner. A refusal for the role is audited.
	status, env = put(actOwnerAdmin, "acme")
	wantCode(t, status, env, http.StatusForbidden, "forbidden")
	status, env = put(actOrgMember, "acme")
	wantCode(t, status, env, http.StatusForbidden, "forbidden")
	status, env = put(actNone, "acme")
	wantCode(t, status, env, http.StatusNotFound, "not_found")

	for _, bad := range []string{"", "-acme", "ac--me", "ac me", "微软", strings.Repeat("a", 40)} {
		fx.w.srv.handleLimits = lazyLimiter{} // a fresh hour for each case
		status, env = put(actOwnerOwner, bad)
		wantCode(t, status, env, http.StatusBadRequest, "invalid_input")
	}
	fx.w.srv.handleLimits = lazyLimiter{}
	status, env = put(actOwnerOwner, "deploybot") // reserved
	wantCode(t, status, env, http.StatusConflict, "name_unavailable")

	status, env = put(actOwnerOwner, " ACME ")
	is(status, env, "acme")
	if p := objectPayload(t, env); p["role"] != "owner" || p["name"] == "acme" {
		t.Fatalf("org %#v", p)
	}
	status, env = put(actOwnerOwner, "acme") // no change
	is(status, env, "acme")
	status, env = put(actOwnerOwner, "acme-two") // the first change can follow at once
	is(status, env, "acme-two")
	status, env = put(actOwnerOwner, "acme")
	wantCode(t, status, env, http.StatusConflict, "rename_too_soon")
	after, err := time.Parse(time.RFC3339, fmt.Sprint(objectPayload(t, env)["rename_after"]))
	if left := time.Until(after); err != nil || left < handle.RenameInterval-time.Hour || left > handle.RenameInterval+time.Hour {
		t.Fatalf("rename_after %v %v", after, err)
	}
	fx.w.mem.AgeOrgHandles(id, handle.RenameInterval+time.Hour)
	status, env = put(actOwnerOwner, "acme") // back to its own old name
	is(status, env, "acme")

	// Members read it; the free-text name changes without touching it.
	status, env = fx.do(actOrgMember, http.MethodGet, org, "")
	is(status, env, "acme")
	status, env = fx.do(actOwnerAdmin, http.MethodPatch, org, `{"name":"微软"}`)
	is(status, env, "acme")
	status, env = fx.do(actOwnerAdmin, http.MethodPatch, org, `{"handle":"other"}`)
	assertHTTP(t, status, env, http.StatusBadRequest)
	status, env = fx.do(actOwnerOwner, http.MethodGet, "/v1/me", "")
	assertHTTP(t, status, env, http.StatusOK)
	found := false
	for _, o := range objectPayload(t, env)["orgs"].([]any) {
		m := o.(map[string]any)
		if _, present := m["handle"]; !present {
			t.Fatalf("no handle on %#v", m)
		}
		found = found || (m["id"] == id.String() && m["handle"] == "acme")
	}
	if !found {
		t.Fatal("me does not show the unique name")
	}

	want := []string{
		`denied {}`, `denied {}`,
		`allowed {"from":null,"to":"acme"}`,
		`allowed {"from":"acme","to":"acme-two"}`,
		`allowed {"from":"acme-two","to":"acme"}`,
	}
	if got := handleAudits(t, fx.w, id, audit.ActionOrgHandle); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("audit rows\n%s", strings.Join(got, "\n"))
	}
}

// lostOwner answers the first role lookup with owner, as if the person lost
// the role right after it.
type lostOwner struct {
	store.Store
	asked int
}

func (l *lostOwner) OrgRole(ctx context.Context, orgID, userID uuid.UUID) (string, error) {
	if l.asked++; l.asked == 1 {
		return store.OrgRoleOwner, nil
	}
	return l.Store.OrgRole(ctx, orgID, userID)
}

// TestOrgHandlePutOwnerLost: a role that ends between the route's check and
// the store's is refused and audited as the route refuses it.
func TestOrgHandlePutOwnerLost(t *testing.T) {
	fx := newAccessFixture(t)
	id := fx.home.OrgID
	put := func(actor string) (int, envelope) {
		return fx.do(actor, http.MethodPut, "/v1/orgs/"+id.String()+"/handle", `{"handle":"acme"}`)
	}
	for _, c := range []struct {
		actor  string
		status int
		code   string
	}{{actOwnerAdmin, http.StatusForbidden, "forbidden"}, {actNone, http.StatusNotFound, "not_found"}} {
		_, route := put(c.actor)
		fx.w.srv.Store = &lostOwner{Store: fx.w.mem}
		status, env := put(c.actor)
		fx.w.srv.Store = fx.w.mem
		wantCode(t, status, env, c.status, c.code)
		if env.Msg == "" || env.Msg != route.Msg {
			t.Fatalf("msg %q, the route says %q", env.Msg, route.Msg)
		}
	}
	// One row for each refusal of the admin; an outsider's has no org.
	if got := handleAudits(t, fx.w, id, audit.ActionOrgHandle); strings.Join(got, "\n") != "denied {}\ndenied {}" {
		t.Fatalf("audit rows %q", got)
	}
}

// TestOrgCreateWithHandle covers the optional handle of POST /v1/orgs: a
// refused name makes nothing, and one of two creates at once wins.
func TestOrgCreateWithHandle(t *testing.T) {
	fx := newAccessFixture(t)
	create := func(actor, body string) (int, envelope) {
		return fx.do(actor, http.MethodPost, "/v1/orgs", body)
	}
	orgs := func(actor string) int {
		t.Helper()
		list, err := fx.w.mem.ListUserOrgs(context.Background(), fx.users[actor].ID)
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	status, env := create(actOwnerOwner, `{"name":"Plain"}`)
	assertHTTP(t, status, env, http.StatusCreated)
	if got, present := objectPayload(t, env)["handle"]; !present || got != nil {
		t.Fatalf("handle %#v (present %v)", got, present)
	}
	status, env = create(actOwnerOwner, `{"name":"Contoso Ltd","handle":"Contoso"}`)
	assertHTTP(t, status, env, http.StatusCreated)
	made := objectPayload(t, env)
	if made["handle"] != "contoso" || made["name"] != "Contoso Ltd" {
		t.Fatalf("org %#v", made)
	}
	if got := handleAudits(t, fx.w, uuid.MustParse(made["id"].(string)), audit.ActionOrgCreate); len(got) != 1 || got[0] != `allowed {"handle":"contoso","slug":"contoso-ltd"}` {
		t.Fatalf("audit %v", got)
	}

	before := orgs(actNone)
	for body, code := range map[string]string{
		`{"name":"Contoso","handle":"contoso"}`: "name_unavailable",
		`{"name":"Admin","handle":"admin"}`:     "name_unavailable",
		`{"name":"Empty","handle":""}`:          "invalid_input",
	} {
		status, env = create(actNone, body)
		if env.Code != code || status != statusFor(code) || orgs(actNone) != before {
			t.Fatalf("%s: %d %s, orgs %d before %d", body, status, env.Code, orgs(actNone), before)
		}
	}

	// A deleted org keeps its names.
	passCheck(t, fx.w, fx.tok[actOwnerOwner])
	status, env = fx.do(actOwnerOwner, http.MethodDelete, "/v1/orgs/"+made["id"].(string), "")
	assertHTTP(t, status, env, http.StatusOK)
	status, env = create(actNone, `{"name":"Contoso","handle":"contoso"}`)
	wantCode(t, status, env, http.StatusConflict, "name_unavailable")

	var wg sync.WaitGroup
	statuses := make([]int, 2)
	for i, actor := range []string{actNone, actOwnerOwner} {
		wg.Go(func() { statuses[i], _ = create(actor, `{"name":"Race","handle":"race"}`) })
	}
	wg.Wait()
	if statuses[0]+statuses[1] != http.StatusCreated+http.StatusConflict {
		t.Fatalf("two creates at once: %v", statuses)
	}
}

// TestOrgHandleRateLimit counts creates with a handle and changes together,
// per person.
func TestOrgHandleRateLimit(t *testing.T) {
	fx := newAccessFixture(t)
	path := "/v1/orgs/" + fx.home.OrgID.String() + "/handle"
	for i := range handle.CheckRule.Limit {
		var status int
		var env envelope
		if i%2 == 0 {
			status, env = fx.do(actOwnerOwner, http.MethodPost, "/v1/orgs", `{"name":"X","handle":"admin"}`)
		} else {
			status, env = fx.do(actOwnerOwner, http.MethodPut, path, `{"handle":"admin"}`)
		}
		wantCode(t, status, env, http.StatusConflict, "name_unavailable")
	}
	for _, c := range [][3]string{{http.MethodPut, path, `{"handle":"free"}`}, {http.MethodPost, "/v1/orgs", `{"name":"X","handle":"free"}`}} {
		req, err := http.NewRequest(c[0], fx.w.http.URL+c[1], strings.NewReader(c[2]))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+fx.tok[actOwnerOwner])
		res, err := fx.w.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var env envelope
		err = json.NewDecoder(res.Body).Decode(&env)
		res.Body.Close()
		wantCode(t, res.StatusCode, env, http.StatusTooManyRequests, "rate_limited")
		if err != nil || res.Header.Get("Retry-After") == "" {
			t.Fatalf("Retry-After %q %v", res.Header.Get("Retry-After"), err)
		}
	}
	status, env := fx.do(actOwnerOwner, http.MethodPost, "/v1/orgs", `{"name":"No unique name"}`)
	assertHTTP(t, status, env, http.StatusCreated)
	status, env = fx.do(actNone, http.MethodPost, "/v1/orgs", `{"name":"X","handle":"free"}`)
	assertHTTP(t, status, env, http.StatusCreated)
}

// TestNoRouteTakesAnOrgHandle keeps the unique name out of every path, so an
// org that loses its name breaks no link (docs/spec-org-names.md).
func TestNoRouteTakesAnOrgHandle(t *testing.T) {
	for _, r := range contractRoutes() {
		if strings.Contains(r.pattern, "{handle") {
			t.Errorf("%s takes a unique name", r.pattern)
		}
	}
}
