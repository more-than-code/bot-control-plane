package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/backup"
)

// Moves of databases (api-v1 v1.93, spec docs/spec-database-backup.md).

// mvFixture is an rsFixture with the empty database new beside shop, and a
// program that knows marks.
type mvFixture struct {
	*rsFixture
	// marks is what each mode was given.
	marks map[string]string
	// reply answers a mode instead of a good run.
	reply map[string]string
}

var (
	mvSourceMarks = strings.Repeat("c", 64)
	mvTargetMarks = strings.Repeat("d", 64)
)

func newMVFixture(t *testing.T) *mvFixture {
	t.Helper()
	f := &mvFixture{rsFixture: newRSFixture(t), marks: map[string]string{}, reply: map[string]string{}}
	status, env := f.call(f.tok, http.MethodPut, f.path("/new"), f.settings(`,"schedule":{"every":"off"}`))
	if env.Code != "ok" {
		t.Fatal(status, env)
	}
	f.onRun(func(mode string, task map[string]any) map[string]any {
		marks, _ := bkEnv(task)[backup.EnvMarks].(string)
		f.rs.Lock()
		f.marks[mode] = marks
		reply := f.reply[mode]
		f.rs.Unlock()
		if mode == backup.ModeBackup || mode == backup.ModeRestore {
			f.safety(task)
		}
		if reply != "" {
			return bkReply(task, 1, `result {"v":1,"ok":false,"mode":"`+mode+`","reason":"`+reply+`"}`)
		}
		switch mode {
		case backup.ModeBackup:
			if marks == backup.MarksTake {
				return bkReply(task, 0, bkRestored("", `,"marks":"`+mvSourceMarks+`"`))
			}
		case backup.ModeRestore:
			if marks != "" {
				return bkReply(task, 0, bkRestored("restore", `,"marks":"`+mvTargetMarks+`"`))
			}
		case backup.ModeCheck:
			env := bkEnv(task)
			if env[backup.EnvDatabaseURL] == nil || env[backup.EnvDumpLink] != nil || env[backup.EnvIdentity] != nil || env[backup.EnvSchemas] != `["public"]` {
				t.Error("check environment")
			}
			return bkReply(task, 0, `result {"v":1,"ok":true,"mode":"check"}`)
		}
		return nil
	})
	return f
}

func (f *mvFixture) ask(tok, more string) (int, envelope) {
	f.t.Helper()
	return f.call(tok, http.MethodPost, "/v1/projects/"+f.sc.project.ID.String()+"/database-requests", `{"kind":"move","name":"new"`+more+`}`)
}

// asked is a new move request of an agent.
func (f *mvFixture) asked(mode string) (id string) {
	f.t.Helper()
	f.later(time.Second)
	status, env := f.ask(f.mcp, `,"from":"shop","mode":"`+mode+`"`)
	mustHTTP(f.t, status, env, http.StatusCreated, "ok", "ok")
	return objectPayload(f.t, env)["request_id"].(string)
}

// moved asks for a move and approves it as the person.
func (f *mvFixture) moved(mode, services string) (id string) {
	f.t.Helper()
	id = f.asked(mode)
	f.check()
	status, env := f.call(f.tok, http.MethodPost, rsPath(id, "/approve"), `{"name":"new","services":`+services+`}`)
	mustHTTP(f.t, status, env, http.StatusOK, "ok", "ok")
	return id
}

// move is where a move is, as an agent reads it.
func (f *mvFixture) move(id string) map[string]any {
	f.t.Helper()
	status, env := f.call(f.mcp, http.MethodGet, rsPath(id, ""), "")
	mustHTTP(f.t, status, env, http.StatusOK, "ok", "ok")
	v, _ := objectPayload(f.t, env)["move"].(map[string]any)["move"].(map[string]any)
	return v
}

func (f *mvFixture) sweeps(n int) {
	for range n {
		f.sweep()
	}
}

func mvRun(move map[string]any, step string) map[string]any {
	run, _ := move[step].(map[string]any)
	return run
}

