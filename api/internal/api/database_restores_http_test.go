package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/backup"
)

// Tests and restores of backups (api-v1 v1.92, spec docs/spec-database-backup.md).

// rsFixture is a bkFixture whose host has the service web, which can be held,
// and whose program knows the modes test, restore and settle.
type rsFixture struct {
	*bkFixture
	rs     sync.Mutex
	states map[string]string // of the services' containers
	did    []string          // what the host did, such as "stop web" and "restore"
	stuck  bool              // services do not stop
	refuse bool              // services do not start
	run    func(mode string, task map[string]any) map[string]any
}

func newRSFixture(t *testing.T) *rsFixture {
	t.Helper()
	f := &rsFixture{bkFixture: newBKFixture(t), states: map[string]string{"web": "running", "idle": "exited"}}
	f.setStorage()
	createImage(t, f.world, f.tok, f.sc.project.ID, "web", `{"kind":"service","image":"nginx","env_sets":["db"]}`)
	createImage(t, f.world, f.tok, f.sc.project.ID, "idle", `{"kind":"service","image":"nginx"}`)
	createImage(t, f.world, f.tok, f.sc.project.ID, "never", `{"kind":"service","image":"nginx"}`)
	var found []store.Discovered
	for _, name := range []string{"web", "idle"} {
		container := "proj-" + name
		found = append(found, store.Discovered{Name: container, Kind: "container", ContainerName: &container, Owner: &store.DiscoveredOwner{Kind: "image", Project: f.sc.project.Slug, Entry: name}})
	}
	if err := f.mem.UpsertDiscovered(context.Background(), f.sc.host.ID, found, f.now, true, true); err != nil {
		t.Fatal(err)
	}
	f.onDeploy(func(task map[string]any) map[string]any {
		mode, _ := bkEnv(task)[backup.EnvMode].(string)
		f.log(mode)
		f.rs.Lock()
		run := f.run
		f.rs.Unlock()
		if run != nil {
			if reply := run(mode, task); reply != nil {
				return reply
			}
		}
		return f.goodRun(mode, task)
	})
	f.onOther(func(task map[string]any) map[string]any {
		kind, name := task["kind"].(string), task["spec"].(map[string]any)["entry"].(string)
		f.rs.Lock()
		defer f.rs.Unlock()
		if _, ok := f.states[name]; !ok {
			return nil
		}
		switch kind {
		case "image_stop":
			f.did = append(f.did, "stop "+name)
			if !f.stuck {
				f.states[name] = "exited"
			}
		case "image_start":
			f.did = append(f.did, "start "+name)
			if !f.refuse {
				f.states[name] = "running"
			}
		}
		reply := imageStatusReply(task)
		reply["payload"].(map[string]any)["status"].(map[string]any)["state"] = f.states[name]
		return reply
	})
	f.put(`,"schedule":{"every":"off"}`)
	f.backUp()
	f.sweep()
	f.took()
	return f
}

func (f *rsFixture) log(what string) {
	f.rs.Lock()
	f.did = append(f.did, what)
	f.rs.Unlock()
}

// took is what the host did since the last call.
func (f *rsFixture) took() string {
	f.rs.Lock()
	defer f.rs.Unlock()
	out := strings.Join(f.did, ", ")
	f.did = nil
	return out
}

func (f *rsFixture) set(fn func()) {
	f.rs.Lock()
	fn()
	f.rs.Unlock()
}

func (f *rsFixture) onRun(fn func(mode string, task map[string]any) map[string]any) {
	f.set(func() { f.run = fn })
}

// safety uploads a restore's safety backup.
func (f *rsFixture) safety(task map[string]any) { f.good(task) }

func (f *rsFixture) goodRun(mode string, task map[string]any) map[string]any {
	switch mode {
	case backup.ModeTest:
		return bkReply(task, 0, `result {"v":1,"ok":true,"mode":"test","server":180001,"tables":3,"rows":42}`)
	case backup.ModeRestore:
		f.safety(task)
		return bkReply(task, 0, bkRestored("restore", ""))
	case backup.ModeSettle:
		return bkReply(task, 0, bkRestored("settle", `,"restored":true`))
	}
	return f.good(task)
}

func bkRestored(mode, more string) string {
	sum := strings.Repeat("b", 64)
	return `result {"v":1,"ok":true,"mode":"` + mode + `","dump":{"bytes":5000,"sha256":"` + sum + `"},"manifest":{"bytes":300,"sha256":"` + sum + `"},"server":180001` + more + `}`
}

