package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// A delegated (MCP) session adds and verifies a domain (api-v1 v1.94,
// docs/spec-mcp-add-verify-domain.md); assigning it stays the person's.

func domainAudits(w *world, action string) []store.AuditEntry {
	var out []store.AuditEntry
	for _, row := range w.mem.AllAudits() {
		if row.Action == action {
			out = append(out, row)
		}
	}
	return out
}

func TestAgentDomainNeedsApprovedAssignment(t *testing.T) {
	c := newEdgeCast(t)
	w := c.w
	w.srv.ConsoleOrigin = "http://console.test/"
	agent := tokenKind(t, w, c.owner.ID, store.KindDelegated)
	status, env := w.do(c.tok, http.MethodPost, "/v1/projects/"+c.sc.project.ID.String()+"/catalog", `{"name":"web","kind":"image","spec":`+webSpec+`}`)
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")

	status, env = w.do(agent, http.MethodPost, c.org+"/domains", `{"name":"ops.example.com"}`)
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	d := objectPayload(t, env)
	id, txtName, txtValue := d["id"].(string), d["txt_name"].(string), d["txt_value"].(string)
	if d["status"] != "pending" {
		t.Fatalf("added %#v", d)
	}
	verify := c.org + "/domains/" + id + "/verify"

	// Not published yet: the payload says so and repeats the record.
	status, env = w.do(agent, http.MethodPost, verify, "")
	mustHTTP(t, status, env, http.StatusConflict, "conflict", "TXT record not found yet: add "+txtName+" = "+txtValue)
	if p := objectPayload(t, env); p["txt_found"] != false || p["txt_name"] != txtName || p["txt_value"] != txtValue {
		t.Fatalf("payload %#v", p)
	}
	c.dns.set(txtName, txtValue)
	status, env = w.do(agent, http.MethodPost, verify, "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if v := objectPayload(t, env); v["status"] != "verified" || len(v["assignments"].([]any)) != 0 {
		t.Fatalf("verified %#v", v)
	}
	for _, action := range []string{audit.ActionDomainAdd, audit.ActionDomainVerify} {
		if rows := domainAudits(w, action); len(rows) != 1 || rows[0].Via != audit.ViaMCP || rows[0].Decision != audit.DecisionAllowed {
			t.Fatalf("%s rows %+v", action, rows)
		}
	}

	// Verified is not a grant: no route, and the agent cannot assign it.
	routes := `{"routes":[{"hostname":"ops.example.com","port":8788}],"idempotency_key":"r-1"}`
	refused := "ops.example.com is not under a verified domain assigned to this project"
	status, env = w.do(agent, http.MethodPut, c.entryPath("web"), routes)
	mustHTTP(t, status, env, http.StatusBadRequest, "bad_request", refused)
	project := c.sc.project.ID.String()
	status, env = w.do(agent, http.MethodPut, c.org+"/domains/"+id+"/assignments", `{"assignments":[{"project_id":"`+project+`","pattern":"@"}]}`)
	mustHTTP(t, status, env, http.StatusForbidden, "forbidden", "forbidden")

	// It proposes; only the person's console session approves.
	status, env = w.do(agent, http.MethodPost, c.org+"/setup-requests",
		`{"project":{"id":"`+project+`"},"domain":{"domain_id":"`+id+`","pattern":"@"}}`)
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	approve := "/v1/setup-requests/" + objectPayload(t, env)["request_id"].(string) + "/approve"
	status, env = w.do(agent, http.MethodPost, approve, approveBody(store.StepDomain))
	mustHTTP(t, status, env, http.StatusForbidden, "forbidden", "forbidden")
	status, env = w.do(agent, http.MethodPut, c.entryPath("web"), routes)
	mustHTTP(t, status, env, http.StatusBadRequest, "bad_request", refused)
	status, env = w.do(c.tok, http.MethodPost, approve, approveBody(store.StepDomain))
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	status, env = w.do(agent, http.MethodPut, c.entryPath("web"), routes)
	mustHTTP(t, status, env, http.StatusAccepted, "ok", "ok")
}