func TestMoveRehearsalThenFinal(t *testing.T) {
	f := newMVFixture(t)
	id := f.moved("rehearsal", `[]`)
	if v := f.move(id); v["state"] != "running" || v["step"] != "backup" || v["restore"] != nil {
		t.Fatal(v)
	}
	// Neither database takes other work meanwhile.
	for _, name := range []string{"shop", "new"} {
		if _, env := f.call(f.mcp, http.MethodPost, f.path("/"+name+"/backup"), ""); env.Code != "conflict" {
			t.Fatal(name, env)
		}
	}
	f.sweep()
	if v := f.move(id); v["state"] != "running" || mvRun(v, "backup")["state"] != "succeeded" {
		t.Fatal(v)
	}
	f.sweeps(2)
	v := f.move(id)
	if v["state"] != "succeeded" || v["step"] != "restore" || v["check"] != nil || v["reason"] != nil || v["finished_at"] == nil {
		t.Fatal(v)
	}
	if did := f.took(); did != "backup, restore" || f.marks["backup"] != "" || f.marks["restore"] != backup.MarksEmpty {
		t.Fatal(did, f.marks)
	}

	id = f.asked("final")
	_, env := f.call(f.tok, http.MethodGet, rsPath(id, "/page"), "")
	page := objectPayload(t, env)
	source, target := page["source"].(map[string]any), page["target"].(map[string]any)
	if source["database"] != "shop" || target["database"] != "new" || target["host_name"] != "pi4" || page["reload"] != true || page["problem"] != "" || page["needs_passkey"] != true || len(page["service_choices"].([]any)) != 2 {
		t.Fatal(page)
	}
	id = f.moved("final", `["web","idle"]`)
	if env := f.web("restart"); env.Code != "conflict" || !strings.Contains(env.Msg, "moved") {
		t.Fatal(env)
	}
	f.sweeps(3)
	if env := f.web("run"); env.Code != "conflict" {
		t.Fatal("started before the move ended", env)
	}
	f.sweep()
	v = f.move(id)
	if v["state"] != "succeeded" || v["step"] != "check" || heldState(mvRun(v, "backup"), "web") != "left" || heldState(mvRun(v, "backup"), "idle") != "idle" {
		t.Fatal(v)
	}
	if did := f.took(); did != "stop web, backup, restore, check" {
		t.Fatal(did)
	}
	if f.marks["backup"] != backup.MarksTake || f.marks["restore"] != mvTargetMarks || f.marks["check"] != mvSourceMarks {
		t.Fatal(f.marks)
	}
	if mvRun(v, "check")["stored"] != false {
		t.Fatal("a check has no file")
	}
	f.sweeps(2)
	if did := f.took(); did != "" {
		t.Fatal(did)
	}
	// The person may use it again, for the new database or the old one.
	if env := f.web("run"); env.Code != "ok" {
		t.Fatal(env)
	}
	f.took()

	// The new database is the live one now, so it has to be empty.
	f.moved("rehearsal", `[]`)
	f.sweeps(3)
	if f.marks["restore"] != backup.MarksEmpty {
		t.Fatal(f.marks)
	}
	outcomes := []string{}
	for _, row := range f.mem.AllAudits() {
		if row.Action == audit.ActionDatabaseMoved {
			var detail map[string]any
			if err := json.Unmarshal(row.Detail, &detail); err != nil {
				t.Fatal(err)
			}
			outcomes = append(outcomes, detail["mode"].(string)+" "+*row.Result)
		}
	}
	if got := strings.Join(outcomes, ", "); got != "rehearsal succeeded, final succeeded, rehearsal succeeded" {
		t.Fatal(got)
	}
	f.noValue("log", f.logs.String())
}

