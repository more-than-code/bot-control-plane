package api

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/passkey/passkeytest"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/feedback"
	"github.com/more-than-code/product-kit/server/feedback/feedbacktest"
	"github.com/more-than-code/product-kit/server/oauth/connect/connecttest"
)

// Reports about Deploybot itself (api-v1 v1.115, docs/spec-support-agent.md, step 1).

const testSealKey = "t1:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="

func TestRedactReport(t *testing.T) {
	for in, want := range map[string]string{
		"postgres://u:pw@db/x fails":                                   "postgres://[REDACTED]@db/x fails",
		"redis://:p%40ss@h:6379":                                       "redis://[REDACTED]@h:6379",
		"https://ghp_abcdefghij0123456789@github.com/o":                "https://[REDACTED]@github.com/o",
		"API_KEY=abc123":                                               "API_KEY=[REDACTED]",
		`{"password": "two words", "a": 1}`:                            `{"password": [REDACTED], "a": 1}`,
		"db_password : hunter2, then":                                  "db_password : [REDACTED], then",
		"Authorization: Bearer abc.def":                                "Authorization: [REDACTED]",
		"curl -H 'x: bearer abc123def'":                                "curl -H 'x: bearer [REDACTED]'",
		"my password is hunter2xyz and":                                "my password is [REDACTED] and",
		"deploybot --token t0k3nvalue x":                               "deploybot --token [REDACTED] x",
		"I used ghp_abcdefghij0123456789abcd here":                     "I used [REDACTED] here",
		"key AKIAABCDEFGHIJKLMNOP.":                                    "key [REDACTED].",
		"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.abc-_1 x":                "[REDACTED] x",
		"a\n-----BEGIN PRIVATE KEY-----\nMIIE\n":                       "a\n[REDACTED]",
		"-----BEGIN X-----\nq\n-----END X-----\nb":                     "[REDACTED]\nb",
		"The password field stays empty after a reload.":               "The password field stays empty after a reload.",
		"The secret values page and the token list":                    "The secret values page and the token list",
		"Ask at support@deploybot.dev, see https://deploybot.dev/docs": "Ask at support@deploybot.dev, see https://deploybot.dev/docs",
	} {
		if got := redactReport(in); got != want {
			t.Errorf("%q\n got %q\nwant %q", in, got, want)
		}
	}
}

func TestReportRoute(t *testing.T) {
	id := uuid.NewString()
	for in, want := range map[string]string{
		"/": "/", "/hosts/" + id: "/hosts/{id}", "/hosts/" + id + "/?tab=x": "/hosts/{id}", "/account/help#a": "/account/help", "/account/chats": "/account/chats", "/account/reports": "/account/reports",
		"/invite/s3cret-token": "/invite/{id}", "/projects": "/projects", "/projects/": "/projects",
		"": "", "/hosts": "", "/hosts/a/b": "", "/acme-corp": "", "https://x/hosts/1": "", "/hosts//": "",
	} {
		if got := reportRoute(in); got != want {
			t.Errorf("%q is %q, want %q", in, got, want)
		}
	}
}

type reportWorld struct {
	*pkWorld
	dd      *feedbacktest.DD
	service *connecttest.Service
	owner   store.User
	tok     string
	phone   *passkeytest.Authenticator
}

// testReportLimits are not the defaults, so a limit that ignores its setting
// fails a test.
var testReportLimits = ReportLimits{Reports: 12, PersonReports: 7, PersonAdditions: 6, ReportAdditions: 4}

func newReportWorld(t *testing.T) *reportWorld {
	t.Helper()
	pw := newPKWorld(t)
	rw := &reportWorld{pkWorld: pw, dd: feedbacktest.NewDD(t), service: connecttest.NewService(t), phone: passkeytest.New(testConsoleOrigin)}
	f, err := NewFeedback(FeedbackOptions{
		URL: rw.service.URL, intake: rw.dd.URL, SealKey: testSealKey, ConsoleOrigin: testConsoleOrigin, Limits: func() ReportLimits { return testReportLimits },
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return pw.at },
	}, pw.mem.FeedbackReports(), pw.mem.FeedbackConnection())
	if err != nil {
		t.Fatal(err)
	}
	pw.srv.Feedback = f
	rw.owner = pw.user("alex@ex.com", "Alex")
	if err := pw.mem.SetServerOwner(rw.owner.ID); err != nil {
		t.Fatal(err)
	}
	rw.tok = pw.token(rw.owner.ID)
	addPasskey(t, pw.world, rw.tok, rw.phone, "Phone")
	return rw
}