func (f *rsFixture) request(tok, more string) (int, envelope) {
	f.t.Helper()
	return f.call(tok, http.MethodPost, "/v1/projects/"+f.sc.project.ID.String()+"/database-requests", `{"kind":"restore","name":"shop"`+more+`}`)
}

func rsPath(id, action string) string { return "/v1/database-requests/" + id + action }

// approved asks for a restore as an agent and approves it as the person.
func (f *rsFixture) approved(services string) (id string) {
	f.t.Helper()
	f.later(time.Second)
	status, env := f.request(f.mcp, `,"services":`+services)
	mustHTTP(f.t, status, env, http.StatusCreated, "ok", "ok")
	id = objectPayload(f.t, env)["request_id"].(string)
	f.check()
	status, env = f.call(f.tok, http.MethodPost, rsPath(id, "/approve"), `{"name":"shop","services":`+services+`}`)
	mustHTTP(f.t, status, env, http.StatusOK, "ok", "ok")
	return id
}

func (f *rsFixture) check() {
	f.t.Helper()
	if status, env := passkeyCheck(f.t, f.world, f.tok, f.phone); env.Code != "ok" {
		f.t.Fatal(status, env)
	}
}

// restore is the run of a request, as an agent reads it.
func (f *rsFixture) restore(id string) map[string]any {
	f.t.Helper()
	status, env := f.call(f.mcp, http.MethodGet, rsPath(id, ""), "")
	mustHTTP(f.t, status, env, http.StatusOK, "ok", "ok")
	run, _ := objectPayload(f.t, env)["restore"].(map[string]any)["run"].(map[string]any)
	return run
}

func heldState(run map[string]any, name string) string {
	for _, v := range run["services"].([]any) {
		if m := v.(map[string]any); m["name"] == name {
			return m["state"].(string)
		}
	}
	return ""
}

func (f *rsFixture) web(action string) envelope {
	f.t.Helper()
	_, env := f.call(f.tok, http.MethodPost, catalogItem(f.sc.project.ID, "web")+"/"+action, `{"host_id":"`+f.sc.host.ID.String()+`","idempotency_key":"`+uuid.NewString()+`"}`)
	return env
}