func TestMoveFailures(t *testing.T) {
	for _, c := range []struct{ mode, reply, want, did string }{
		{backup.ModeBackup, "in_use", "in_use", "stop web, backup, start web"},
		{backup.ModeRestore, "not_empty", "not_empty", "stop web, backup, restore, start web"},
		{backup.ModeCheck, "changed", reasonMoveLateWrite, "stop web, backup, restore, check, start web"},
		{backup.ModeCheck, "in_use", "in_use", "stop web, backup, restore, check, start web"},
		// Nobody knows yet what the new database holds; the old one is whole.
		{backup.ModeRestore, "unknown", "unknown", "stop web, backup, restore, start web"},
	} {
		t.Run(c.mode+" "+c.reply, func(t *testing.T) {
			f := newMVFixture(t)
			f.reply[c.mode] = c.reply
			id := f.moved("final", `["web"]`)
			f.sweeps(4)
			v := f.move(id)
			if v["state"] != "failed" || noteCode(v["reason"]) != c.want || heldState(mvRun(v, "backup"), "web") != "started" {
				t.Fatal(v)
			}
			if did := f.took(); !strings.HasPrefix(did, c.did) {
				t.Fatal(did)
			}
			if env := f.web("restart"); env.Code != "ok" {
				t.Fatal(env)
			}
		})
	}
	t.Run("a service that does not stop", func(t *testing.T) {
		f := newMVFixture(t)
		f.stuck = true
		id := f.moved("final", `["web"]`)
		f.sweeps(2)
		if v := f.move(id); noteCode(v["reason"]) != reasonRunServiceStop || heldState(mvRun(v, "backup"), "web") != "started" {
			t.Fatal(v)
		}
	})
	t.Run("a host that turns busy after the stop", func(t *testing.T) {
		f := newMVFixture(t)
		f.onDeploy(hostBusy)
		id := f.moved("final", `["web"]`)
		f.sweeps(2)
		if v := f.move(id); noteCode(v["reason"]) != reasonRunHostBusy || heldState(mvRun(v, "backup"), "web") != "started" {
			t.Fatal(v)
		}
	})
	t.Run("too late", func(t *testing.T) {
		f := newMVFixture(t)
		id := f.moved("final", `["web"]`)
		f.advance(31 * time.Minute)
		f.later(0)
		f.sweeps(2)
		if v := f.move(id); noteCode(v["reason"]) != reasonRunWaited || f.took() != "" {
			t.Fatal(v)
		}
		if env := f.web("restart"); env.Code != "ok" {
			t.Fatal(env)
		}
	})
	t.Run("the target is removed", func(t *testing.T) {
		f := newMVFixture(t)
		id := f.moved("final", `["web"]`)
		f.sweep()
		if err := f.mem.RemoveDatabase(context.Background(), f.sc.project.ID, "new", f.owner.ID, f.at); err != nil {
			t.Fatal(err)
		}
		f.sweeps(2)
		if v := f.move(id); noteCode(v["reason"]) != reasonMoveGone || heldState(mvRun(v, "backup"), "web") != "started" {
			t.Fatal(v)
		}
	})
	t.Run("the source is removed while it waits", func(t *testing.T) {
		f := newMVFixture(t)
		id := f.moved("rehearsal", `[]`)
		if err := f.mem.RemoveDatabase(context.Background(), f.sc.project.ID, "shop", f.owner.ID, f.at); err != nil {
			t.Fatal(err)
		}
		f.sweeps(2)
		if v := f.move(id); v["state"] != "failed" || noteCode(v["reason"]) != reasonMoveGone || v["backup"] != nil {
			t.Fatal(v)
		}
	})
}

// TestMoveBackupIsNoProblem: a move that a person tries twice does not ring
// the bell about the ordinary backups.
func TestMoveBackupIsNoProblem(t *testing.T) {
	run := store.DatabaseRun{Kind: store.RunBackup}
	for reason, want := range map[string]bool{"in_use": true, "prepared": true, "uncounted": true, reasonRunServiceStop: true, "login": false, "": false} {
		if run.Reason = reason; onlyOfMove(run) != want {
			t.Error(reason)
		}
	}
}

func TestMoveRefusals(t *testing.T) {
	f := newMVFixture(t)
	for more, msg := range map[string]string{
		`,"from":"shop"`:                msgMoveMode,
		`,"from":"shop","mode":"both"`:  msgMoveMode,
		`,"mode":"final"`:               msgMoveFrom,
		`,"from":"nope","mode":"final"`: msgMoveFrom,
		`,"from":"new","mode":"final"`:  msgMoveFrom,
		`,"from":"shop","mode":"final","from_project_id":"` + uuid.NewString() + `"`: msgMoveFrom,
		`,"from":"shop","mode":"rehearsal","services":["web"]`:                       msgMoveRehearsal,
		`,"from":"shop","mode":"final","services":["never"]`:                         msgRestoreServices,
		`,"from":"shop","mode":"final","run_id":"` + uuid.NewString() + `"`:          msgMoveSettings,
		`,"from":"shop","mode":"final","schemas":["public"]`:                         msgMoveSettings,
	} {
		if _, env := f.ask(f.mcp, more); env.Code != "bad_request" || env.Msg != msg {
			t.Fatal(more, env)
		}
	}
	if _, env := f.ask(f.viewer, `,"from":"shop","mode":"final"`); env.Code != "forbidden" {
		t.Fatal(env)
	}

	id := f.asked("rehearsal")
	approve := func(tok, body string) envelope {
		t.Helper()
		_, env := f.call(tok, http.MethodPost, rsPath(id, "/approve"), body)
		return env
	}
	if env := approve(f.mcp, `{"name":"new","services":[]}`); env.Code != "forbidden" {
		t.Fatal(env)
	}
	for _, body := range []string{`{"name":"shop","services":[]}`, `{"services":[]}`, `{"name":"new","services":["web"]}`} {
		if env := approve(f.tok, body); env.Code != "bad_request" {
			t.Fatal(body, env)
		}
	}
	if env := approve(f.token(f.owner.ID), `{"name":"new","services":[]}`); env.Code != "step_up_required" {
		t.Fatal(env)
	}
	f.check()
	f.backUp()
	if env := approve(f.tok, `{"name":"new","services":[]}`); env.Code != "conflict" || env.Msg != msgMoveGoing {
		t.Fatal(env)
	}
	f.sweep()
	// The settings changed since the request.
	settings := strings.Replace(f.settings(`,"schedule":{"every":"off"}`), `["public"]`, `["public","extra"]`, 1)
	if _, env := f.call(f.tok, http.MethodPut, f.path("/new"), settings); env.Code != "ok" {
		t.Fatal(env)
	}
	if env := approve(f.tok, `{"name":"new","services":[]}`); env.Code != "conflict" || env.Msg != msgMoveSchemas {
		t.Fatal(env)
	}
	_, env := f.call(f.tok, http.MethodGet, rsPath(id, "/page"), "")
	if page := objectPayload(t, env); page["problem"] != msgMoveSchemas || page["source"] == nil {
		t.Fatal(page)
	}
}

