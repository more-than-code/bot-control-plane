package api

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/more-than-code/bot-control-plane/api/internal/agentws"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// How long a project keeps its logs (api-v1 v1.153, agent-protocol v1.44).

// limitAgent answers edge tasks and keeps the newest log_limits it was sent.
type limitAgent struct {
	t    *testing.T
	conn *websocket.Conn
	mu   sync.Mutex
	last any
	sent int
}

func (a *limitAgent) take(frame map[string]any) {
	if cfg, ok := frame["config"].(map[string]any); ok {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.last = cfg["log_limits"]
		a.sent++
	}
}

func (a *limitAgent) run() {
	for {
		_, b, err := a.conn.Read(context.Background())
		if err != nil {
			return
		}
		var msg map[string]any
		if json.Unmarshal(b, &msg) != nil {
			return
		}
		a.take(msg)
		if msg["type"] == "task" {
			raw, _ := json.Marshal(edgeAgent(msg))
			_ = a.conn.Write(context.Background(), websocket.MessageText, raw)
		}
	}
}

func (a *limitAgent) want(want string) {
	a.t.Helper()
	var w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		a.t.Fatal(err)
	}
	var last any
	for range 200 {
		a.mu.Lock()
		last = a.last
		a.mu.Unlock()
		if reflect.DeepEqual(last, w) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	a.t.Fatalf("log_limits %v, want %s", last, want)
}

func putLogLimit(w *world, tok string, project uuid.UUID, body string) (int, envelope) {
	return w.do(tok, http.MethodPut, "/v1/projects/"+project.String()+"/log-limit", body)
}