func TestRestore(t *testing.T) {
	f := newRSFixture(t)
	status, env := f.request(f.mcp, `,"services":["web"],"reason":"lost rows"`)
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	req := objectPayload(t, env)
	id := req["request_id"].(string)
	if req["url"] != testConsoleOrigin+"/restore/"+id || req["settings"] != nil || f.restore(id) != nil {
		t.Fatal(req)
	}
	_, env = f.call(f.tok, http.MethodGet, rsPath(id, "/page"), "")
	page := objectPayload(t, env)
	choices := page["service_choices"].([]any)
	first, second := choices[0].(map[string]any), choices[1].(map[string]any)
	if len(choices) != 2 || first["name"] != "web" || first["uses"] != true || first["suggested"] != true || second["uses"] != false || second["suggested"] != false {
		t.Fatal(choices)
	}
	source := page["backup"].(map[string]any)
	if source["stored"] != true || page["from_database"] != "shop" || page["host_name"] != "pi4" || page["needs_passkey"] != true || page["reason"] != "lost rows" || len(page["missing"].([]any)) != 0 {
		t.Fatal(page)
	}

	approve := func(tok, body string) (int, envelope) {
		return f.call(tok, http.MethodPost, rsPath(id, "/approve"), body)
	}
	if _, env := approve(f.mcp, `{"name":"shop","services":[]}`); env.Code != "forbidden" {
		t.Fatal(env)
	}
	for _, body := range []string{`{"name":"Shop","services":["web"]}`, `{"services":["web"]}`, `{"name":"shop","services":["never"]}`, `{"name":"shop","services":["web","web"]}`} {
		if _, env := approve(f.tok, body); env.Code != "bad_request" {
			t.Fatal(body, env)
		}
	}
	if _, env := approve(f.token(f.owner.ID), `{"name":"shop","services":["web","idle"]}`); env.Code != "step_up_required" {
		t.Fatal(env)
	}
	f.check()
	status, env = approve(f.tok, `{"name":"shop","services":["web","idle"]}`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if run := f.restore(id); run["state"] != "queued" || heldState(run, "web") != "waiting" {
		t.Fatal(run)
	}
	if status, _ := approve(f.tok, `{"name":"shop","services":[]}`); status != http.StatusConflict {
		t.Fatal(status)
	}
	if env := f.web("restart"); env.Code != "conflict" || !strings.Contains(env.Msg, "shop") {
		t.Fatal(env)
	}

	f.onRun(func(mode string, task map[string]any) map[string]any {
		env := bkEnv(task)
		var files backup.Files
		if err := json.Unmarshal([]byte(env[backup.EnvFromFiles].(string)), &files); err != nil || files.Dump.Bytes != 5000 || files.Manifest.Bytes != 300 {
			t.Error("files", files, err)
		}
		for _, key := range []string{backup.EnvIdentity, backup.EnvFromDumpLink, backup.EnvFromManifestLink, backup.EnvDumpLink, backup.EnvManifestLink, backup.EnvReadDumpLink, backup.EnvReadManifestLink, backup.EnvDatabaseURL} {
			if !slices.Contains(task["spec"].(map[string]any)["secret_keys"].([]any), any(key)) || env[key] == "" {
				t.Error("not secret:", key)
			}
		}
		from, _ := url.Parse(env[backup.EnvFromDumpLink].(string))
		to, _ := url.Parse(env[backup.EnvDumpLink].(string))
		if from.Path == to.Path || !strings.Contains(from.Path, source["id"].(string)) {
			t.Error("links", from.Path, to.Path)
		}
		return nil
	})
	f.sweep()
	if did := f.took(); did != "stop web, restore, start web" {
		t.Fatal(did)
	}
	run := f.restore(id)
	if run["state"] != "succeeded" || run["stored"] != true || run["source_run_id"] != source["id"] || heldState(run, "web") != "started" || heldState(run, "idle") != "idle" {
		t.Fatal(run)
	}
	if env := f.web("restart"); env.Code != "ok" {
		t.Fatal(env)
	}
	// The restore's safety backup is itself a backup that can be restored.
	f.onRun(nil)
	status, env = f.request(f.mcp, `,"run_id":"`+run["id"].(string)+`"`)
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")

	actions := []string{}
	for _, row := range f.mem.AllAudits() {
		if strings.HasPrefix(row.Action, "database.restore") {
			actions = append(actions, row.Action+" "+row.Decision)
		}
	}
	if !slices.Contains(actions, audit.ActionDatabaseRestore+" "+audit.DecisionAllowed) || !slices.Contains(actions, audit.ActionDatabaseRestored+" "+audit.DecisionAllowed) {
		t.Fatal(actions)
	}
	f.noValue("log", f.logs.String())
}

func TestRestoreRequestRefusals(t *testing.T) {
	f := newRSFixture(t)
	other := uuid.NewString()
	for more, code := range map[string]string{
		`,"run_id":"x"`:              "bad_request",
		`,"run_id":"` + other + `"`:  "bad_request",
		`,"services":["never"]`:      "bad_request",
		`,"url_ref":"db.URL"`:        "bad_request",
		`,"schemas":["public"]`:      "bad_request",
		`,"services":["web","web"]`:  "bad_request",
		`,"host_id":"` + other + `"`: "bad_request",
	} {
		if _, env := f.request(f.mcp, more); env.Code != code {
			t.Errorf("%s: %v", more, env)
		}
	}
	if _, env := f.request(f.viewer, ""); env.Code != "forbidden" {
		t.Error(env)
	}
	// What was fine when it was asked for may not be when it is approved.
	_, env := f.request(f.mcp, "")
	id := objectPayload(t, env)["request_id"].(string)
	f.backUp()
	f.check()
	_, env = f.call(f.tok, http.MethodPost, rsPath(id, "/approve"), `{"name":"shop","services":[]}`)
	if env.Code != "conflict" || env.Msg != msgBackupGoing {
		t.Fatal(env)
	}
	f.sweep()
	f.advance(10 * time.Minute) // the host is offline now
	f.check()
	_, env = f.call(f.tok, http.MethodPost, rsPath(id, "/approve"), `{"name":"shop","services":[]}`)
	if env.Code != "conflict" || env.Msg != msgRestoreHost {
		t.Fatal(env)
	}
	if did := f.took(); did != "backup" {
		t.Fatal(did)
	}
}

// TestRestoreFromAnotherProject: another project's backup needs the rights
// that reading its secrets needs, and never leaves its organization.
func TestRestoreFromAnotherProject(t *testing.T) {
	f := newRSFixture(t)
	ctx := context.Background()
	source := f.runs()[0]["id"].(string)
	home, err := f.mem.GetDatabase(ctx, f.sc.project.ID, "shop")
	if err != nil {
		t.Fatal(err)
	}
	stranger := f.user("x@ex.com", "X")
	other := func(orgID uuid.UUID, slug string) store.Project {
		t.Helper()
		p, err := seedProject(ctx, f.mem, orgID, f.owner.ID, slug, slug, f.at)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := seedMember(ctx, f.mem, p.ID, f.reader.ID, "admin", f.owner.ID, f.at); err != nil {
			t.Fatal(err)
		}
		copied := home
		copied.ID, copied.ProjectID, copied.ProjectSlug, copied.OrgID = uuid.New(), p.ID, p.Slug, p.OrgID
		if _, _, err := f.mem.PutDatabase(ctx, copied); err != nil {
			t.Fatal(err)
		}
		return p
	}
	same, away := other(f.sc.project.OrgID, "same"), other(f.mem.PersonalOrg(stranger.ID), "away")
	ask := func(tok string, p store.Project) (int, envelope) {
		return f.call(tok, http.MethodPost, "/v1/projects/"+p.ID.String()+"/database-requests", `{"kind":"restore","name":"shop","run_id":"`+source+`"}`)
	}
	status, env := ask(f.mcp, same)
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	id := objectPayload(t, env)["request_id"].(string)
	_, env = f.call(f.tok, http.MethodGet, rsPath(id, "/page"), "")
	if page := objectPayload(t, env); page["from_project"] != f.sc.project.Name || page["from_project_id"] != f.sc.project.ID.String() || page["from_slug"] != f.sc.project.Slug || page["project_name"] != "same" || page["backup"] == nil {
		t.Fatal(page)
	}
	if _, env := ask(f.viewer, same); env.Code != "bad_request" || env.Msg != msgRestoreRun {
		t.Fatal(env)
	}
	if _, env := ask(f.mcp, away); env.Code != "bad_request" || env.Msg != msgRestoreRun {
		t.Fatal(env)
	}
}

func TestRestoreFailures(t *testing.T) {
	f := newRSFixture(t)
	// A service that does not stop ends the restore before it starts.
	f.set(func() { f.stuck = true })
	id := f.approved(`["web"]`)
	f.sweep()
	run := f.restore(id)
	if noteCode(run["reason"]) != reasonRunServiceStop || run["reason_names"].([]any)[0] != "web" || heldState(run, "web") != "started" {
		t.Fatal(run)
	}
	if did := f.took(); did != "stop web, start web" {
		t.Fatal(did)
	}
	f.set(func() { f.stuck = false })

	// One whose container is gone does not.
	f.set(func() { f.states["web"] = "missing" })
	id = f.approved(`["web"]`)
	f.sweep()
	if run := f.restore(id); run["state"] != "succeeded" || heldState(run, "web") != "idle" || f.took() != "restore" {
		t.Fatal(run)
	}
	f.set(func() { f.states["web"] = "running" })

	// The program says why it changed nothing.
	f.onRun(func(mode string, task map[string]any) map[string]any {
		return bkReply(task, 1, `result {"v":1,"ok":false,"mode":"restore","reason":"role","names":["shop_app"]}`)
	})
	id = f.approved(`["web"]`)
	f.sweep()
	if run := f.restore(id); noteCode(run["reason"]) != "role" || run["reason_names"].([]any)[0] != "shop_app" || run["checking"] != false || heldState(run, "web") != "started" {
		t.Fatal(run)
	}
	f.took()

	// A service that does not start is asked again, and in the end given up.
	f.onRun(nil)
	f.set(func() { f.refuse = true })
	id = f.approved(`["web"]`)
	f.sweep()
	if run := f.restore(id); run["state"] != "succeeded" || heldState(run, "web") != "stopped" {
		t.Fatal(run)
	}
	if env := f.web("run"); env.Code != "conflict" {
		t.Fatal(env)
	}
	f.later(31 * time.Minute)
	f.sweep()
	if run := f.restore(id); heldState(run, "web") != "not_started" {
		t.Fatal(run)
	}
	f.set(func() { f.refuse = false })
	if env := f.web("run"); env.Code != "ok" {
		t.Fatal(env)
	}

	// An approved restore does not start hours later.
	id = f.approved(`["web"]`)
	f.advance(31 * time.Minute)
	f.later(0)
	f.took()
	f.sweep()
	f.sweep()
	if run := f.restore(id); noteCode(run["reason"]) != reasonRunWaited || f.took() != "" {
		t.Fatal(run)
	}
	if env := f.web("restart"); env.Code != "ok" {
		t.Fatal(env)
	}
}

// TestRestoreOutcomeIsSettled: when the result of a restore is lost, the
// services stay stopped until the database has said what it holds.
func TestRestoreOutcomeIsSettled(t *testing.T) {
	unknown := `result {"v":1,"ok":false,"mode":"restore","reason":"unknown"}`
	t.Run("restored", func(t *testing.T) {
		f := newRSFixture(t)
		settles := 0
		f.onRun(func(mode string, task map[string]any) map[string]any {
			switch mode {
			case backup.ModeRestore:
				f.safety(task)
				return bkReply(task, 1, unknown)
			case backup.ModeSettle:
				env := bkEnv(task)
				if env[backup.EnvIdentity] == "" || env[backup.EnvDatabaseURL] == "" || env[backup.EnvDumpLink] != nil {
					t.Error("settle environment")
				}
				if settles++; settles == 1 {
					return bkReply(task, 1, `result {"v":1,"ok":false,"mode":"settle","reason":"connect"}`)
				}
			}
			return nil
		})
		id := f.approved(`["web"]`)
		f.sweep()
		run := f.restore(id)
		if run["checking"] != true || run["state"] != "queued" || heldState(run, "web") != "stopped" {
			t.Fatal(run)
		}
		if _, env := f.call(f.mcp, http.MethodPost, f.path("/shop/backup"), ""); env.Code != "conflict" {
			t.Fatal(env)
		}
		for range 3 { // remove the container, ask the storage, ask the database
			f.sweep()
		}
		if run := f.restore(id); noteCode(run["wait"]) != waitCheck || settles != 1 {
			t.Fatal(run, settles)
		}
		for range 3 {
			f.sweep()
		}
		if settles != 1 {
			t.Fatal("asked again at once")
		}
		f.later(6 * time.Minute)
		for range 3 {
			f.sweep()
		}
		run = f.restore(id)
		if run["state"] != "succeeded" || run["stored"] != true || run["reason"] != nil || heldState(run, "web") != "started" {
			t.Fatal(run)
		}
		if did := f.took(); did != "stop web, restore, settle, settle, start web" {
			t.Fatal(did)
		}
	})
	t.Run("not restored", func(t *testing.T) {
		f := newRSFixture(t)
		var reply []string
		f.onRun(func(mode string, task map[string]any) map[string]any {
			if mode == backup.ModeRestore {
				f.safety(task)
				return bkReply(task, 1, reply...)
			}
			return bkReply(task, 0, bkRestored("settle", `,"restored":false`))
		})
		for want, lines := range map[string][]string{reasonRunNotRestored: {unknown}, reasonRunCrashed: nil} {
			reply = lines
			id := f.approved(`["web"]`)
			for range 4 {
				f.sweep()
			}
			if run := f.restore(id); run["state"] != "failed" || noteCode(run["reason"]) != want || heldState(run, "web") != "started" {
				t.Fatal(run)
			}
		}
	})
	t.Run("another database answers", func(t *testing.T) {
		f := newRSFixture(t)
		f.onRun(func(mode string, task map[string]any) map[string]any {
			if mode == backup.ModeRestore {
				f.safety(task)
				return bkReply(task, 1, unknown)
			}
			return bkReply(task, 1, `result {"v":1,"ok":false,"mode":"settle","reason":"unknown"}`)
		})
		id := f.approved(`["web"]`)
		for range 4 {
			f.sweep()
		}
		if run := f.restore(id); run["state"] != "failed" || noteCode(run["reason"]) != string(backup.ReasonUnknown) || heldState(run, "web") != "started" {
			t.Fatal(run)
		}
		if did := f.took(); did != "stop web, restore, settle, start web" {
			t.Fatal(did)
		}
	})
	t.Run("nothing stored", func(t *testing.T) {
		f := newRSFixture(t)
		f.onRun(func(mode string, task map[string]any) map[string]any { return bkReply(task, 2) })
		id := f.approved(`["web"]`)
		for range 3 {
			f.sweep()
		}
		if run := f.restore(id); run["state"] != "failed" || noteCode(run["reason"]) != reasonRunCrashed || heldState(run, "web") != "started" {
			t.Fatal(run)
		}
		if did := f.took(); did != "stop web, restore, start web" {
			t.Fatal(did)
		}
	})
}

// TestRestoreOutcomeIsLost: once the database may be another one, or is gone,
// a check could only mislead.
func TestRestoreOutcomeIsLost(t *testing.T) {
	ctx := context.Background()
	set := func(edit func(db *store.Database)) func(f *rsFixture) {
		return func(f *rsFixture) {
			db, err := f.mem.GetDatabase(ctx, f.sc.project.ID, "shop")
			if err != nil {
				f.t.Fatal(err)
			}
			edit(&db)
			db.UpdatedAt = f.at
			if _, _, err := f.mem.PutDatabase(ctx, db); err != nil {
				f.t.Fatal(err)
			}
		}
	}
	for name, change := range map[string]func(f *rsFixture){
		"other secret": set(func(db *store.Database) { db.URLKey = "OTHER_URL" }),
		"network": set(func(db *store.Database) {
			if db.Network != store.DatabaseNetworkHost {
				t.Fatal(db.Network)
			}
			db.Network = store.DatabaseNetworkProject
		}),
		"shared networks": set(func(db *store.Database) { db.Networks = []string{"other"} }),
		"secret": func(f *rsFixture) {
			yes := true
			if status, env, _ := putKey(f.t, f.world, f.tok, f.sc.project.ID.String(), "db", "URL", "postgres://app:${PASSWORD}@127.0.0.1:5433/shop", &yes); env.Code != "ok" {
				f.t.Fatal(status, env)
			}
		},
		"project": func(f *rsFixture) {
			if err := f.mem.DeleteProject(ctx, f.sc.project.ID, f.at); err != nil {
				f.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRSFixture(t)
			f.onRun(func(mode string, task map[string]any) map[string]any {
				if mode == backup.ModeRestore {
					f.safety(task)
					return bkReply(task, 1, `result {"v":1,"ok":false,"mode":"restore","reason":"unknown"}`)
				}
				return nil
			})
			id := f.approved(`["web"]`)
			f.sweep()
			run := f.restore(id)
			if run["checking"] != true {
				t.Fatal(run)
			}
			f.later(time.Second)
			change(f)
			for range 4 {
				f.sweep()
			}
			got, err := f.mem.GetRun(ctx, uuid.MustParse(run["id"].(string)))
			if err != nil || got.State != store.RunFailed || got.Reason != string(backup.ReasonUnknown) || got.Holding || got.Cleanup {
				t.Fatal(got, err)
			}
			if did := f.took(); did != "stop web, restore, start web" {
				t.Fatal(did)
			}
			if len(f.srv.databaseRuns.settle) != 0 {
				t.Fatal("still remembered")
			}
		})
	}
}

// TestTestThatNeverRan: a host that cannot take a test says nothing about the
// backup.
func TestTestThatNeverRan(t *testing.T) {
	f := newRSFixture(t)
	ctx := context.Background()
	f.put(`,"test":"weekly","schedule":{"every":"daily","at":"03:00"}`)
	db, err := f.mem.GetDatabase(ctx, f.sc.project.ID, "shop")
	if err != nil {
		t.Fatal(err)
	}
	tests := func() []store.DatabaseRun {
		runs, err := f.mem.ListRuns(ctx, db.ID, store.RunTest, 100)
		if err != nil {
			t.Fatal(err)
		}
		return runs
	}
	f.advance(10 * time.Minute) // the host is offline
	f.sweep()
	if got := tests(); len(got) != 0 {
		t.Fatal(got)
	}
	run := store.DatabaseRun{ID: uuid.New(), DatabaseID: db.ID, Kind: store.RunTest, Trigger: store.RunBySchedule, HostID: db.HostID, CreatedAt: f.at, Via: "schedule", SourceAt: &f.at}
	if err := errors.Join(f.mem.QueueRun(ctx, run), f.mem.FinishRun(ctx, run.ID, store.RunFinish{Reason: reasonRunWaited}, f.at)); err != nil {
		t.Fatal(err)
	}
	f.later(time.Minute)
	f.srv.sweepBackupProblems(ctx, f.at)
	if last, err := f.srv.lastTest(ctx, db.ID); err != nil || last != nil || f.srv.problemOpen(ctx, store.ProblemRestoreTest, db.ID.String()) {
		t.Fatal(last, err)
	}
	f.sweep()
	if got := tests(); len(got) != 1 {
		t.Fatal("asked again at once")
	}
	f.later(time.Hour)
	for range 3 {
		f.sweep()
	}
	if got := tests(); len(got) != 2 || got[0].State != store.RunSucceeded {
		t.Fatal(got)
	}
}

func TestRestoreTests(t *testing.T) {
	f := newRSFixture(t)
	tests := func() (out []map[string]any) {
		for _, run := range f.runs() {
			if run["kind"] == store.RunTest {
				out = append(out, run)
			}
		}
		return out
	}
	// By hand, by an agent.
	f.later(time.Second)
	f.onRun(func(mode string, task map[string]any) map[string]any {
		env := bkEnv(task)
		if env[backup.EnvDatabaseURL] != nil || env[backup.EnvPassword] != nil || env[backup.EnvDumpLink] != nil || env[backup.EnvIdentity] == "" {
			t.Error("test environment")
		}
		return nil
	})
	status, env := f.call(f.mcp, http.MethodPost, f.path("/shop/test"), "")
	mustHTTP(t, status, env, http.StatusAccepted, "ok", "ok")
	f.sweep()
	if got := tests(); len(got) != 1 || got[0]["state"] != "succeeded" || got[0]["stored"] != false {
		t.Fatal(got)
	}
	_, env = f.call(f.mcp, http.MethodGet, f.path("/shop"), "")
	if db := objectPayload(t, env); db["last_test"].(map[string]any)["state"] != "succeeded" || db["last_run"].(map[string]any)["kind"] != "backup" {
		t.Fatal(db)
	}
	f.onRun(nil)

	// By the schedule: a week after the last, a day after one that failed.
	f.put(`,"test":"weekly","schedule":{"every":"daily","at":"03:00"}`)
	day := func(want int) {
		t.Helper()
		f.later(24 * time.Hour)
		for range 3 {
			f.sweep()
		}
		if got := tests(); len(got) != want {
			t.Fatalf("%d tests, want %d", len(got), want)
		}
	}
	for range 6 {
		day(1)
	}
	f.onRun(func(mode string, task map[string]any) map[string]any {
		if mode == backup.ModeTest {
			return bkReply(task, 1, `result {"v":1,"ok":false,"mode":"test","reason":"rows","names":["public.orders"]}`)
		}
		return nil
	})
	day(2)
	db, _ := f.mem.GetDatabase(context.Background(), f.sc.project.ID, "shop")
	f.srv.sweepBackupProblems(context.Background(), f.at)
	if !f.srv.problemOpen(context.Background(), store.ProblemRestoreTest, db.ID.String()) {
		t.Fatal("no problem for a failed test")
	}
	f.onRun(nil)
	day(3)
	f.srv.sweepBackupProblems(context.Background(), f.at)
	if f.srv.problemOpen(context.Background(), store.ProblemRestoreTest, db.ID.String()) {
		t.Fatal("problem still open")
	}
	day(3)
	f.put(`,"test":"off","schedule":{"every":"daily","at":"03:00"}`)
	for range 8 {
		day(3)
	}
}

// TestNoRestoreTestRuns: a host that never has room for the weekly test opens a
// notice after two weeks, and only a test that ran, or no more tests, ends it.
func TestNoRestoreTestRuns(t *testing.T) {
	ctx := context.Background()
	const weekly = `,"test":"weekly","schedule":{"every":"daily","at":"03:00"}`
	setup := func(t *testing.T) (*rsFixture, store.Database) {
		f := newRSFixture(t)
		f.put(weekly)
		db, err := f.mem.GetDatabase(ctx, f.sc.project.ID, "shop")
		if err != nil {
			t.Fatal(err)
		}
		return f, db
	}
	test := func(f *rsFixture, db store.Database, reason string) {
		f.t.Helper()
		run := store.DatabaseRun{ID: uuid.New(), DatabaseID: db.ID, Kind: store.RunTest, Trigger: store.RunBySchedule, HostID: db.HostID, CreatedAt: f.at, Via: "schedule", SourceAt: &f.at}
		if err := errors.Join(f.mem.QueueRun(ctx, run), f.mem.FinishRun(ctx, run.ID, store.RunFinish{Reason: reason}, f.at)); err != nil {
			f.t.Fatal(err)
		}
	}
	// noRoom is days of tests that could not start, one every two hours.
	noRoom := func(f *rsFixture, db store.Database, days int) {
		f.t.Helper()
		for range days * 12 {
			f.advance(2 * time.Hour)
			test(f, db, reasonRunWaited)
		}
	}
	// notice is the open notice, or nil. Notices of a failed test are not it.
	notice := func(f *rsFixture) *store.Problem {
		f.t.Helper()
		f.srv.sweepBackupProblems(ctx, f.at)
		rows, err := f.mem.ListProblems(ctx, store.ProblemFilter{All: true, Kind: store.ProblemRestoreTest})
		if err != nil {
			f.t.Fatal(err)
		}
		var out *store.Problem
		for _, p := range rows {
			if p.ResolvedAt == nil && strings.HasPrefix(p.Title, "No restore test of shop") {
				if out != nil {
					f.t.Fatal("two notices")
				}
				out = &p
			}
		}
		return out
	}

	t.Run("never tested", func(t *testing.T) {
		f, db := setup(t)
		noRoom(f, db, 13)
		if p := notice(f); p != nil {
			t.Fatalf("too early: %+v", p)
		}
		noRoom(f, db, 2)
		p := notice(f)
		if p == nil || p.Level != store.ProblemNeedsAction || p.Title != "No restore test of shop has run for 15 d" ||
			!strings.Contains(p.Detail, runReasons[reasonRunWaited]) || !strings.Contains(p.Detail, "210 MB") {
			t.Fatalf("%+v", p)
		}
		f.advance(time.Minute)
		f.put(weekly + `,"keep":{"hourly_days":3,"daily_days":31}`)
		if notice(f) == nil {
			t.Fatal("saving the settings proves nothing")
		}
		f.later(2 * time.Hour)
		for range 3 {
			f.sweep()
		}
		if p := notice(f); p != nil {
			t.Fatalf("a test ran: %+v", p)
		}
	})
	t.Run("tested before", func(t *testing.T) {
		f, db := setup(t)
		noRoom(f, db, 10)
		test(f, db, "")
		noRoom(f, db, 13)
		if p := notice(f); p != nil {
			t.Fatalf("too early: %+v", p)
		}
		noRoom(f, db, 2)
		if notice(f) == nil {
			t.Fatal("no notice")
		}
		f.advance(time.Minute)
		f.put(`,"test":"off","schedule":{"every":"daily","at":"03:00"}`)
		if p := notice(f); p != nil {
			t.Fatalf("tests are off: %+v", p)
		}
		f.advance(time.Hour)
		f.put(weekly)
		noRoom(f, db, 13)
		if p := notice(f); p != nil {
			t.Fatalf("tests were off meanwhile: %+v", p)
		}
	})
	t.Run("failed before", func(t *testing.T) {
		f, db := setup(t)
		f.advance(time.Hour)
		test(f, db, string(backup.ReasonRows))
		noRoom(f, db, 15)
		if last, err := f.srv.lastTest(ctx, db.ID); err != nil || testOutcome(last) != testFailed {
			t.Fatal("the failed test is forgotten: ", last, err)
		}
		if notice(f) == nil || !f.srv.problemOpen(ctx, store.ProblemRestoreTest, db.ID.String()) {
			t.Fatal("both notices are due")
		}
		f.advance(time.Hour)
		test(f, db, string(backup.ReasonRows))
		if notice(f) != nil || !f.srv.problemOpen(ctx, store.ProblemRestoreTest, db.ID.String()) {
			t.Fatal("a test ran and failed")
		}
	})
	t.Run("host offline", func(t *testing.T) {
		f, _ := setup(t)
		f.advance(20 * 24 * time.Hour)
		if p := notice(f); p != nil {
			t.Fatalf("no test was tried; the late backup has its own notice: %+v", p)
		}
	})
}

func TestTestDue(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	at := func(days float64) *time.Time { v := now.Add(-time.Duration(days * 24 * float64(time.Hour))); return &v }
	ended := func(days float64, state, reason string) *store.DatabaseRun {
		return &store.DatabaseRun{State: state, Reason: reason, FinishedAt: at(days), SourceAt: at(days)}
	}
	newest := store.DatabaseRun{CreatedAt: *at(0.1)}
	for name, c := range map[string]struct {
		changed *time.Time
		last    *store.DatabaseRun
		want    bool
	}{
		"first":              {nil, nil, true},
		"passed":             {nil, ended(6, store.RunSucceeded, ""), false},
		"passed a week ago":  {nil, ended(7, store.RunSucceeded, ""), true},
		"failed":             {nil, ended(0.5, store.RunFailed, "rows"), false},
		"failed a day ago":   {nil, ended(1, store.RunFailed, "rows"), true},
		"not possible":       {nil, ended(2, store.RunFailed, "extension"), false},
		"changed since":      {at(1), ended(2, store.RunSucceeded, ""), true},
		"changed before":     {at(3), ended(2, store.RunSucceeded, ""), false},
		"no backup since it": {at(0), ended(2, store.RunSucceeded, ""), false},
	} {
		if got := testDue(store.Database{SourceChangedAt: c.changed}, c.last, newest, now); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	// The schedule began, or began again, after the newest backup.
	for name, last := range map[string]*store.DatabaseRun{"first": nil, "passed a month ago": ended(30, store.RunSucceeded, "")} {
		if testDue(store.Database{ScheduledSince: at(0)}, last, newest, now) || !testDue(store.Database{ScheduledSince: at(1)}, last, newest, now) {
			t.Errorf("%s: a backup from before the schedule", name)
		}
	}
}