func TestMoveFromAnotherProject(t *testing.T) {
	f := newMVFixture(t)
	ctx := context.Background()
	shop, err := f.mem.GetDatabase(ctx, f.sc.project.ID, "shop")
	if err != nil {
		t.Fatal(err)
	}
	other, err := seedProject(ctx, f.mem, f.sc.project.OrgID, f.owner.ID, "same", "same", f.at)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seedMember(ctx, f.mem, other.ID, f.reader.ID, "admin", f.owner.ID, f.at); err != nil {
		t.Fatal(err)
	}
	shop.ID, shop.ProjectID, shop.ProjectSlug = uuid.New(), other.ID, other.Slug
	if _, _, err := f.mem.PutDatabase(ctx, shop); err != nil {
		t.Fatal(err)
	}
	ask := func(tok string) envelope {
		t.Helper()
		_, env := f.call(tok, http.MethodPost, "/v1/projects/"+other.ID.String()+"/database-requests",
			`{"kind":"move","name":"shop","from":"shop","mode":"final","services":["web"],"from_project_id":"`+f.sc.project.ID.String()+`"}`)
		return env
	}
	// An admin of the target who may not read the source's secrets.
	if env := ask(f.viewer); env.Code != "bad_request" || env.Msg != msgMoveFrom {
		t.Fatal(env)
	}
	env := ask(f.mcp)
	if env.Code != "ok" {
		t.Fatal(env)
	}
	id := objectPayload(t, env)["request_id"].(string)
	_, env = f.call(f.tok, http.MethodGet, rsPath(id, "/page"), "")
	page := objectPayload(t, env)
	source, target := page["source"].(map[string]any), page["target"].(map[string]any)
	if source["project_slug"] != f.sc.project.Slug || target["project_slug"] != "same" || page["service_choices"].([]any)[0].(map[string]any)["suggested"] != true {
		t.Fatal(page)
	}
}

// TestDeploybotsOwnDatabase: neither a move nor a restore of the API's own
// database begins, so it never stops itself.
func TestDeploybotsOwnDatabase(t *testing.T) {
	f := newMVFixture(t)
	f.backUp()
	f.sweep()
	f.took()
	move := f.asked("final")
	_, env := f.request(f.mcp, "")
	restore := objectPayload(t, env)["request_id"].(string)
	approve := func(id, name string) envelope {
		f.check()
		_, env := f.call(f.tok, http.MethodPost, rsPath(id, "/approve"), `{"name":"`+name+`","services":["web"]}`)
		return env
	}
	db, err := f.mem.GetDatabase(t.Context(), f.sc.project.ID, "shop")
	if err != nil {
		t.Fatal(err)
	}
	is := func(server uuid.UUID, host, name string) bool {
		f.srv.ServerHostID, f.srv.OwnDatabase.Host, f.srv.OwnDatabase.Name = server, host, name
		own, err := f.srv.isOwnDatabase(t.Context(), db)
		if err != nil {
			t.Fatal(err)
		}
		return own
	}
	// Its URL is postgres://…@127.0.0.1:5432/shop.
	if is(db.HostID, "postgres", "deploybot") || is(uuid.New(), "127.0.0.1", "shop") || is(uuid.Nil, "db", "shop") || is(uuid.Nil, "", "") {
		t.Fatal("another database")
	}
	if !is(uuid.Nil, "127.0.0.1", "shop") || !is(db.HostID, "postgres", "shop") {
		t.Fatal("its own database")
	}
	for id, name := range map[string]string{move: "new", restore: "shop"} {
		if env := approve(id, name); env.Code != "conflict" || !strings.Contains(env.Msg, "Deploybot's own database") {
			t.Fatal(name, env)
		}
	}
	f.sweeps(2)
	if did := f.took(); did != "" {
		t.Fatal(did)
	}
}
