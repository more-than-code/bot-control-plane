package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/product-kit/server/mail/mailtest"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Built-in services off for one project (api-v1 v1.152, spec
// docs/spec-builtin-switch.md).

func switchBuiltIn(t *testing.T, w *world, tok string, project uuid.UUID, body string) (int, envelope) {
	t.Helper()
	return w.do(tok, http.MethodPut, "/v1/projects/"+project.String()+"/built-in", body)
}

func (f *bkFixture) turn(body string) map[string]any {
	f.t.Helper()
	status, env := switchBuiltIn(f.t, f.world, f.tok, f.sc.project.ID, body)
	mustHTTP(f.t, status, env, http.StatusOK, "ok", "ok")
	return objectPayload(f.t, env)["built_in"].(map[string]any)
}

func (f *bkFixture) mustBeOff(what string, status int, env envelope) {
	f.t.Helper()
	page := testConsoleOrigin + "/projects/" + f.sc.project.ID.String() + "?tab=databases"
	if status != http.StatusConflict || env.Code != codeBuiltInOff || env.Msg != msgJobsOff+": "+page {
		f.t.Fatalf("%s: %d %v", what, status, env)
	}
}

func TestBuiltInSwitch(t *testing.T) {
	f := newBKFixture(t)
	path := "/v1/projects/" + f.sc.project.ID.String()
	read := func(tok string) map[string]any {
		t.Helper()
		status, env := f.do(tok, http.MethodGet, path, "")
		mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
		return objectPayload(t, env)["built_in"].(map[string]any)
	}
	for _, name := range store.BuiltInNames() {
		if sw := read(f.mcp)[name].(map[string]any); sw["on"] != true || sw["off_at"] != nil {
			t.Fatalf("%s at the start: %v", name, sw)
		}
	}
	for tok, body := range map[string]string{f.viewer: `{"web":false}`, f.mcp: `{"web":false}`} {
		if status, env := switchBuiltIn(t, f.world, tok, f.sc.project.ID, body); status != http.StatusForbidden {
			t.Fatal(status, env)
		}
	}
	for _, body := range []string{`{}`, `{"web":null}`, `{"web":"off"}`, `{"sql":false}`} {
		if status, env := switchBuiltIn(t, f.world, f.tok, f.sc.project.ID, body); status != http.StatusBadRequest {
			t.Fatal(body, status, env)
		}
	}
	got := f.turn(`{"web":false,"file_copy":true}`)
	if sw := got["web"].(map[string]any); sw["on"] != false || sw["off_at"] != f.at.UTC().Format(time.RFC3339Nano) || sw["off_by"] != "Owner" {
		t.Fatal(sw)
	}
	if got["file_copy"].(map[string]any)["on"] != true || got["database_jobs"].(map[string]any)["on"] != true {
		t.Fatal(got)
	}
	// Off once more changes nothing, so the first time and one audit row stay.
	since := f.at
	f.advance(time.Hour)
	f.turn(`{"web":false}`)
	if sw := read(f.viewer)["web"].(map[string]any); sw["off_at"] != since.UTC().Format(time.RFC3339Nano) || sw["off_by"] != "Owner" {
		t.Fatal(sw)
	}
	rows, _, err := f.mem.ListAudit(context.Background(), f.sc.project.ID, 50, nil)
	if err != nil {
		t.Fatal(err)
	}
	var details []string
	for _, row := range rows {
		if row.Action == audit.ActionProjectBuiltIn && row.Decision == "allowed" {
			details = append(details, string(row.Detail))
		}
	}
	if strings.Join(details, " ") != `{"web":false}` {
		t.Fatal(details)
	}
	if sw := f.turn(`{"web":true}`)["web"].(map[string]any); sw["on"] != true || sw["off_at"] != nil || sw["off_by"] != nil {
		t.Fatal(sw)
	}
}