func TestAgentDomainRoles(t *testing.T) {
	c := newEdgeCast(t)
	w := c.w
	ctx := context.Background()
	admin, member, outsider := w.user("orgadmin@ex.com", "OrgAdmin"), w.user("member@ex.com", "Member"), w.user("out@ex.com", "Out")
	for user, role := range map[*store.User]string{&admin: "admin", &member: "member"} {
		if _, err := seedOrgMember(ctx, w.mem, c.sc.project.OrgID, user.ID, role, c.owner.ID, w.now); err != nil {
			t.Fatal(err)
		}
	}
	adminTok := tokenKind(t, w, admin.ID, store.KindDelegated)
	status, env := w.do(adminTok, http.MethodPost, c.org+"/domains", `{"name":"example.com"}`)
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	id := objectPayload(t, env)["id"].(string)
	for _, tc := range []struct {
		user store.User
		want int
		code string
	}{{member, http.StatusForbidden, "forbidden"}, {outsider, http.StatusNotFound, "not_found"}} {
		tok := tokenKind(t, w, tc.user.ID, store.KindDelegated)
		for path, body := range map[string]string{"/domains": `{"name":"other.example"}`, "/domains/" + id + "/verify": ""} {
			if status, env := w.do(tok, http.MethodPost, c.org+path, body); status != tc.want || env.Code != tc.code {
				t.Fatalf("%s %s: %d %s", tc.user.Email, path, status, env.Code)
			}
		}
	}
	// Another org's domain id is not found under the caller's own org.
	ownOrg := "/v1/orgs/" + w.mem.PersonalOrg(outsider.ID).String()
	status, env = w.do(tokenKind(t, w, outsider.ID, store.KindDelegated), http.MethodPost, ownOrg+"/domains/"+id+"/verify", "")
	mustHTTP(t, status, env, http.StatusNotFound, "not_found", "not found")
}

func TestAgentDomainVerifyRefusals(t *testing.T) {
	c := newEdgeCast(t)
	w := c.w
	agent := tokenKind(t, w, c.owner.ID, store.KindDelegated)
	status, env := w.do(agent, http.MethodPost, c.org+"/domains", `{"name":"example.com"}`)
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	d := objectPayload(t, env)
	verify := c.org + "/domains/" + d["id"].(string) + "/verify"
	c.dns.down = true
	status, env = w.do(agent, http.MethodPost, verify, "")
	mustHTTP(t, status, env, http.StatusServiceUnavailable, "unavailable", errDNSLookup.Error())
	c.dns.down = false

	// Another org verified the name first: a conflict without txt_found.
	other := w.user("other@ex.com", "Other")
	ctx, otherOrg := context.Background(), w.mem.PersonalOrg(other.ID)
	theirs, err := w.mem.CreateOrgDomain(ctx, otherOrg, "example.com", strings.Repeat("o", 43), other.ID, w.now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.mem.MarkDomainVerified(ctx, otherOrg, theirs.ID, w.now); err != nil {
		t.Fatal(err)
	}
	c.dns.set(d["txt_name"].(string), d["txt_value"].(string))
	status, env = w.do(agent, http.MethodPost, verify, "")
	mustHTTP(t, status, env, http.StatusConflict, "conflict", msgDomainTaken)
	if env.Payload != nil {
		t.Fatalf("payload %#v", env.Payload)
	}
}

func TestAgentDomainLimits(t *testing.T) {
	c := newEdgeCast(t)
	w := c.w
	agent := tokenKind(t, w, c.owner.ID, store.KindDelegated)
	add := func(tok string, n int) (int, envelope) {
		body, _ := json.Marshal(map[string]string{"name": fmt.Sprintf("d%d.example.com", n)})
		return w.do(tok, http.MethodPost, c.org+"/domains", string(body))
	}
	for n := range 10 {
		status, env := add(agent, n)
		mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	}
	// The 11th call in the minute is refused, an add or a verify; the
	// console is not.
	status, env := add(agent, 10)
	mustHTTP(t, status, env, http.StatusTooManyRequests, "rate_limited", "rate limited")
	domains, err := w.mem.ListOrgDomains(context.Background(), c.sc.project.OrgID)
	if err != nil {
		t.Fatal(err)
	}
	status, env = w.do(agent, http.MethodPost, c.org+"/domains/"+domains[0].ID.String()+"/verify", "")
	mustHTTP(t, status, env, http.StatusTooManyRequests, "rate_limited", "rate limited")
	for n := 10; n < maxPendingDomains; n++ {
		status, env = add(c.tok, n)
		mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	}
	later := w.now.Add(domainAgentRule.Window)
	w.srv.Now = func() time.Time { return later }
	status, env = add(agent, maxPendingDomains)
	mustHTTP(t, status, env, http.StatusConflict, "conflict", msgDomainFull)
	status, env = add(c.tok, maxPendingDomains)
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
}
