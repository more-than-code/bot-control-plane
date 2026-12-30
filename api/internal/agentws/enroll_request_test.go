package agentws

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/internal/testuser"
)

type enrollWorld struct {
	t   *testing.T
	ctx context.Context
	st  *memstore.Mem
	hub *Hub
	url string
	now time.Time
}

func newEnrollWorld(t *testing.T, cfg EnrollConfig) *enrollWorld {
	t.Helper()
	w := &enrollWorld{t: t, ctx: context.Background(), st: memstore.New(), now: time.Now().UTC()}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	clock := func() time.Time { return w.now }
	w.hub = New(w.st, audit.Writer{Store: w.st, Log: log, Now: clock}, log, clock)
	w.hub.SetEnroll(cfg)
	srv := httptest.NewServer(w.hub)
	t.Cleanup(func() {
		w.hub.CloseAll()
		srv.Close()
	})
	w.url = "ws" + strings.TrimPrefix(srv.URL, "http")
	return w
}

// ask sends one enroll_request and returns the server's answer frame (nil
// when it only closed) and the close status.
func (w *enrollWorld) ask(reqSecret, hostname string, header http.Header) (map[string]any, websocket.StatusCode) {
	w.t.Helper()
	return w.askWith(reqSecret, hostname, header, nil)
}

// askWith is ask with some request fields replaced.
func (w *enrollWorld) askWith(reqSecret, hostname string, header http.Header, fields map[string]any) (map[string]any, websocket.StatusCode) {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, w.url, &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		w.t.Fatal(err)
	}
	defer c.CloseNow()
	msg := map[string]any{
		"v": 1, "type": "enroll_request", "request_secret": reqSecret,
		"hostname": hostname, "agent_version": "0.2.22", "os": "linux", "arch": "arm64", "always_on": true,
	}
	for k, v := range fields {
		msg[k] = v
	}
	writeMsg(w.t, c, msg)
	_, b, err := c.Read(ctx)
	if err != nil {
		return nil, websocket.CloseStatus(err)
	}
	m := map[string]any{}
	if err := json.Unmarshal(b, &m); err != nil {
		w.t.Fatal(err)
	}
	_, _, err = c.Read(ctx)
	return m, websocket.CloseStatus(err)
}

func newRequestSecret(t *testing.T) string {
	t.Helper()
	plain, _, err := secret.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	return plain
}

const enrollURI = "https://console.example.test/enroll"