func TestDatabaseJobsOff(t *testing.T) {
	f := newRSFixture(t)
	ctx := context.Background()
	f.put(`,"test":"weekly","schedule":{"every":"daily","at":"03:00"}`)
	f.backUp()
	f.sweep()
	// The same schedule in another project of the same host.
	shop, err := f.mem.GetDatabase(ctx, f.sc.project.ID, "shop")
	if err != nil {
		t.Fatal(err)
	}
	other, err := seedProject(ctx, f.mem, f.sc.project.OrgID, f.owner.ID, "Other", "other", f.at)
	if err != nil {
		t.Fatal(err)
	}
	theirs := shop
	theirs.ID, theirs.ProjectID, theirs.ProjectSlug = uuid.New(), other.ID, other.Slug
	if _, _, err := f.mem.PutDatabase(ctx, theirs); err != nil {
		t.Fatal(err)
	}
	f.sweep()
	f.sweep()
	f.took()

	// A link made before, and a backup that waits.
	_, env := f.request(f.mcp, "")
	id := objectPayload(t, env)["request_id"].(string)
	f.backUp()
	box := &mailtest.Recorder{}
	f.srv.Mail = box
	f.turn(`{"database_jobs":false}`)
	f.srv.protectionMails.runs.Wait()
	if sent := box.Sent(); len(sent) != 1 || sent[0].To != f.owner.Email || sent[0].Subject != "Backups are off for Proj" || !strings.Contains(sent[0].Text, "?tab=databases") {
		t.Fatalf("emails %+v", sent)
	}
	f.sweep()
	if did := f.took(); did != "" {
		t.Fatal("it ran: " + did)
	}
	if run := f.runs()[0]; run["state"] != "failed" || noteCode(run["reason"]) != reasonRunTurnedOff {
		t.Fatal(run)
	}

	for _, what := range []string{"backup", "test"} {
		status, env := f.call(f.mcp, http.MethodPost, f.path("/shop/"+what), "")
		f.mustBeOff(what, status, env)
	}
	status, env := f.request(f.mcp, "")
	f.mustBeOff("a restore request", status, env)
	_, env = f.call(f.tok, http.MethodGet, rsPath(id, "/page"), "")
	missing := objectPayload(t, env)["missing"].([]any)
	if len(missing) != 1 || noteCode(missing[0]) != codeBuiltInOff {
		t.Fatal(missing)
	}
	f.check()
	status, env = f.call(f.tok, http.MethodPost, rsPath(id, "/approve"), `{"name":"shop","services":[]}`)
	f.mustBeOff("an earlier link", status, env)

	// Ten days: nothing runs or goes, and no problem opens. The other project goes on.
	files := f.storage.count()
	before := theirRuns(t, f.bkFixture, theirs.ID)
	for range 10 {
		f.later(24 * time.Hour)
		f.sweep()
		f.srv.sweepBackupProblems(ctx, f.at)
	}
	if did := f.took(); did != "" || f.storage.count() != files {
		t.Fatalf("ran %q, %d files of %d", did, f.storage.count(), files)
	}
	for _, kind := range []string{store.ProblemBackupStale, store.ProblemBackupFailed, store.ProblemRestoreTest} {
		if f.srv.problemOpen(ctx, kind, shop.ID.String()) || f.srv.problemOpen(ctx, kind, lateTestSubject(shop)) {
			t.Fatal(kind + " is open")
		}
	}
	if n := theirRuns(t, f.bkFixture, theirs.ID); n <= before {
		t.Fatalf("the other project has %d runs, had %d", n, before)
	}
	for kind, job := range f.jobs(f.tok) {
		if job["next_run_at"] != nil || job["off"] != true {
			t.Fatal(kind, job)
		}
	}
	_, env = f.call(f.tok, http.MethodGet, f.path(""), "")
	if db := objectPayload(t, env)["items"].([]any)[0].(map[string]any); db["next_run_at"] != nil || db["schedule"].(map[string]any)["every"] != "daily" {
		t.Fatal(db)
	}

	// On again: nothing at once, then the backup at its time and its test.
	f.turn(`{"database_jobs":true}`)
	f.sweep()
	f.srv.sweepBackupProblems(ctx, f.at)
	if did := f.took(); did != "" || f.srv.problemOpen(ctx, store.ProblemBackupStale, shop.ID.String()) {
		t.Fatalf("at once: %q", did)
	}
	now, err := f.mem.GetDatabase(ctx, f.sc.project.ID, "shop")
	if err != nil {
		t.Fatal(err)
	}
	if want := now.Schedule.Next(f.at, now.ID.String()); !now.NextRunAt.Equal(want) || !want.After(f.at) {
		t.Fatalf("next run %v, want %v", now.NextRunAt, want)
	}
	jobs := f.jobs(f.tok)
	if jobs["backup shop"]["off"] != false {
		t.Fatal(jobs)
	}
	if next := now.NextRunAt.UTC().Format(time.RFC3339Nano); jobs["backup shop"]["next_run_at"] != next || jobs["test shop"]["next_run_at"] != next {
		t.Fatal(jobs)
	}
	f.later(now.NextRunAt.Sub(f.at) + time.Second)
	f.sweep()
	f.sweep()
	if did := f.took(); did != "backup, test" {
		t.Fatal(did)
	}
	if n := len(box.Sent()); n != 1 {
		t.Fatalf("%d emails", n)
	}
}