// callback opens the address the service sends the browser back to and returns
// where the API sends it on.
func (rw *reportWorld) callback(t *testing.T, tok string, back *url.URL) string {
	t.Helper()
	if got := back.Scheme + "://" + back.Host + back.Path; got != testConsoleOrigin+feedbackCallbackPath {
		t.Fatalf("sent back to %s", got)
	}
	req, err := http.NewRequest(http.MethodGet, rw.http.URL+back.RequestURI(), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	res, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("callback %d", res.StatusCode)
	}
	return res.Header.Get("Location")
}

func (rw *reportWorld) start(t *testing.T) string {
	t.Helper()
	status, env, _ := pkCall(t, rw.world, rw.tok, http.MethodPost, "/v1/feedback-connection/connect",
		`{"credential":`+promptAnswer(t, rw.world, rw.tok, rw.phone, "connect_feedback", "")+`}`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	return objectPayload(t, env)["url"].(string)
}

func (rw *reportWorld) connect(t *testing.T) {
	t.Helper()
	if to := rw.callback(t, rw.tok, rw.service.Approve(t, rw.start(t), "Deploybot")); to != testConsoleOrigin+"/feedback-connection?result=connected" {
		t.Fatalf("connected goes to %s", to)
	}
	token, err := rw.srv.Feedback.connection.Token(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	rw.dd.Token = token.Secret()
}

func (rw *reportWorld) call(t *testing.T, tok, method, path, body string, wantStatus int, wantCode string) map[string]any {
	t.Helper()
	status, env, raw := pkCall(t, rw.world, tok, method, path, body)
	if status != wantStatus || env.Code != wantCode {
		t.Fatalf("%s %s: %d %s, want %d %s", method, path, status, raw, wantStatus, wantCode)
	}
	payload, _ := env.Payload.(map[string]any)
	return payload
}

func reportJSON(id, title, details string) string {
	raw, _ := json.Marshal(map[string]string{"report_id": id, "kind": "defect", "title": title, "details": details,
		"client": "web", "route": "/hosts/" + uuid.NewString() + "?tab=programs", "app_version": "v0.2.65"})
	return string(raw)
}

func (rw *reportWorld) lastPost(t *testing.T) (feedbacktest.Post, map[string]any) {
	t.Helper()
	posts := rw.dd.Posts()
	if len(posts) == 0 {
		t.Fatal("nothing was sent")
	}
	var body map[string]any
	if err := json.Unmarshal(posts[len(posts)-1].Body, &body); err != nil {
		t.Fatal(err)
	}
	return posts[len(posts)-1], body
}

func TestReports(t *testing.T) {
	rw := newReportWorld(t)
	mira := rw.user("mira.marker@ex.com", "Mira Marker")
	tok, agent := rw.token(mira.ID), tokenKind(t, rw.world, mira.ID, store.KindDelegated)

	// Not connected.
	if me := rw.call(t, tok, http.MethodGet, "/v1/me", "", 200, "ok"); me["reports"] != nil {
		t.Fatalf("reports offered: %v", me["reports"])
	}
	first := uuid.NewString()
	rw.call(t, tok, http.MethodPost, "/v1/reports", reportJSON(first, "a", "b"), 503, "reports_unavailable")
	rw.call(t, agent, http.MethodPost, "/v1/reports", `{"kind":"defect","title":"a","details":"b"}`, 503, "reports_unavailable")
	rw.connect(t)
	if me := rw.call(t, tok, http.MethodGet, "/v1/me", "", 200, "ok"); fmt.Sprint(me["reports"]) != "map[available:true]" {
		t.Fatalf("reports %v", me["reports"])
	}

	// Sent and stored without secrets, and without who sent it.
	sent := rw.call(t, tok, http.MethodPost, "/v1/reports", reportJSON(first, "Deploy fails API_KEY=abc123", "postgres://u:pw@db/x then ghp_abcdefghij0123456789"), 201, "ok")
	if sent["id"] != first || sent["title"] != "Deploy fails API_KEY=[REDACTED]" || sent["details"] != "postgres://[REDACTED]@db/x then [REDACTED]" || sent["created_at"] == nil {
		t.Fatalf("sent %v", sent)
	}
	post, body := rw.lastPost(t)
	text := string(post.Body) + post.Key
	for _, private := range []string{"abc123", "u:pw", "ghp_", mira.ID.String(), "marker", "Marker", "/hosts/" + strings.Repeat("0", 0) + "?"} {
		if strings.Contains(text, private) {
			t.Fatalf("%q was sent: %s", private, text)
		}
	}
	if !strings.Contains(text, `/hosts/{id}`) || !strings.Contains(text, roleNewUser) || !strings.Contains(text, "deploybot-web") || !strings.Contains(text, "user-report") {
		t.Fatalf("sent %v", body)
	}
	// The same report again is the same one.
	before := len(rw.dd.Posts())
	if again := rw.call(t, tok, http.MethodPost, "/v1/reports", reportJSON(first, "other", "words"), 201, "ok"); again["title"] != sent["title"] || len(rw.dd.Posts()) != before {
		t.Fatalf("again %v", again)
	}

	// An agent's report: its own client, and the same text that day is the same report.
	draft := `{"kind":"requirement","title":"Dark mode","details":"Please","report_id":"x","client":"web","route":"/users"}`
	byAgent := rw.call(t, agent, http.MethodPost, "/v1/reports", draft, 201, "ok")
	post, _ = rw.lastPost(t)
	if !strings.Contains(string(post.Body), "deploybot-mcp") || strings.Contains(string(post.Body), "/users") {
		t.Fatalf("agent's report %s", post.Body)
	}
	before = len(rw.dd.Posts())
	if again := rw.call(t, agent, http.MethodPost, "/v1/reports", draft, 201, "ok"); again["id"] != byAgent["id"] || len(rw.dd.Posts()) != before {
		t.Fatalf("an agent's retry %v", again)
	}
	rw.call(t, agent, http.MethodGet, "/v1/reports", "", 403, "forbidden")

	// Refused fields.
	for code, body := range map[string]string{
		"invalid_title": reportJSON(uuid.NewString(), "", "b"), "invalid_details": reportJSON(uuid.NewString(), "a", strings.Repeat("x", 4001)),
		"invalid_client": `{"report_id":"` + uuid.NewString() + `","kind":"defect","title":"a","details":"b","client":"mcp"}`,
		"invalid_body":   `[`, "invalid_report_id": `{}`,
	} {
		rw.call(t, tok, http.MethodPost, "/v1/reports", body, 400, code)
	}

	// My reports, more words, and deleting.
	list := rw.call(t, tok, http.MethodGet, "/v1/reports", "", 200, "ok")
	if items := list["items"].([]any); len(items) != 2 || list["next_cursor"] != nil {
		t.Fatalf("list %v", list)
	}
	if other := rw.call(t, rw.tok, http.MethodGet, "/v1/reports", "", 200, "ok"); len(other["items"].([]any)) != 0 {
		t.Fatalf("another person sees %v", other)
	}
	rw.call(t, tok, http.MethodGet, "/v1/reports?before=x", "", 400, "bad_request")
	addition := `{"addition_id":"` + uuid.NewString() + `","note":"TOKEN=zzz9 also at night"}`
	rw.call(t, tok, http.MethodPost, "/v1/reports/"+first+"/additions", addition, 201, "ok")
	if post, _ = rw.lastPost(t); !strings.Contains(string(post.Body), "TOKEN=[REDACTED] also at night") {
		t.Fatalf("addition %s", post.Body)
	}
	rw.call(t, tok, http.MethodPost, "/v1/reports/"+first+"/additions", `{"addition_id":"`+uuid.NewString()+`","note":"and at noon"}`, 201, "ok")
	list = rw.call(t, tok, http.MethodGet, "/v1/reports", "", 200, "ok")
	for _, item := range list["items"].([]any) {
		report := item.(map[string]any)
		additions, isList := report["additions"].([]any)
		if !isList || (report["id"] != first && len(additions) != 0) {
			t.Fatalf("additions of a report without any: %v", report)
		}
		if report["id"] != first {
			continue
		}
		var notes []string
		for _, a := range additions {
			addition := a.(map[string]any)
			if _, err := time.Parse(time.RFC3339, addition["created_at"].(string)); err != nil || len(addition) != 3 { // note, created_at, pictures
				t.Fatalf("addition %v", addition)
			}
			notes = append(notes, addition["note"].(string))
		}
		if strings.Join(notes, " | ") != "TOKEN=[REDACTED] also at night | and at noon" {
			t.Fatalf("notes %q", notes)
		}
	}
	rw.call(t, tok, http.MethodPost, "/v1/reports/"+first+"/additions", `{"addition_id":"`+uuid.NewString()+`"}`, 400, "invalid_note")
	rw.call(t, rw.tok, http.MethodPost, "/v1/reports/"+first+"/additions", addition, 404, "report_not_found")
	rw.call(t, rw.tok, http.MethodDelete, "/v1/reports/"+first, "", 404, "report_not_found")
	rw.call(t, tok, http.MethodDelete, "/v1/reports/x", "", 404, "report_not_found")
	rw.call(t, tok, http.MethodDelete, "/v1/reports/"+strings.ToUpper(first), "", 200, "ok")
	if post, _ = rw.lastPost(t); post.Path != "/api/intake/reports/delete" {
		t.Fatalf("delete went to %s", post.Path)
	}
	if list = rw.call(t, tok, http.MethodGet, "/v1/reports", "", 200, "ok"); len(list["items"].([]any)) != 1 {
		t.Fatalf("after deleting %v", list)
	}
	rw.call(t, tok, http.MethodPost, "/v1/reports/"+first+"/additions", addition, 410, "report_gone")
	rw.call(t, tok, http.MethodPost, "/v1/reports", reportJSON(first, "a", "b"), 410, "report_gone")

	// Defect Drainer is down: nothing is stored, and the same report can go later.
	rw.dd.Answer(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "stack trace", http.StatusInternalServerError)
	})
	late := uuid.NewString()
	status, env, raw := pkCall(t, rw.world, tok, http.MethodPost, "/v1/reports", reportJSON(late, "a", "b"))
	if status != http.StatusBadGateway || env.Code != "report_not_sent" || strings.Contains(raw, "stack") {
		t.Fatalf("%d %s", status, raw)
	}
	rw.dd.Answer(nil)
	rw.call(t, tok, http.MethodPost, "/v1/reports", reportJSON(late, "a", "b"), 201, "ok")

	// The day's reports over the form and over MCP together, the deleted one included.
	for i := range testReportLimits.PersonReports - 3 {
		rw.call(t, tok, http.MethodPost, "/v1/reports", reportJSON(uuid.NewString(), fmt.Sprint("n", i), "b"), 201, "ok")
	}
	rw.call(t, tok, http.MethodPost, "/v1/reports", reportJSON(uuid.NewString(), "eleven", "b"), 429, "rate_limited")
	rw.call(t, agent, http.MethodPost, "/v1/reports", `{"kind":"defect","title":"eleven","details":"b"}`, 429, "rate_limited")
	rw.call(t, rw.tok, http.MethodPost, "/v1/reports", reportJSON(uuid.NewString(), "someone else", "b"), 201, "ok")

	if n := settingsAudits(rw.world, audit.ActionReportDelete); n != 1 {
		t.Fatalf("%d deletes audited", n)
	}
	for _, row := range rw.mem.AllAudits() {
		if s := fmt.Sprint(row.Detail); strings.Contains(s, "REDACTED") || strings.Contains(s, "Dark mode") {
			t.Fatalf("text in the audit log: %s", s)
		}
	}

	// Defect Drainer ends the connection: reports are off until the owner connects again.
	rw.dd.Token = "another"
	rw.call(t, rw.tok, http.MethodPost, "/v1/reports", reportJSON(uuid.NewString(), "a", "b"), 503, "reports_unavailable")
	if got := rw.call(t, rw.tok, http.MethodGet, "/v1/feedback-connection", "", 200, "ok"); got["status"] != "ended" {
		t.Fatalf("connection %v", got)
	}
	if me := rw.call(t, tok, http.MethodGet, "/v1/me", "", 200, "ok"); me["reports"] != nil {
		t.Fatal("reports still offered")
	}
}