// TestEnrollRequestFlow: pending until approved (same code on every ask),
// then enrolled once with the approved org, name and grant, audited as
// via approval; a second collect is refused (agent-protocol v1.30).
func TestEnrollRequestFlow(t *testing.T) {
	w := newEnrollWorld(t, EnrollConfig{VerificationURI: enrollURI})
	user, err := testuser.Google(w.ctx, w.st, testuser.Person{Subject: "enr", Email: "enr@x.test", Name: "E", At: w.now})
	if err != nil {
		t.Fatal(err)
	}
	org := w.st.PersonalOrg(user.ID)
	pr, err := w.st.CreateProject(w.ctx, org, user.ID, "P", "enr-p", w.now)
	if err != nil {
		t.Fatal(err)
	}
	sec := newRequestSecret(t)
	first, code := w.ask(sec, "pi0", nil)
	if code != websocket.StatusNormalClosure || first["type"] != "enroll_pending" || first["interval"] != float64(enrollInterval) {
		t.Fatalf("first %#v %v", first, code)
	}
	userCode, _ := first["user_code"].(string)
	if len(userCode) != 9 || first["verification_uri"] != enrollURI || first["verification_uri_complete"] != enrollURI+"?code="+userCode {
		t.Fatalf("pending frame %#v", first)
	}
	if _, err := time.Parse(time.RFC3339, first["expires_at"].(string)); err != nil {
		t.Fatal(err)
	}
	again, _ := w.ask(sec, "renamed", nil)
	if again["user_code"] != userCode {
		t.Fatalf("second ask %#v", again)
	}
	req, err := w.st.EnrollRequestByCode(w.ctx, userCode)
	if err != nil || req.Hostname != "pi0" || req.RemoteAddr != "127.0.0.1" {
		t.Fatalf("stored %+v %v", req, err)
	}
	name := "edge"
	if _, err := w.st.ApproveEnrollRequest(w.ctx, userCode, store.EnrollApproval{OrgID: org, By: user.ID, Name: &name, Grants: []store.TokenGrant{{ProjectID: pr.ID, Level: "deploy"}}}, w.now); err != nil {
		t.Fatal(err)
	}
	enrolled, code := w.ask(sec, "pi0", nil)
	if code != websocket.StatusNormalClosure || enrolled["type"] != "enrolled" || enrolled["credential"] == "" {
		t.Fatalf("enrolled %#v %v", enrolled, code)
	}
	hostID := uuid.MustParse(enrolled["host_id"].(string))
	host, err := w.st.GetHost(w.ctx, hostID)
	if err != nil || host.Name != "edge" || host.OrgID != org {
		t.Fatalf("host %+v %v", host, err)
	}
	cred := enrolled["credential"].(string)
	if _, h, err := w.st.LookupCredential(w.ctx, secret.Hash(cred)); err != nil || h.ID != hostID {
		t.Fatalf("credential %v", err)
	}
	items, _, err := w.st.ListOrgAudit(w.ctx, org, 50, nil)
	if err != nil {
		t.Fatal(err)
	}
	var row *store.AuditEntry
	for i := range items {
		if items[i].Action == audit.ActionHostEnroll {
			row = &items[i]
		}
	}
	if row == nil || row.ProjectID == nil || *row.ProjectID != pr.ID || !strings.Contains(string(row.Detail), `"via":"approval"`) || !strings.Contains(string(row.Detail), user.ID.String()) {
		t.Fatalf("audit %+v", row)
	}
	if strings.Contains(string(row.Detail), sec) || strings.Contains(string(row.Detail), cred) {
		t.Fatal("secret in audit")
	}
	if m, code := w.ask(sec, "pi0", nil); code != websocket.StatusPolicyViolation || m["error_code"] != "unauthenticated" {
		t.Fatalf("collect twice %#v %v", m, code)
	}
}