func theirRuns(t *testing.T, f *bkFixture, id uuid.UUID) int {
	t.Helper()
	runs, err := f.mem.ListRuns(context.Background(), id, store.RunBackup, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, run := range runs {
		if run.Reason == reasonRunTurnedOff {
			t.Fatal("another project's run was turned off")
		}
	}
	return len(runs)
}

// A move that has begun goes on to its end. One that waits does not begin.
func TestMoveWhileJobsGoOff(t *testing.T) {
	f := newMVFixture(t)
	f.sweep()
	waiting := f.moved("rehearsal", `[]`)
	f.turn(`{"database_jobs":false}`)
	f.sweeps(3)
	if move := f.move(waiting); move["state"] != "failed" || noteCode(move["reason"]) != reasonRunTurnedOff {
		t.Fatal(move)
	}
	status, env := f.ask(f.mcp, `,"from":"shop","mode":"rehearsal"`)
	f.mustBeOff("a move request", status, env)

	f.turn(`{"database_jobs":true}`)
	begun := f.moved("rehearsal", `[]`)
	f.sweep()
	if move := f.move(begun); mvRun(move, "backup")["state"] != "succeeded" || move["state"] != "running" {
		t.Fatal(move)
	}
	f.turn(`{"database_jobs":false}`)
	f.sweeps(4)
	if move := f.move(begun); move["state"] != "succeeded" {
		t.Fatal(move)
	}
}

func TestFileCopyOff(t *testing.T) {
	f := newVCFixture(t)
	turn := func(on string) {
		t.Helper()
		status, env := switchBuiltIn(t, f.world, f.tok, f.sc.project.ID, `{"file_copy":`+on+`}`)
		mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	}
	refusal := msgCopyOff + ": " + testConsoleOrigin + "/projects/" + f.sc.project.ID.String() + "?tab=catalog"
	f.asked(store.VolumeCopyRehearsal, "")
	turn("false")
	if status, env := f.ask(f.mcp, f.body(store.VolumeCopyRehearsal, "")); status != http.StatusConflict || env.Code != codeBuiltInOff || env.Msg != refusal {
		t.Fatal(status, env)
	}
	if problem := f.page()["problem"]; problem != msgCopyOff {
		t.Fatal(problem)
	}
	if status, env := f.approve(""); status != http.StatusConflict || env.Code != codeBuiltInOff || env.Msg != refusal {
		t.Fatal(status, env)
	}
	turn("true")
	status, env := f.approve("")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if c := f.copied(); c.State != store.RunQueued {
		t.Fatal(c.State)
	}
	turn("false")
	f.failed(reasonRunTurnedOff)
}

// Web server off for one project: its addresses leave the host's settings,
// another project's stay, and all come back.
func TestWebOff(t *testing.T) {
	c := newEdgeCast(t)
	w := c.w
	c.verifiedDomain(t, "example.com")
	createImage(t, w, c.tok, c.sc.project.ID, "web", webSpec)
	c.planAndConfirm(t, c.tok, "web", `[{"hostname":"app.example.com","port":8788}]`, "r1")
	// Another project's address on the same host.
	other, err := seedProject(context.Background(), w.mem, c.sc.project.OrgID, c.owner.ID, "Other", "other", w.now)
	if err != nil {
		t.Fatal(err)
	}
	id := c.verifiedDomain(t, "other.org")
	for path, body := range map[string]string{
		c.org + "/domains/" + id + "/assignments":                             `{"assignments":[{"project_id":"` + other.ID.String() + `","pattern":"@"}]}`,
		"/v1/hosts/" + c.sc.host.ID.String() + "/access/" + other.ID.String(): `{"level":"deploy"}`,
	} {
		status, env := w.do(c.tok, http.MethodPut, path, body)
		mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	}
	createImage(t, w, c.tok, other.ID, "web", strings.Replace(webSpec, "18788", "18789", 1))
	theirs := c
	theirs.sc.project = other
	theirs.planAndConfirm(t, c.tok, "web", `[{"hostname":"other.org","port":8788}]`, "o1")
	theirWeb := ownedWeb(18789)
	theirWeb["name"], theirWeb["container_name"], theirWeb["owner"] = "deploybot-other-web", "deploybot-other-web", map[string]any{"kind": "image", "project": "other", "entry": "web"}
	conn := helloAgent(t, w, c.sc.host, c.sc.credPlain, c.sc.credID, edgePrograms(true), []any{ownedWeb(18788), theirWeb})
	tasks := watchTasks(t, conn, edgeAgent)
	status, env := w.do(c.tok, http.MethodPut, "/v1/hosts/"+c.sc.host.ID.String()+"/edge", `{"enabled":true}`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	config := func() string {
		t.Helper()
		if s := edgeState(t, c); s["status"] != "applied" || s["enabled"] != true {
			t.Fatalf("edge %v", s)
		}
		raw, _ := json.Marshal(lastTask(t, tasks, "edge_apply")["spec"].(map[string]any)["config"])
		if !strings.Contains(string(raw), "other.org") {
			t.Fatal("the other project's address is gone")
		}
		return string(raw)
	}
	if !strings.Contains(config(), "app.example.com") {
		t.Fatal("not served at the start")
	}
	state := func() any {
		t.Helper()
		_, env := w.do(c.tok, http.MethodGet, c.entryPath("web"), "")
		return objectPayload(t, env)["items"].([]any)[0].(map[string]any)["state"]
	}

	turn := func(on string) {
		t.Helper()
		status, env := switchBuiltIn(t, w, c.tok, c.sc.project.ID, `{"web":`+on+`}`)
		mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	}
	turn("false")
	if strings.Contains(config(), "app.example.com") || state() != "pending" {
		t.Fatalf("still served: %v", state())
	}
	if n := edgeState(t, c)["routes"]; n != float64(1) {
		t.Fatalf("%v routes", n)
	}
	plan, _ := c.planAndConfirm(t, c.tok, "web", `[{"hostname":"app.example.com","port":8788},{"hostname":"www.example.com","port":8788}]`, "r2")
	if !strings.Contains(plan, "(pending: the web server is turned off for this project)") {
		t.Fatal(plan)
	}
	if strings.Contains(config(), "example.com") {
		t.Fatal("a new address is served")
	}
	turn("true")
	if cfg := config(); !strings.Contains(cfg, "app.example.com") || !strings.Contains(cfg, "www.example.com") || state() != "live" {
		t.Fatal(cfg)
	}
}

// Deploybot's own project keeps its web server, or nobody could turn it on.
func TestWebStaysForDeploybotItself(t *testing.T) {
	f := newBKFixture(t)
	createImage(t, f.world, f.tok, f.sc.project.ID, "api", `{"kind":"service","image":"ghcr.io/more-than-code/deploybot-server"}`)
	if status, env := switchBuiltIn(t, f.world, f.tok, f.sc.project.ID, `{"web":false}`); status != http.StatusConflict || env.Msg != msgBuiltInOwn {
		t.Fatal(status, env)
	}
	f.turn(`{"file_copy":false}`)
}