func TestReporterRole(t *testing.T) {
	w := newWorld(t)
	owner, admin, viewer := w.user("owner@ex.com", "Owner"), w.user("admin@ex.com", "Admin"), w.user("viewer@ex.com", "Viewer")
	sc := w.scene(owner, admin, viewer, w.user("spare@ex.com", "Spare"), w.user("extra@ex.com", "Extra"))
	alone := w.user("alone@ex.com", "Alone")
	orgAdmin := w.user("orgadmin@ex.com", "Org admin")
	if _, err := seedOrgMember(t.Context(), w.mem, sc.project.OrgID, orgAdmin.ID, store.OrgRoleAdmin, owner.ID, w.now); err != nil {
		t.Fatal(err)
	}
	for who, want := range map[uuid.UUID]string{owner.ID: roleOrgOwner, orgAdmin.ID: roleOrgAdmin, viewer.ID: roleProjectMember, alone.ID: roleNewUser} {
		if got, err := w.srv.reporterRole(t.Context(), who); err != nil || got != want {
			t.Errorf("%q %v, want %q", got, err, want)
		}
	}
}

// A person whose body is slow to arrive must not hold a place, so the body is
// read while every place is taken.
func TestReportBodyBeforePlace(t *testing.T) {
	rw := newReportWorld(t)
	for range reportSends {
		rw.srv.Feedback.slots <- struct{}{}
	}
	rw.call(t, rw.tok, http.MethodPost, "/v1/reports", "{", 400, "invalid_body")
	rw.call(t, rw.tok, http.MethodPost, "/v1/reports/"+uuid.NewString()+"/additions", "{", 400, "invalid_body")
}