// TestEnrollRequestSeveralProjects: a host approved with several projects
// joins with each of them and has an audit row for each (api-v1 v1.146).
func TestEnrollRequestSeveralProjects(t *testing.T) {
	w := newEnrollWorld(t, EnrollConfig{VerificationURI: enrollURI})
	user, err := testuser.Google(w.ctx, w.st, testuser.Person{Subject: "enr", Email: "enr@x.test", Name: "E", At: w.now})
	if err != nil {
		t.Fatal(err)
	}
	org := w.st.PersonalOrg(user.ID)
	grants := []store.TokenGrant{}
	want := map[uuid.UUID]string{}
	for i, level := range []string{"deploy", "metrics"} {
		name := []string{"Shop", "Blog"}[i]
		pr, err := w.st.CreateProject(w.ctx, org, user.ID, name, strings.ToLower(name), w.now)
		if err != nil {
			t.Fatal(err)
		}
		grants = append(grants, store.TokenGrant{ProjectID: pr.ID, Level: level})
		want[pr.ID] = `"level":"` + level + `","project_id":"` + pr.ID.String() + `","project_name":"` + name + `","via":"approval"`
	}
	sec := newRequestSecret(t)
	first, _ := w.ask(sec, "pi0", nil)
	if _, err := w.st.ApproveEnrollRequest(w.ctx, first["user_code"].(string), store.EnrollApproval{OrgID: org, By: user.ID, Grants: grants}, w.now); err != nil {
		t.Fatal(err)
	}
	enrolled, _ := w.ask(sec, "pi0", nil)
	if enrolled["type"] != "enrolled" {
		t.Fatalf("enrolled %#v", enrolled)
	}
	hostID := uuid.MustParse(enrolled["host_id"].(string))
	if access, err := w.st.ListHostAccess(w.ctx, hostID); err != nil || len(access) != 2 {
		t.Fatalf("access %+v %v", access, err)
	}
	items, _, err := w.st.ListOrgAudit(w.ctx, org, 50, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range items {
		switch row.Action {
		case audit.ActionHostEnroll:
			if row.ProjectID != nil {
				t.Fatalf("host.enroll names one of several projects: %+v", row)
			}
		case audit.ActionHostAccessGrant:
			if row.ProjectID == nil || row.HostID == nil || *row.HostID != hostID || row.Via != audit.ViaAgent ||
				!strings.Contains(string(row.Detail), want[*row.ProjectID]) || !strings.Contains(string(row.Detail), user.ID.String()) {
				t.Fatalf("access row %+v %s", row, row.Detail)
			}
			delete(want, *row.ProjectID)
		}
	}
	if len(want) != 0 {
		t.Fatalf("projects without an access row: %v", want)
	}
}

// TestEnrollRequestRefusals: denied, expired, malformed, off, and the
// per-address limit (a known secret still answers past the limit).
func TestEnrollRequestRefusals(t *testing.T) {
	w := newEnrollWorld(t, EnrollConfig{VerificationURI: enrollURI})
	user, err := testuser.Google(w.ctx, w.st, testuser.Person{Subject: "enr2", Email: "enr2@x.test", Name: "E", At: w.now})
	if err != nil {
		t.Fatal(err)
	}
	denied := newRequestSecret(t)
	m, _ := w.ask(denied, "pi1", nil)
	if err := w.st.DenyEnrollRequest(w.ctx, m["user_code"].(string), user.ID, w.now); err != nil {
		t.Fatal(err)
	}
	if m, code := w.ask(denied, "pi1", nil); code != websocket.StatusPolicyViolation || m["error_code"] != "access_denied" {
		t.Fatalf("denied %#v %v", m, code)
	}
	expired := newRequestSecret(t)
	w.ask(expired, "pi2", nil)
	start := w.now
	w.now = w.now.Add(EnrollRequestTTL)
	if m, _ := w.ask(expired, "pi2", nil); m["error_code"] != "expired_token" {
		t.Fatalf("expired %#v", m)
	}
	w.now = start
	for _, bad := range []struct{ sec, host string }{{"short", "pi"}, {newRequestSecret(t), "Bad Name"}} {
		if m, _ := w.ask(bad.sec, bad.host, nil); m["error_code"] != "bad_request" {
			t.Fatalf("bad %v %#v", bad, m)
		}
	}
	// os, arch and agent_version are bounded printable text (DD q0qn).
	for _, bad := range []map[string]any{
		{"os": strings.Repeat("l", 65)},
		{"arch": "arm\x1b[2J"},
		{"agent_version": "0.2 22"},
	} {
		if m, _ := w.askWith(newRequestSecret(t), "pi9", nil, bad); m["error_code"] != "bad_request" {
			t.Fatalf("bad info %v %#v", bad, m)
		}
	}
	// Two made so far from 127.0.0.1; three more are allowed, then the limit.
	known := newRequestSecret(t)
	w.ask(known, "pi3", nil)
	w.ask(newRequestSecret(t), "pi4", nil)
	w.ask(newRequestSecret(t), "pi5", nil)
	if m, _ := w.ask(newRequestSecret(t), "pi6", nil); m["error_code"] != "rate_limited" {
		t.Fatalf("limit %#v", m)
	}
	if m, _ := w.ask(known, "pi3", nil); m["type"] != "enroll_pending" {
		t.Fatalf("known past the limit %#v", m)
	}
	// The limit is per address: a trusted proxy's X-Forwarded-For counts.
	w.hub.SetEnroll(EnrollConfig{VerificationURI: enrollURI, TrustedProxy: "127.0.0.1"})
	if m, _ := w.ask(newRequestSecret(t), "pi7", http.Header{"X-Forwarded-For": {"198.51.100.7"}}); m["type"] != "enroll_pending" {
		t.Fatalf("other address %#v", m)
	}
	w.hub.SetEnroll(EnrollConfig{Off: true, VerificationURI: enrollURI})
	if m, _ := w.ask(known, "pi3", nil); m["error_code"] != "unsupported" {
		t.Fatalf("off %#v", m)
	}
	w.hub.SetEnroll(EnrollConfig{})
	if m, _ := w.ask(known, "pi3", nil); m["error_code"] != "unsupported" {
		t.Fatalf("no uri %#v", m)
	}
}
