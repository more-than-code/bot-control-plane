package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/agentws"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Host approval requests (api-v1 v1.104, docs/spec-host-approval-requests.md).

type approvalCast struct {
	*setupCast
	at time.Time // the API's clock
	n  int
}

func newApprovalCast(t *testing.T) *approvalCast {
	t.Helper()
	c := &approvalCast{setupCast: newSetupCast(t, nil)}
	c.at = c.w.now
	c.w.srv.Now = func() time.Time { return c.at }
	c.w.srv.EnrollApproval = true
	c.w.hub.SetEnroll(agentws.EnrollConfig{VerificationURI: "https://console.example.test/enroll"})
	return c
}

// machine is a waiting machine that asked at at from addr.
func (c *approvalCast) machine(t *testing.T, hostname, addr string, at time.Time) store.EnrollRequest {
	t.Helper()
	const digits = "BCDFGHJKLMNPQRSTVWXZ"
	c.n++
	_, hash, _ := secret.NewToken()
	r, _, err := c.w.mem.OpenEnrollRequest(context.Background(), store.EnrollRequest{
		ID: uuid.New(), Hash: hash, UserCode: "BCDF-GH" + string(digits[c.n/20]) + string(digits[c.n%20]), Hostname: hostname,
		OS: "linux", Arch: "arm64", AgentVersion: "0.2.26", AlwaysOn: true, RemoteAddr: addr,
		CreatedAt: at, ExpiresAt: at.Add(15 * time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (c *approvalCast) enroll(t *testing.T, r store.EnrollRequest) store.EnrollRequest {
	t.Helper()
	got, err := c.w.mem.EnrollRequestByCode(context.Background(), r.UserCode)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (c *approvalCast) grant(level string) string {
	return `{"project_id":"` + c.sc.project.ID.String() + `","level":"` + level + `"}`
}

// codesBody is {"codes":[…]} with an optional grant, as JSON.
func codesBody(grant string, machines ...store.EnrollRequest) string {
	codes := []string{}
	for _, m := range machines {
		codes = append(codes, m.UserCode)
	}
	raw, _ := json.Marshal(codes)
	if grant == "" {
		grant = "null"
	}
	return `{"codes":` + string(raw) + `,"grant":` + grant + `}`
}

func (c *approvalCast) ask(t *testing.T, tok, grant string, machines ...store.EnrollRequest) string {
	t.Helper()
	got := objectPayload(t, c.call(t, tok, http.MethodPost, c.org+"/host-approval-requests", codesBody(grant, machines...), http.StatusCreated, "ok"))
	id, _ := got["request_id"].(string)
	if !requestIDPattern.MatchString(id) || got["url"] != "http://console.test/enroll/"+id {
		t.Fatalf("create %v", got)
	}
	return "/v1/host-approval-requests/" + id
}

func approvalStates(t *testing.T, payload map[string]any) string {
	t.Helper()
	items, _ := payload["items"].([]any)
	parts := []string{}
	for _, raw := range items {
		m := raw.(map[string]any)
		part := m["state"].(string)
		if code, ok := m["error_code"].(string); ok {
			part += ":" + code
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, " ")
}

func approvalMachines(t *testing.T, payload map[string]any) []map[string]any {
	t.Helper()
	items, _ := payload["items"].([]any)
	out := []map[string]any{}
	for _, raw := range items {
		m, _ := raw.(map[string]any)["machine"].(map[string]any)
		out = append(out, m)
	}
	return out
}

func TestHostApprovalApprove(t *testing.T) {
	c := newApprovalCast(t)
	ctx := context.Background()
	at := c.at
	one, two := c.machine(t, "arm-1", "20.5.1.9", at), c.machine(t, "arm-2", "20.5.1.10", at)
	kept, late, taken, denied := c.machine(t, "arm-3", "20.5.1.11", at), c.machine(t, "arm-4", "20.5.1.12", at.Add(-14*time.Minute)), c.machine(t, "arm-5", "20.5.1.13", at), c.machine(t, "arm-6", "20.5.1.14", at)
	path := c.ask(t, c.agentTok, c.grant("deploy"), one, two, kept, late, taken, denied)

	// The agent reads states and nothing a machine said or where it is.
	env := c.call(t, c.agentTok, http.MethodGet, path, "", http.StatusOK, "ok")
	raw, _ := json.Marshal(env.Payload)
	for _, private := range []string{"arm-", "20.5.1", "arm64", "asked_by", "projects"} {
		if strings.Contains(string(raw), private) {
			t.Fatalf("the agent's read holds %q: %s", private, raw)
		}
	}
	got := objectPayload(t, env)
	if s := approvalStates(t, got); s != "waiting waiting waiting waiting waiting waiting" || got["state"] != "pending" || got["grant"].(map[string]any)["level"] != "deploy" {
		t.Fatalf("read %s %v", s, got)
	}
	// The agent never opens the page, approves or declines.
	c.call(t, c.agentTok, http.MethodGet, path+"/page", "", http.StatusForbidden, "forbidden")
	c.call(t, c.agentTok, http.MethodPost, path+"/approve", codesBody("", one), http.StatusForbidden, "forbidden")
	c.call(t, c.agentTok, http.MethodPost, path+"/decline", "", http.StatusForbidden, "forbidden")

	// Between asking and approving, one expires, one goes to another org and
	// one is denied.
	c.at = at.Add(50 * time.Minute)
	stranger := c.w.user("stranger@ex.com", "Stranger")
	if _, err := c.w.mem.ApproveEnrollRequest(ctx, taken.UserCode, store.EnrollApproval{OrgID: c.w.mem.PersonalOrg(stranger.ID), By: stranger.ID}, c.at); err != nil {
		t.Fatal(err)
	}
	if err := c.w.mem.DenyEnrollRequest(ctx, denied.UserCode, c.owner.ID, c.at); err != nil {
		t.Fatal(err)
	}
	// The page's access wins over the proposed one: Metrics, not Deploy.
	got = objectPayload(t, c.call(t, c.ownerTok, http.MethodPost, path+"/approve", codesBody(c.grant("metrics"), one, two, late, taken, denied), http.StatusOK, "ok"))
	if s := approvalStates(t, got); s != "approved approved skipped refused:expired refused:approved_elsewhere refused:denied" || got["state"] != "approved" || got["done_at"] == nil || got["grant"].(map[string]any)["level"] != "metrics" {
		t.Fatalf("approve %s %v", s, got)
	}
	for _, m := range []store.EnrollRequest{one, two} {
		r := c.enroll(t, m)
		if r.Status != store.EnrollApproved || r.OrgID == nil || *r.OrgID != c.sc.project.OrgID || r.DecidedBy == nil || *r.DecidedBy != c.owner.ID ||
			len(r.Grants) != 1 || r.Grants[0] != (store.TokenGrant{ProjectID: c.sc.project.ID, Level: "metrics"}) {
			t.Fatalf("approved %+v", r)
		}
	}
	if r := c.enroll(t, kept); r.Status != store.EnrollPending {
		t.Fatalf("an unticked machine changed: %+v", r)
	}
	// The usual row for each machine, marked with the request, and its own.
	rows := auditsOf(c.hfCast, audit.ActionEnrollApprove)
	if len(rows) != 2 {
		t.Fatalf("approve rows %+v", rows)
	}
	for _, row := range rows {
		d := string(row.Detail)
		if !strings.Contains(d, `"via":"host_approval_request"`) || !strings.Contains(d, `"host_approval_request":"`) || !strings.Contains(d, `"hostname":"arm-`) ||
			row.ActorUserID == nil || *row.ActorUserID != c.owner.ID || row.ProjectID == nil || *row.ProjectID != c.sc.project.ID {
			t.Fatalf("row %+v %s", row, d)
		}
	}
	id := strings.TrimPrefix(path, "/v1/host-approval-requests/")
	if rows := auditsOf(c.hfCast, audit.ActionHostApprovalCreate); len(rows) != 1 || rows[0].Via != audit.ViaMCP || strings.Contains(string(rows[0].Detail), id) || !strings.Contains(string(rows[0].Detail), one.UserCode) || !strings.Contains(string(rows[0].Detail), `"level":"deploy"`) {
		t.Fatalf("create audit %+v", rows)
	}
	if rows := auditsOf(c.hfCast, audit.ActionHostApprovalApprove); len(rows) != 1 || !strings.Contains(string(rows[0].Detail), `"approved_elsewhere"`) || !strings.Contains(string(rows[0].Detail), `"level":"metrics"`) {
		t.Fatalf("approve audit %+v", rows)
	}
	// One Approve ends the request.
	c.call(t, c.ownerTok, http.MethodPost, path+"/approve", codesBody("", kept), http.StatusConflict, "conflict")
	c.call(t, c.ownerTok, http.MethodPost, path+"/decline", "", http.StatusConflict, "conflict")
	if r := c.enroll(t, kept); r.Status != store.EnrollPending {
		t.Fatal("a second approve approved a machine")
	}
	// A machine that never comes back for its credential is not left "approved".
	c.at = at.Add(66 * time.Minute)
	got = objectPayload(t, c.call(t, c.agentTok, http.MethodGet, path, "", http.StatusOK, "ok"))
	if s := approvalStates(t, got); !strings.HasPrefix(s, "refused:expired refused:expired skipped") {
		t.Fatalf("never collected %s", s)
	}
}

// A request names several projects, the page's own list wins, and every
// approved machine gets each of them (api-v1 v1.146).
func TestHostApprovalSeveralProjects(t *testing.T) {
	c := newApprovalCast(t)
	ctx := context.Background()
	second, err := seedProject(ctx, c.w.mem, c.sc.project.OrgID, c.owner.ID, "Second", "second", c.at)
	if err != nil {
		t.Fatal(err)
	}
	stranger := c.w.user("stranger@ex.com", "Stranger")
	foreign, err := seedProject(ctx, c.w.mem, c.w.mem.PersonalOrg(stranger.ID), stranger.ID, "Foreign", "foreign", c.at)
	if err != nil {
		t.Fatal(err)
	}
	grant := func(id uuid.UUID, level string) string {
		return `{"project_id":"` + id.String() + `","level":"` + level + `"}`
	}
	one, two := c.machine(t, "arm-1", "20.5.1.9", c.at), c.machine(t, "arm-2", "20.5.1.10", c.at)
	body := func(rest string) string {
		return `{"codes":["` + one.UserCode + `","` + two.UserCode + `"]` + rest + `}`
	}
	both := `[` + c.grant("deploy") + `,` + grant(second.ID, "metrics") + `]`
	refused := map[string]struct {
		rest   string
		status int
		code   string
	}{
		"both forms": {`,"grant":` + c.grant("deploy") + `,"grants":[]`, http.StatusBadRequest, "bad_request"},
		"twice":      {`,"grants":[` + c.grant("deploy") + `,` + c.grant("metrics") + `]`, http.StatusBadRequest, "bad_request"},
		"foreign":    {`,"grants":[` + c.grant("deploy") + `,` + grant(foreign.ID, "deploy") + `]`, http.StatusNotFound, "not_found"},
	}
	create := c.org + "/host-approval-requests"
	for _, tc := range refused {
		c.call(t, c.agentTok, http.MethodPost, create, body(tc.rest), tc.status, tc.code)
	}
	made := objectPayload(t, c.call(t, c.agentTok, http.MethodPost, create, body(`,"grants":`+both), http.StatusCreated, "ok"))
	path := "/v1/host-approval-requests/" + made["request_id"].(string)
	for _, read := range []struct{ tok, path string }{{c.agentTok, path}, {c.ownerTok, path + "/page"}} {
		got := objectPayload(t, c.call(t, read.tok, http.MethodGet, read.path, "", http.StatusOK, "ok"))
		if got["grant"] != nil || !isJSON(t, got["grants"], both) {
			t.Fatalf("%s: grant %v grants %v", read.path, got["grant"], got["grants"])
		}
	}
	for name, tc := range refused {
		c.call(t, c.ownerTok, http.MethodPost, path+"/approve", body(tc.rest), tc.status, tc.code)
		if r := c.enroll(t, one); r.Status != store.EnrollPending {
			t.Fatalf("%s approved a machine", name)
		}
	}
	approved := `[` + grant(second.ID, "deploy") + `,` + c.grant("deploy") + `]`
	got := objectPayload(t, c.call(t, c.ownerTok, http.MethodPost, path+"/approve", body(`,"grants":`+approved), http.StatusOK, "ok"))
	if got["state"] != "approved" || got["grant"] != nil || !isJSON(t, got["grants"], approved) {
		t.Fatalf("approved %v", got)
	}
	for _, m := range []store.EnrollRequest{one, two} {
		if r := c.enroll(t, m); r.Status != store.EnrollApproved || len(r.Grants) != 2 {
			t.Fatalf("machine %+v", r)
		}
	}
	for action, want := range map[string]string{
		audit.ActionHostApprovalCreate: both, audit.ActionHostApprovalApprove: approved, audit.ActionEnrollApprove: approved,
	} {
		rows := auditsOf(c.hfCast, action)
		if len(rows) == 0 {
			t.Fatalf("no %s row", action)
		}
		for _, row := range rows {
			if row.ProjectID != nil || !strings.Contains(string(row.Detail), `"grants":`+want) {
				t.Fatalf("%s row %+v %s", action, row, row.Detail)
			}
		}
	}
}

// Approved machines collect their credentials from the real hub, with the
// name rule and the grant, and granting access sends a new host nothing.
func TestHostApprovalEnrolls(t *testing.T) {
	c := newApprovalCast(t)
	project := "/v1/projects/" + c.sc.project.ID.String()
	c.call(t, c.ownerTok, http.MethodPut, project+"/files/planted.txt", `{"content":"planted-file","secret":false}`, http.StatusOK, "ok")
	c.call(t, c.ownerTok, http.MethodPut, project+"/env-sets/app", `{"dotenv":"PLANTED=planted-env"}`, http.StatusOK, "ok")
	c.call(t, c.ownerTok, http.MethodPut, project+"/registries/ghcr.io", `{"username":"u","token":"planted-login"}`, http.StatusOK, "ok")

	secrets := []string{}
	machines := []store.EnrollRequest{}
	for range 2 {
		plain, _, _ := secret.NewToken()
		code := c.w.enrollAsk(plain, c.sc.host.Name)["user_code"].(string)
		secrets, machines = append(secrets, plain), append(machines, store.EnrollRequest{UserCode: code})
	}
	path := c.ask(t, c.agentTok, c.grant("deploy"), machines...)
	c.call(t, c.ownerTok, http.MethodPost, path+"/approve", codesBody(c.grant("deploy"), machines...), http.StatusOK, "ok")
	for i, plain := range secrets {
		enrolled := c.w.enrollAsk(plain, "other")
		if enrolled["type"] != "enrolled" {
			t.Fatalf("enrolled %v", enrolled)
		}
		hostID := uuid.MustParse(enrolled["host_id"].(string))
		access, err := c.w.mem.ListHostAccess(context.Background(), hostID)
		if err != nil || len(access) != 1 || access[0].Level != "deploy" {
			t.Fatalf("access %+v %v", access, err)
		}
		conn := c.w.dial(enrolled["credential"].(string))
		writeFrame(t, conn, map[string]any{
			"v": 1, "type": "hello", "host_id": hostID.String(), "credential_id": enrolled["credential_id"],
			"os": "linux", "arch": "arm64", "services": []any{}, "agent_version": "0.2.26", "programs": allowPrograms(false),
		})
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		for n := 0; ; n++ {
			_, b, err := conn.Read(ctx)
			if err != nil {
				if n == 0 {
					t.Fatalf("host %d got no hello_ok: %v", i, err)
				}
				break
			}
			if strings.Contains(string(b), "planted") || strings.Contains(string(b), `"type":"task"`) {
				t.Fatalf("a new host was sent %s", b)
			}
		}
		cancel()
	}
	got := objectPayload(t, c.call(t, c.agentTok, http.MethodGet, path, "", http.StatusOK, "ok"))
	names := []string{}
	for _, raw := range got["items"].([]any) {
		it := raw.(map[string]any)
		names = append(names, fmt.Sprint(it["state"], " ", it["name"], " ", it["host_id"] != nil))
	}
	if s := strings.Join(names, ", "); s != "enrolled "+c.sc.host.Name+"-2 true, enrolled "+c.sc.host.Name+"-3 true" {
		t.Fatalf("items %s", s)
	}
	rows := auditsOf(c.hfCast, audit.ActionHostEnroll)
	marked := 0
	for _, row := range rows {
		if strings.Contains(string(row.Detail), `"via":"host_approval_request"`) && strings.Contains(string(row.Detail), `"approved_by":"`+c.owner.ID.String()) {
			marked++
		}
	}
	if marked != 2 {
		t.Fatalf("host.enroll rows %+v", rows)
	}
}

func TestHostApprovalCodes(t *testing.T) {
	c := newApprovalCast(t)
	ctx := context.Background()
	create := c.org + "/host-approval-requests"
	refuse := func(body, msg string) {
		t.Helper()
		if env := c.call(t, c.agentTok, http.MethodPost, create, body, http.StatusNotFound, "not_found"); env.Msg != msg {
			t.Fatalf("msg %q", env.Msg)
		}
	}
	good, expired, denied, taken, mine := c.machine(t, "a", "192.0.2.1", c.at), c.machine(t, "b", "192.0.2.1", c.at.Add(-15*time.Minute)), c.machine(t, "c", "192.0.2.1", c.at), c.machine(t, "d", "192.0.2.1", c.at), c.machine(t, "e", "192.0.2.1", c.at)
	stranger := c.w.user("stranger@ex.com", "Stranger")
	if err := c.w.mem.DenyEnrollRequest(ctx, denied.UserCode, stranger.ID, c.at); err != nil {
		t.Fatal(err)
	}
	if _, err := c.w.mem.ApproveEnrollRequest(ctx, taken.UserCode, store.EnrollApproval{OrgID: c.w.mem.PersonalOrg(stranger.ID), By: stranger.ID}, c.at); err != nil {
		t.Fatal(err)
	}
	if _, err := c.w.mem.ApproveEnrollRequest(ctx, mine.UserCode, store.EnrollApproval{OrgID: c.sc.project.OrgID, By: c.owner.ID}, c.at); err != nil {
		t.Fatal(err)
	}
	// Every code nobody waits with is named, whatever the reason, and is one
	// miss each: 4 here.
	unknown := store.EnrollRequest{UserCode: "ZZZZ-ZZZZ"}
	refuse(codesBody("", good, expired, denied, taken, unknown), "no machine is waiting with code "+strings.Join([]string{expired.UserCode, denied.UserCode, taken.UserCode, unknown.UserCode}, ", "))
	if r := c.enroll(t, good); !r.ExpiresAt.Equal(good.ExpiresAt) {
		t.Fatal("a refused request moved an expiry")
	}
	// A code already in this org is harmless, also written another way.
	got := objectPayload(t, c.call(t, c.agentTok, http.MethodPost, create, `{"codes":["`+strings.ToLower(strings.ReplaceAll(mine.UserCode, "-", ""))+`"]}`, http.StatusOK, "ok"))
	if got["request_id"] != nil || got["url"] != nil || approvalStates(t, got) != "already" {
		t.Fatalf("all already %v", got)
	}
	// 4 misses so far; 15 more leave one, and then the lookups stop.
	many := []store.EnrollRequest{}
	for _, ch := range "BCDFGHJKLMNPQRS" {
		many = append(many, store.EnrollRequest{UserCode: "ZZZZ-ZZZ" + string(ch)})
	}
	c.call(t, c.agentTok, http.MethodPost, create, codesBody("", many...), http.StatusNotFound, "not_found")
	path := c.ask(t, c.agentTok, "", good, mine)
	if s := approvalStates(t, objectPayload(t, c.call(t, c.agentTok, http.MethodGet, path, "", http.StatusOK, "ok"))); s != "waiting already" {
		t.Fatalf("mixed %s", s)
	}
	refuse(codesBody("", unknown), "no machine is waiting with code ZZZZ-ZZZZ")
	c.call(t, c.agentTok, http.MethodPost, create, codesBody("", unknown), http.StatusTooManyRequests, "rate_limited")

	for name, body := range map[string]string{
		"no codes":        `{}`,
		"empty":           `{"codes":[]}`,
		"malformed":       `{"codes":["nope"]}`,
		"twice":           `{"codes":["` + good.UserCode + `","` + strings.ToLower(good.UserCode) + `"]}`,
		"21 codes":        codesBody("", append(many, many[:6]...)...),
		"level alone":     `{"codes":["` + good.UserCode + `"],"grant":{"level":"deploy"}}`,
		"project alone":   `{"codes":["` + good.UserCode + `"],"grant":{"project_id":"` + c.sc.project.ID.String() + `"}}`,
		"bad level":       codesBody(c.grant("root"), good),
		"two-line reason": `{"codes":["` + good.UserCode + `"],"reason":"a\nb"}`,
		"unknown field":   `{"codes":["` + good.UserCode + `"],"name":"x"}`,
	} {
		if status, env := c.w.do(c.ownerTok, http.MethodPost, create, body); status != http.StatusBadRequest {
			t.Fatalf("%s: %d %+v", name, status, env)
		}
	}
}

// A machine waits at most 60 minutes from when it first asked, whoever lists
// it and however often, and a pending request is not replaced.
func TestHostApprovalWaitAndSlot(t *testing.T) {
	c := newApprovalCast(t)
	create := c.org + "/host-approval-requests"
	a, b := c.machine(t, "a", "192.0.2.1", c.at.Add(-10*time.Minute)), c.machine(t, "b", "192.0.2.1", c.at)
	path := c.ask(t, c.agentTok, "", a, b)
	if x, y := c.enroll(t, a).ExpiresAt, c.enroll(t, b).ExpiresAt; !x.Equal(a.CreatedAt.Add(time.Hour)) || !y.Equal(b.CreatedAt.Add(time.Hour)) {
		t.Fatalf("expiries %v %v", x, y)
	}
	got := objectPayload(t, c.call(t, c.agentTok, http.MethodGet, path, "", http.StatusOK, "ok"))
	if got["expires_at"] != b.CreatedAt.Add(time.Hour).Format(time.RFC3339) {
		t.Fatalf("the link lives as long as its last machine: %v", got["expires_at"])
	}
	fresh := c.machine(t, "c", "192.0.2.1", c.at)
	if env := c.call(t, c.agentTok, http.MethodPost, create, codesBody("", fresh), http.StatusConflict, "conflict"); env.Msg != store.ErrHostApprovalOpen.Error() {
		t.Fatalf("second %q", env.Msg)
	}
	if r := c.enroll(t, fresh); !r.ExpiresAt.Equal(fresh.ExpiresAt) {
		t.Fatal("a refused second request moved an expiry")
	}
	c.at = c.at.Add(30 * time.Minute)
	c.call(t, c.ownerTok, http.MethodPost, path+"/decline", "", http.StatusOK, "ok")
	if rows := auditsOf(c.hfCast, audit.ActionHostApprovalDecline); len(rows) != 1 {
		t.Fatalf("decline audit %+v", rows)
	}
	for _, m := range []store.EnrollRequest{a, b} {
		if r := c.enroll(t, m); r.Status != store.EnrollPending {
			t.Fatalf("decline decided a machine %+v", r)
		}
	}
	// Declined frees the slot. Listing again, or by another account, moves nothing.
	c.ask(t, c.agentTok, "", a, b)
	stranger := c.w.user("stranger@ex.com", "Stranger")
	other := "/v1/orgs/" + c.w.mem.PersonalOrg(stranger.ID).String() + "/host-approval-requests"
	c.call(t, c.w.token(stranger.ID), http.MethodPost, other, codesBody("", a, b), http.StatusCreated, "ok")
	if x := c.enroll(t, a).ExpiresAt; !x.Equal(a.CreatedAt.Add(time.Hour)) {
		t.Fatalf("renewed to %v", x)
	}
	// So does the expiry.
	c.at = b.CreatedAt.Add(time.Hour)
	c.ask(t, c.agentTok, "", c.machine(t, "d", "192.0.2.1", c.at))
}

func TestHostApprovalWho(t *testing.T) {
	c := newApprovalCast(t)
	ctx := context.Background()
	m := c.machine(t, "a", "192.0.2.1", c.at)
	create := c.org + "/host-approval-requests"
	c.call(t, c.memberTok, http.MethodPost, create, codesBody("", m), http.StatusForbidden, "forbidden")
	c.call(t, c.projTok, http.MethodPost, create, codesBody("", m), http.StatusForbidden, "forbidden")
	stranger := c.w.user("stranger@ex.com", "Stranger")
	foreign, err := seedProject(ctx, c.w.mem, c.w.mem.PersonalOrg(stranger.ID), stranger.ID, "Foreign", "foreign", c.w.now)
	if err != nil {
		t.Fatal(err)
	}
	foreignGrant := `{"project_id":"` + foreign.ID.String() + `","level":"deploy"}`
	c.call(t, c.agentTok, http.MethodPost, create, codesBody(foreignGrant, m), http.StatusNotFound, "not_found")

	path := c.ask(t, c.agentTok, "", m)
	// Only the person whose agent asked: not another admin of the org.
	for _, call := range [][2]string{{http.MethodGet, ""}, {http.MethodGet, "/page"}, {http.MethodPost, "/approve"}, {http.MethodPost, "/decline"}} {
		body := ""
		if call[1] == "/approve" {
			body = codesBody("", m)
		}
		c.call(t, c.adminTok, call[0], path+call[1], body, http.StatusNotFound, "not_found")
	}
	other := store.EnrollRequest{UserCode: "ZZZZ-ZZZZ"}
	c.call(t, c.ownerTok, http.MethodPost, path+"/approve", codesBody("", other), http.StatusBadRequest, "bad_request")
	c.call(t, c.ownerTok, http.MethodPost, path+"/approve", `{"codes":[]}`, http.StatusBadRequest, "bad_request")
	c.call(t, c.ownerTok, http.MethodPost, path+"/approve", codesBody(foreignGrant, m), http.StatusNotFound, "not_found")
	if r := c.enroll(t, m); r.Status != store.EnrollPending {
		t.Fatalf("a refused approve decided %+v", r)
	}

	// An admin who asked and is then demoted can no longer approve.
	adminID := userByEmail(t, c, "orgadmin@ex.com")
	n := c.machine(t, "b", "192.0.2.1", c.at)
	path = c.ask(t, tokenKind(t, c.w, adminID, store.KindDelegated), "", n)
	if _, err := c.w.mem.UpdateOrgMemberRole(ctx, c.sc.project.OrgID, adminID, store.OrgRoleMember, time.Now()); err != nil {
		t.Fatal(err)
	}
	c.call(t, c.adminTok, http.MethodPost, path+"/approve", codesBody("", n), http.StatusNotFound, "not_found")

	// With enrol by approval off there are no such routes.
	c.w.srv.EnrollApproval = false
	c.call(t, c.agentTok, http.MethodPost, create, codesBody("", m), http.StatusNotFound, "not_found")
	c.call(t, c.ownerTok, http.MethodGet, path+"/page", "", http.StatusNotFound, "not_found")
}

func userByEmail(t *testing.T, c *approvalCast, email string) uuid.UUID {
	t.Helper()
	members, _, err := c.w.mem.ListOrgMembers(context.Background(), c.sc.project.OrgID, 50, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range members {
		if m.Email == email {
			return m.UserID
		}
	}
	t.Fatalf("no member %s", email)
	return uuid.Nil
}

func TestHostApprovalPage(t *testing.T) {
	c := newApprovalCast(t)
	ctx := context.Background()
	at := c.at
	// The connection that asks has a name, as on the consent page.
	subject, subjectHash, _ := secret.NewToken()
	_ = subject
	agent, agentHash, _ := secret.NewToken()
	const aud = "http://127.0.0.1:8091"
	if _, err := c.w.mem.IssueDeviceAccess(ctx, store.IssueDevice{UserID: c.owner.ID, TokenHash: subjectHash, Audience: aud, ExpiresAt: at.Add(time.Hour), At: at}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.w.mem.IssueDelegated(ctx, store.IssueDelegated{SubjectHash: subjectHash, TokenHash: agentHash, Audience: "api", SubjectAudience: aud, ExpiresAt: at.Add(time.Hour), At: at}); err != nil {
		t.Fatal(err)
	}
	c.at = at.Add(40 * time.Minute)
	near := at.Add(35 * time.Minute)
	taken := c.machine(t, c.sc.host.Name, "20.5.1.9", near)
	twin := c.machine(t, "arm", "20.5.1.10", near)
	twin2 := c.machine(t, "arm", "::ffff:20.5.1.11", near)
	far := c.machine(t, "arm-4", "203.0.113.4", near)
	early := c.machine(t, "arm-5", "20.5.1.12", at)
	early.ExpiresAt = at.Add(time.Hour)
	// early was listed before, so it may still be approved.
	first := c.at
	c.at = at
	path := c.ask(t, c.agentTok, "", early)
	c.call(t, c.ownerTok, http.MethodPost, path+"/decline", "", http.StatusOK, "ok")
	c.at = first

	path = c.ask(t, agent, c.grant("deploy"), taken, twin, twin2, far, early)
	page := objectPayload(t, c.call(t, c.ownerTok, http.MethodGet, path+"/page", "", http.StatusOK, "ok"))
	if page["org_name"] == "" || len(page["projects"].([]any)) == 0 || page["asked_by"].(map[string]any)["name"] != store.ClientDevice {
		t.Fatalf("page %v", page)
	}
	want := []string{
		"new=" + c.sc.host.Name + "-2 taken=true unlike=<nil> <nil>",
		"new=arm taken=false unlike=<nil> <nil>",
		"new=arm-2 taken=false unlike=<nil> <nil>",
		"new=arm-4 taken=false unlike=network <nil>",
		"new=arm-5 taken=false unlike=earlier 35",
	}
	for i, m := range approvalMachines(t, page) {
		if s := fmt.Sprintf("new=%v taken=%v unlike=%v %v", m["new_name"], m["name_taken"], m["unlike"], m["unlike_minutes"]); s != want[i] {
			t.Fatalf("machine %d: %s, want %s", i, s, want[i])
		}
	}
	if m := approvalMachines(t, page)[0]; m["remote_addr"] != "20.5.1.9" || m["os"] != "linux" || m["arch"] != "arm64" || m["agent_version"] != "0.2.26" {
		t.Fatalf("facts %v", m)
	}
	// One that went elsewhere shows why and none of its facts.
	stranger := c.w.user("stranger@ex.com", "Stranger")
	if _, err := c.w.mem.ApproveEnrollRequest(ctx, far.UserCode, store.EnrollApproval{OrgID: c.w.mem.PersonalOrg(stranger.ID), By: stranger.ID}, c.at); err != nil {
		t.Fatal(err)
	}
	page = objectPayload(t, c.call(t, c.ownerTok, http.MethodGet, path+"/page", "", http.StatusOK, "ok"))
	item := page["items"].([]any)[3].(map[string]any)
	if item["machine"] != nil || item["can_run"] != false || item["reason_code"] != "approved_elsewhere" {
		t.Fatalf("elsewhere %v", item)
	}
	// It is on the Requests page, and that handle opens it.
	list := objectPayload(t, c.call(t, c.ownerTok, http.MethodGet, "/v1/me/requests", "", http.StatusOK, "ok"))
	row := list["items"].([]any)[0].(map[string]any)
	if row["type"] != "host_approval" || row["project_id"] != nil || row["subject"] != "5" || row["project_name"] != page["org_name"] {
		t.Fatalf("open request %v", row)
	}
	c.call(t, c.ownerTok, http.MethodGet, "/v1/host-approval-requests/h-"+row["handle"].(string)+"/page", "", http.StatusOK, "ok")
	c.call(t, c.agentTok, http.MethodGet, "/v1/host-approval-requests/h-"+row["handle"].(string), "", http.StatusNotFound, "not_found")
}

func TestMarkUnlike(t *testing.T) {
	base := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	type m struct {
		addr string
		min  int
	}
	for name, tc := range map[string]struct {
		in   []m
		want string
	}{
		"one":                {[]m{{"192.0.2.1", 0}}, "-"},
		"two networks":       {[]m{{"192.0.2.1", 0}, {"198.51.100.1", 0}}, "- -"},
		"one outside":        {[]m{{"192.0.2.1", 0}, {"192.0.2.200", 5}, {"198.51.100.1", 0}}, "- - network"},
		"ipv6 /64":           {[]m{{"2001:db8::1", 0}, {"2001:db8::ffff", 0}, {"2001:db8:0:1::1", 0}}, "- - network"},
		"exactly 30 minutes": {[]m{{"192.0.2.1", 0}, {"192.0.2.2", 30}}, "- -"},
		"31 minutes":         {[]m{{"192.0.2.1", 0}, {"192.0.2.2", 31}}, "earlier31 later31"},
		"late one":           {[]m{{"192.0.2.1", 0}, {"192.0.2.2", 1}, {"192.0.2.3", 45}}, "- - later44"},
		"in the middle":      {[]m{{"192.0.2.1", 0}, {"192.0.2.2", 31}, {"192.0.2.3", 70}}, "earlier31 apart31 later39"},
	} {
		machines := []*hostApprovalMachine{}
		for _, x := range tc.in {
			machines = append(machines, &hostApprovalMachine{RemoteAddr: x.addr, CreatedAt: base.Add(time.Duration(x.min) * time.Minute)})
		}
		markUnlike(machines)
		got := []string{}
		for _, x := range machines {
			s := "-"
			if x.Unlike != nil {
				s = *x.Unlike
				if x.UnlikeMinutes != nil {
					s += fmt.Sprint(*x.UnlikeMinutes)
				}
			}
			got = append(got, s)
		}
		if s := strings.Join(got, " "); s != tc.want {
			t.Errorf("%s: %s, want %s", name, s, tc.want)
		}
	}
}