func TestLogLimitSetting(t *testing.T) {
	f := newBKFixture(t)
	id := f.sc.project.ID
	read := func(tok string) map[string]any {
		t.Helper()
		status, env := f.do(tok, http.MethodGet, "/v1/projects/"+id.String()+"/log-limit", "")
		mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
		return objectPayload(t, env)
	}
	if got := read(f.mcp); got["log_limit"] != nil || got["deploy_days"] != float64(30) || got["next_check"] != nil || len(got["hosts"].([]any)) != 0 {
		t.Fatalf("at the start: %v", got)
	}
	good := `{"days":14,"hour":3,"tz":"Pacific/Auckland"}`
	for _, tok := range []string{f.viewer, f.mcp} {
		if status, env := putLogLimit(f.world, tok, id, good); status != http.StatusForbidden {
			t.Fatal(status, env)
		}
	}
	for _, body := range []string{
		`{"days":6,"hour":3,"tz":"UTC"}`, `{"days":366,"hour":3,"tz":"UTC"}`, `{"days":30,"hour":24,"tz":"UTC"}`, `{"days":30,"hour":-1,"tz":"UTC"}`,
		`{"days":30,"hour":3}`, `{"days":30,"tz":"UTC"}`, `{"days":30,"hour":3,"tz":""}`, `{"days":30,"hour":3,"tz":"Local"}`, `{"days":30,"hour":3,"tz":"Mars/Base"}`,
		`{"days":30,"hour":3,"tz":"../../etc/passwd"}`, `{"hour":3}`, `{"days":"30","hour":3,"tz":"UTC"}`, `{"days":30,"hour":3,"tz":"UTC","x":1}`,
	} {
		if status, env := putLogLimit(f.world, f.tok, id, body); status != http.StatusBadRequest {
			t.Fatal(body, status, env)
		}
	}
	for range 2 { // the second one changes nothing
		status, env := putLogLimit(f.world, f.tok, id, good)
		mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	}
	got := read(f.viewer)
	if !reflect.DeepEqual(got["log_limit"], map[string]any{"days": float64(14), "hour": float64(3), "tz": "Pacific/Auckland"}) || got["deploy_days"] != float64(14) || got["next_check"] == nil {
		t.Fatalf("saved: %v", got)
	}
	// A project's longer limit keeps no saved lines longer than the server does.
	status, env := putLogLimit(f.world, f.tok, id, `{"days":90,"hour":3,"tz":"UTC"}`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if got := objectPayload(t, env); got["deploy_days"] != float64(30) {
		t.Fatal(got)
	}
	setLimits(t, f.srv, map[string]string{limits.DeployLinesKeep: "8"})
	if got := read(f.tok); got["deploy_days"] != float64(8) {
		t.Fatal(got)
	}
	status, env = putLogLimit(f.world, f.tok, id, `{"days":null}`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if got := read(f.tok); got["log_limit"] != nil {
		t.Fatal(got)
	}
	var details []string
	rows, _, err := f.mem.ListAudit(context.Background(), id, 50, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Action == audit.ActionProjectLogLimit && row.Decision == "allowed" {
			details = append(details, string(row.Detail))
		}
	}
	slices.Reverse(details)
	if want := []string{
		`{"from":"no limit","to":"14 days, 03:00 Pacific/Auckland"}`,
		`{"from":"14 days, 03:00 Pacific/Auckland","to":"90 days, 03:00 UTC"}`,
		`{"from":"90 days, 03:00 UTC","to":"no limit"}`,
	}; !slices.Equal(details, want) && !slices.Equal(details, []string{want[2], want[1], want[0]}) {
		t.Fatal(details)
	}
}

func TestNextLogCheck(t *testing.T) {
	limit := store.LogLimit{Days: 30, Hour: 3, TZ: "Pacific/Auckland"} // UTC+13 in January
	for now, want := range map[string]string{
		"2027-01-04T13:59:59Z": "2027-01-04T14:00:00Z",
		"2027-01-04T14:00:00Z": "2027-01-05T14:00:00Z",
		"2027-01-04T20:00:00Z": "2027-01-05T14:00:00Z",
	} {
		at, _ := time.Parse(time.RFC3339, now)
		if got := nextLogCheck(limit, at).Format(time.RFC3339); got != want {
			t.Errorf("after %s: %s, want %s", now, got, want)
		}
	}
}

// Two projects with an address on one host: the host is told both limits, its
// web server follows the shorter one, and what it reports shows on the page and
// in the bell.
func TestLogLimitOnAHost(t *testing.T) {
	c := newEdgeCast(t)
	w, ctx := c.w, context.Background()
	w.hub.SetLogLimitHooks(agentws.LogLimitHooks{Limits: w.srv.HostLogLimits, Checked: w.srv.LogCheckHook})
	c.verifiedDomain(t, "example.com")
	createImage(t, w, c.tok, c.sc.project.ID, "web", webSpec)
	c.planAndConfirm(t, c.tok, "web", `[{"hostname":"app.example.com","port":8788}]`, "r1")
	other, err := seedProject(ctx, w.mem, c.sc.project.OrgID, c.owner.ID, "Other", "other", w.now)
	if err != nil {
		t.Fatal(err)
	}
	hostPath := "/v1/hosts/" + c.sc.host.ID.String()
	status, env := w.do(c.tok, http.MethodPut, hostPath+"/access/"+other.ID.String(), `{"level":"deploy"}`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")

	page := func(project uuid.UUID) map[string]any {
		t.Helper()
		status, env := w.do(c.tok, http.MethodGet, "/v1/projects/"+project.String()+"/log-limit", "")
		mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
		return objectPayload(t, env)
	}
	host := func() map[string]any {
		t.Helper()
		hosts := page(c.sc.project.ID)["hosts"].([]any)
		if len(hosts) != 1 {
			t.Fatalf("hosts %v", hosts)
		}
		return hosts[0].(map[string]any)
	}
	put := func(project uuid.UUID, body string) {
		t.Helper()
		status, env := putLogLimit(w, c.tok, project, body)
		mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	}

	// An older agent gets no such key, and the page asks for its upgrade.
	put(c.sc.project.ID, `{"days":30,"hour":3,"tz":"Pacific/Auckland"}`)
	old := sendHello(t, w, c.sc.host, c.sc.credPlain, c.sc.credID, edgePrograms(true), []any{ownedWeb(18788)})
	if cfg := readFrame(t, old)["config"].(map[string]any); cfg["log_limits"] != nil {
		t.Fatalf("an older agent got %v", cfg)
	}
	if got := host(); got["state"] != "upgrade" || got["name"] != c.sc.host.Name || got["web"] != nil {
		t.Fatalf("an older agent: %v", got)
	}
	old.CloseNow()

	programs := edgePrograms(true)
	programs["log_limits"] = true
	agent := &limitAgent{t: t, conn: sendHello(t, w, c.sc.host, c.sc.credPlain, c.sc.credID, programs, []any{ownedWeb(18788)})}
	go agent.run()
	mine := `{"project":"proj","days":30,"hour":3,"tz":"Pacific/Auckland"}`
	agent.want(`{"projects":[` + mine + `],"edge":null}`)
	if got := host(); got["state"] != "waiting" || got["web"] != nil {
		t.Fatalf("before the web server is on: %v", got)
	}
	// The flag stays between the agent and the API.
	_, env = w.do(c.tok, http.MethodGet, hostPath, "")
	if raw, _ := json.Marshal(env.Payload); strings.Contains(string(raw), "log_limits") {
		t.Fatal("the host answer shows the flag")
	}

	status, env = w.do(c.tok, http.MethodPut, hostPath+"/edge", `{"enabled":true}`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	edgeState(t, c)
	put(other.ID, `{"days":7,"hour":5,"tz":"UTC"}`)
	theirs := `{"project":"other","days":7,"hour":5,"tz":"UTC"}`
	// Other has no address, so its shorter limit doesn't count for the web server.
	agent.want(`{"projects":[` + theirs + `,` + mine + `],"edge":{"days":30,"hour":3,"tz":"Pacific/Auckland"}}`)
	if web := host()["web"].(map[string]any); web["state"] != "waiting" {
		t.Fatalf("web %v", web)
	}

	report := func(project, at, entry, reason string, days int) {
		t.Helper()
		result := "ok"
		if reason != "" {
			result = "error"
		}
		writeFrame(t, agent.conn, map[string]any{"v": 1, "type": "log_limit", "project": project, "days": days, "at": at, "result": result, "entry": entry, "reason": reason})
	}
	wantState := func(of func() map[string]any, state string) map[string]any {
		t.Helper()
		var got map[string]any
		for range 200 {
			if got = of(); got["state"] == state {
				return got
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("state %v, want %s", got, state)
		return nil
	}
	web := func() map[string]any { return host()["web"].(map[string]any) }

	report("proj", "2026-10-13T10:00:00Z", "web", "down", 30)
	if got := wantState(host, "failed"); got["entry"] != "web" || got["reason"] != "down" || got["since"] != nil {
		t.Fatalf("%v", got)
	}
	report("", "2026-10-13T10:01:00Z", "", "failed", 30)
	wantState(web, "failed")
	project := c.sc.project.ID
	bell, _ := problemOf(t, w, store.ProblemLogLimit, logLimitSubject(c.sc.host.ID, &project))
	if bell.Level != store.ProblemNeedsAction || !strings.HasPrefix(bell.Detail, "web could not be started again") || bell.ResolvedAt != nil {
		t.Fatalf("bell %+v", bell)
	}
	edge, _ := problemOf(t, w, store.ProblemLogLimit, logLimitSubject(c.sc.host.ID, nil))
	if edge.Level != store.ProblemHeadsUp || edge.ProjectID != nil {
		t.Fatalf("edge bell %+v", edge)
	}
	sees := func(email string) (n int, hrefs []string) {
		t.Helper()
		user, err := w.mem.UserByEmail(ctx, email)
		if err != nil {
			t.Fatal(err)
		}
		reader, err := w.srv.newProblemReader(ctx, user.ID)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := reader.list(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range rows {
			if p.Kind == store.ProblemLogLimit {
				hrefs = append(hrefs, reader.href(ctx, p))
			}
		}
		slices.Sort(hrefs)
		return len(hrefs), hrefs
	}
	settings := "/projects/" + project.String() + "?tab=settings#log-limit"
	if _, got := sees("owner@ex.com"); !slices.Equal(got, []string{"/hosts/" + c.sc.host.ID.String() + "?tab=policy#edge", settings}) {
		t.Fatalf("the org's owner sees %v", got)
	}
	if _, got := sees("admin@ex.com"); !slices.Equal(got, []string{settings}) {
		t.Fatalf("a project admin sees %v", got)
	}
	if n, _ := sees("viewer@ex.com"); n != 0 {
		t.Fatal("a viewer sees it")
	}

	// Good again: from then on, and an older report that comes once more changes nothing.
	report("proj", "2026-10-13T11:00:00Z", "", "", 30)
	if got := wantState(host, "holds"); got["since"] != "2026-10-13T11:00:00Z" {
		t.Fatalf("%v", got)
	}
	report("proj", "2026-10-13T10:00:00Z", "web", "down", 30)
	report("", "2026-10-13T11:01:00Z", "", "", 30)
	wantState(web, "holds")
	wantState(host, "holds")
	for _, subject := range []string{logLimitSubject(c.sc.host.ID, &project), logLimitSubject(c.sc.host.ID, nil)} {
		if p, _ := problemOf(t, w, store.ProblemLogLimit, subject); p.ResolvedAt == nil {
			t.Fatalf("still open: %+v", p)
		}
	}
	// A shorter limit counts from its first check; a longer one at once.
	put(project, `{"days":10,"hour":3,"tz":"Pacific/Auckland"}`)
	wantState(host, "waiting")
	put(project, `{"days":60,"hour":3,"tz":"Pacific/Auckland"}`)
	wantState(host, "holds")

	// A frame that is not in the contract's form, or for a project without
	// access, changes nothing and keeps the connection.
	for _, bad := range []map[string]any{
		{"days": 3}, {"reason": "sorry", "result": "error"}, {"entry": "a b", "result": "error", "reason": "busy"}, {"at": "yesterday"}, {"extra": 1}, {"project": "nobody"},
	} {
		frame := map[string]any{"v": 1, "type": "log_limit", "project": "proj", "days": 60, "at": "2026-10-13T11:30:00Z", "result": "ok", "entry": "", "reason": ""}
		for k, v := range bad {
			frame[k] = v
		}
		writeFrame(t, agent.conn, frame)
	}
	report("proj", "2030-01-01T00:00:00Z", "web", "busy", 60) // a clock that is ahead counts as now
	if got := wantState(host, "failed"); got["checked_at"] != "2026-10-13T12:00:00Z" {
		t.Fatalf("%v", got)
	}

	// Off: the problem goes, and the host is told.
	put(project, `{"days":null}`)
	agent.want(`{"projects":[` + theirs + `],"edge":null}`)
	w.srv.sweepLogLimits(ctx)
	if p, _ := problemOf(t, w, store.ProblemLogLimit, logLimitSubject(c.sc.host.ID, &project)); p.ResolvedAt == nil {
		t.Fatalf("open after the limit was removed: %+v", p)
	}
	put(project, `{"days":30,"hour":3,"tz":"UTC"}`)
	if got := host(); got["state"] != "waiting" {
		t.Fatalf("an old report counts for a new limit: %v", got)
	}

	// Less than deploy access: the host no longer keeps the project's limit.
	status, env = w.do(c.tok, http.MethodPut, hostPath+"/access/"+other.ID.String(), `{"level":"metrics"}`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	limitsNow, err := w.srv.HostLogLimits(ctx, c.sc.host)
	if err != nil || len(limitsNow.Projects) != 1 || limitsNow.Projects[0].Project != "proj" || limitsNow.Edge == nil {
		t.Fatalf("%+v %v", limitsNow, err)
	}
}

func TestLogStates(t *testing.T) {
	now := time.Date(2027, 1, 4, 0, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { v := now.Add(-d); return &v }
	host := store.Host{Programs: &store.HostPrograms{LogLimits: true}}
	for name, c := range map[string]struct {
		host  store.Host
		check store.LogCheck
		want  string
	}{
		"no programs": {store.Host{}, store.LogCheck{}, logLimitUpgrade},
		"none yet":    {host, store.LogCheck{}, logLimitWaiting},
		"holds":       {host, store.LogCheck{Days: 30, At: ago(time.Hour), Since: ago(99 * time.Hour)}, logLimitHolds},
		"was longer":  {host, store.LogCheck{Days: 31, At: ago(time.Hour), Since: ago(99 * time.Hour)}, logLimitWaiting},
		"failed":      {host, store.LogCheck{Days: 30, At: ago(time.Hour), Reason: "busy"}, logLimitFailed},
		"stale":       {host, store.LogCheck{Days: 30, At: ago(73 * time.Hour), Since: ago(99 * time.Hour)}, logLimitStale},
	} {
		if got := logStateOf(c.host, c.check, 30, now); got.State != c.want || (got.Since != nil) != (c.want == logLimitHolds) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