func TestReportsOneAtATime(t *testing.T) {
	rw := newReportWorld(t)
	rw.connect(t)
	arrived, release := make(chan struct{}), make(chan struct{})
	rw.dd.Answer(func(w http.ResponseWriter, _ *http.Request) {
		close(arrived)
		<-release
		http.Error(w, "", http.StatusInternalServerError)
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		rw.call(t, rw.tok, http.MethodPost, "/v1/reports", reportJSON(uuid.NewString(), "a", "b"), 502, "report_not_sent")
	}()
	<-arrived
	rw.call(t, rw.tok, http.MethodPost, "/v1/reports", reportJSON(uuid.NewString(), "a", "b"), 409, "conflict")
	close(release)
	<-done
	rw.dd.Answer(nil)
	rw.call(t, rw.tok, http.MethodPost, "/v1/reports", reportJSON(uuid.NewString(), "a", "b"), 201, "ok")
}

func TestFeedbackConnection(t *testing.T) {
	rw := newReportWorld(t)
	mira := rw.user("mira@ex.com", "Mira")
	other := rw.token(mira.ID)
	const base = "/v1/feedback-connection"

	// Anyone but the owner: an address that does not exist.
	_, _, unknown := pkCall(t, rw.world, other, http.MethodGet, "/v1/no-such-route", "")
	for _, call := range [][3]string{
		{http.MethodGet, base, ""}, {http.MethodPost, base + "/connect", "{}"}, {http.MethodDelete, base, "{}"},
		{http.MethodGet, base + "/callback?state=x", ""}, {http.MethodGet, base + "/reports/7K4Q-M2XD", ""},
		{http.MethodPost, "/v1/me/passkey-prompt", `{"action":"connect_feedback"}`}, {http.MethodPost, "/v1/me/passkey-prompt", `{"action":"disconnect_feedback"}`},
	} {
		if status, _, raw := pkCall(t, rw.world, other, call[0], call[1], call[2]); status != http.StatusNotFound || raw != unknown {
			t.Fatalf("%s %s: %d %s", call[0], call[1], status, raw)
		}
	}

	if got := rw.call(t, rw.tok, http.MethodGet, base, "", 200, "ok"); got["status"] != "disconnected" {
		t.Fatalf("%v", got)
	}
	// A fresh passkey answer for this step, used once.
	rw.call(t, rw.tok, http.MethodPost, base+"/connect", "{}", 400, "bad_request")
	wrong := promptAnswer(t, rw.world, rw.tok, rw.phone, "disconnect_feedback", "")
	rw.call(t, rw.tok, http.MethodPost, base+"/connect", `{"credential":`+wrong+`}`, 403, "forbidden")
	answer := promptAnswer(t, rw.world, rw.tok, rw.phone, "connect_feedback", "")
	rw.call(t, rw.tok, http.MethodPost, base+"/connect", `{"credential":`+answer+`}`, 200, "ok")
	rw.call(t, rw.tok, http.MethodPost, base+"/connect", `{"credential":`+answer+`}`, 403, "forbidden")

	result := func(want, got string) {
		t.Helper()
		if got != testConsoleOrigin+"/feedback-connection?result="+want {
			t.Fatalf("goes to %s, want %s", got, want)
		}
	}
	result("denied", rw.callback(t, rw.tok, rw.service.Deny(t, rw.start(t))))
	// The attempt belongs to the session that started it.
	back := rw.service.Approve(t, rw.start(t), "Deploybot")
	result("expired", rw.callback(t, rw.token(rw.owner.ID), back))
	rw.connect(t)
	result("expired", rw.callback(t, rw.tok, back))
	got := rw.call(t, rw.tok, http.MethodGet, base, "", 200, "ok")
	if got["status"] != "connected" || got["project_name"] != "Deploybot" || got["connected_at"] == nil || strings.Contains(fmt.Sprint(got), rw.dd.Token) {
		t.Fatalf("%v", got)
	}

	// Find who sent a report by its code.
	id := uuid.NewString()
	rw.call(t, other, http.MethodPost, "/v1/reports", reportJSON(id, "a", "b"), 201, "ok")
	stored, err := rw.mem.GetReport(t.Context(), mira.ID, id)
	if err != nil || stored.Reference == "" {
		t.Fatalf("%+v %v", stored, err)
	}
	found := rw.call(t, rw.tok, http.MethodGet, base+"/reports/"+strings.ToLower(stored.Reference), "", 200, "ok")
	items := found["items"].([]any)
	if user := items[0].(map[string]any)["user"].(map[string]any); len(items) != 1 || user["email"] != "mira@ex.com" || user["name"] != "Mira" {
		t.Fatalf("%v", found)
	}
	rw.call(t, rw.tok, http.MethodGet, base+"/reports/0000-0000", "", 404, "report_not_found")
	rw.call(t, rw.tok, http.MethodGet, base+"/reports/x", "", 404, "report_not_found")
	if n := settingsAudits(rw.world, audit.ActionReportLookup); n != 1 {
		t.Fatalf("%d lookups audited", n)
	}

	// Disconnect ends the token at Defect Drainer too.
	token := rw.dd.Token
	gone := rw.call(t, rw.tok, http.MethodDelete, base, `{"credential":`+promptAnswer(t, rw.world, rw.tok, rw.phone, "disconnect_feedback", "")+`}`, 200, "ok")
	if gone["revoked"] != true || rw.service.Live(token) {
		t.Fatalf("%v", gone)
	}
	rw.call(t, rw.tok, http.MethodDelete, base, `{"credential":`+promptAnswer(t, rw.world, rw.tok, rw.phone, "disconnect_feedback", "")+`}`, 409, "conflict")
	if a, b := settingsAudits(rw.world, audit.ActionFeedbackConnect), settingsAudits(rw.world, audit.ActionFeedbackDisconnect); a != 1 || b != 1 {
		t.Fatalf("audited %d connects, %d disconnects", a, b)
	}

	// A server without BOT_FEEDBACK_URL.
	rw.srv.Feedback = nil
	if got := rw.call(t, rw.tok, http.MethodGet, base, "", 200, "ok"); got["status"] != "off" {
		t.Fatalf("%v", got)
	}
	rw.call(t, rw.tok, http.MethodPost, base+"/connect", "{}", 503, "reports_unavailable")
	rw.call(t, other, http.MethodPost, "/v1/reports", reportJSON(id, "a", "b"), 503, "reports_unavailable")
}

func TestNewFeedbackSettings(t *testing.T) {
	w := newWorld(t)
	for name, o := range map[string]FeedbackOptions{
		"seal key": {URL: "https://dd.example.com", SealKey: "not-a-key", ConsoleOrigin: testConsoleOrigin},
		"path":     {URL: "https://dd.example.com/api", SealKey: testSealKey, ConsoleOrigin: testConsoleOrigin},
		"http":     {URL: "http://dd.example.com", SealKey: testSealKey, ConsoleOrigin: testConsoleOrigin},
	} {
		if _, err := NewFeedback(o, w.mem.FeedbackReports(), w.mem.FeedbackConnection()); err == nil || strings.Contains(err.Error(), "not-a-key") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Two servers' keys give an agent's same text different ids.
	d := feedback.Draft{Kind: "defect", Title: "a", Details: "b"}
	ids := map[string]bool{}
	for _, key := range []string{testSealKey, strings.Replace(testSealKey, "AAEC", "AAED", 1)} {
		f, err := NewFeedback(FeedbackOptions{URL: "https://dd.example.com/", SealKey: key, ConsoleOrigin: testConsoleOrigin + "/", Limits: func() ReportLimits { return testReportLimits }, Log: slog.Default(), Now: time.Now},
			w.mem.FeedbackReports(), w.mem.FeedbackConnection())
		if err != nil {
			t.Fatal(err)
		}
		draftKey, err := f.draftKey(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		ids[feedback.DraftID(draftKey, "u", d, w.now)] = true
	}
	if len(ids) != 2 {
		t.Fatal("the draft ids do not depend on the key")
	}
}

// How many additions a report and a person get are settings.
func TestAdditionLimits(t *testing.T) {
	rw := newReportWorld(t)
	rw.connect(t)
	add := func(report string, status int, code string) {
		t.Helper()
		rw.call(t, rw.tok, http.MethodPost, "/v1/reports/"+report+"/additions", `{"addition_id":"`+uuid.NewString()+`","note":"more"}`, status, code)
	}
	var reports []string
	for range 3 {
		reports = append(reports, uuid.NewString())
		rw.call(t, rw.tok, http.MethodPost, "/v1/reports", reportJSON(reports[len(reports)-1], "a", "b"), 201, "ok")
	}
	for range testReportLimits.ReportAdditions {
		add(reports[0], 201, "ok")
	}
	add(reports[0], 409, "report_full")
	for range testReportLimits.PersonAdditions - testReportLimits.ReportAdditions {
		add(reports[1], 201, "ok")
	}
	add(reports[2], 429, "rate_limited")
}

// A changed limit counts for the next report.
func TestReportLimitsCountAtOnce(t *testing.T) {
	rw := newReportWorld(t)
	rw.connect(t)
	now := ReportLimits{Reports: 100, PersonReports: 1, PersonAdditions: 1, ReportAdditions: 1}
	f, err := NewFeedback(FeedbackOptions{URL: rw.service.URL, intake: rw.dd.URL, SealKey: testSealKey, ConsoleOrigin: testConsoleOrigin,
		Limits: func() ReportLimits { return now }, Log: slog.New(slog.DiscardHandler), Now: func() time.Time { return rw.at }}, rw.mem.FeedbackReports(), rw.mem.FeedbackConnection())
	if err != nil {
		t.Fatal(err)
	}
	rw.srv.Feedback = f
	first := uuid.NewString()
	send := func(id string, status int, code string) {
		t.Helper()
		rw.call(t, rw.tok, http.MethodPost, "/v1/reports", reportJSON(id, "a "+id, "b"), status, code)
	}
	add := func(status int, code string) {
		t.Helper()
		rw.call(t, rw.tok, http.MethodPost, "/v1/reports/"+first+"/additions", `{"addition_id":"`+uuid.NewString()+`","note":"more"}`, status, code)
	}
	send(first, 201, "ok")
	send(uuid.NewString(), 429, "rate_limited")
	now.PersonReports = 2
	send(uuid.NewString(), 201, "ok")
	add(201, "ok")
	now.PersonAdditions = 5
	add(409, "report_full")
	now.ReportAdditions = 2
	add(201, "ok")
	now.PersonReports, now.Reports = 10, 2
	send(uuid.NewString(), 503, "reports_unavailable")
}

// The server's own total holds over all people.
func TestReportsOfTheServerLimit(t *testing.T) {
	rw := newReportWorld(t)
	rw.connect(t)
	mira := rw.token(rw.user("mira@ex.com", "Mira").ID)
	for i := range testReportLimits.Reports {
		tok := rw.tok
		if i >= testReportLimits.PersonReports {
			tok = mira
		}
		rw.call(t, tok, http.MethodPost, "/v1/reports", reportJSON(uuid.NewString(), fmt.Sprint("n", i), "b"), 201, "ok")
	}
	rw.call(t, mira, http.MethodPost, "/v1/reports", reportJSON(uuid.NewString(), "over", "b"), 503, "reports_unavailable")
}
