package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/backup"
)

// Deploybot's own jobs (api-v1 v1.151, spec docs/spec-builtin-jobs.md).

// jobsAt reads the jobs at path as tok, by "<kind> <name>".
func jobsAt(t *testing.T, w *world, tok, path string) map[string]map[string]any {
	t.Helper()
	status, env := w.do(tok, http.MethodGet, path+"/jobs", "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	out := map[string]map[string]any{}
	for _, v := range objectPayload(t, env)["items"].([]any) {
		job := v.(map[string]any)
		out[job["kind"].(string)+" "+job["name"].(string)] = job
	}
	return out
}

func jobHostName(v any) string {
	host, _ := v.(map[string]any)
	name, _ := host["name"].(string)
	return name
}

func (f *bkFixture) jobs(tok string) map[string]map[string]any {
	f.t.Helper()
	return jobsAt(f.t, f.world, tok, "/v1/projects/"+f.sc.project.ID.String())
}

func (f *bkFixture) hostJobs(tok string) map[string]map[string]any {
	f.t.Helper()
	return jobsAt(f.t, f.world, tok, "/v1/hosts/"+f.sc.host.ID.String())
}

func TestJobsOfADatabase(t *testing.T) {
	if none := newBKFixture(t); len(none.jobs(none.tok)) != 0 {
		t.Fatal("jobs without a database")
	}
	// Beside the fixture's shop, a database that never ran.
	f := newRSFixture(t)
	status, env := f.call(f.tok, http.MethodPut, f.path("/fresh"), f.settings(`,"schedule":{"every":"daily","at":"03:00"}`))
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	db, err := f.mem.GetDatabase(context.Background(), f.sc.project.ID, "fresh")
	if err != nil {
		t.Fatal(err)
	}
	db.Test = store.TestWeekly
	if _, _, err := f.mem.PutDatabase(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	got := f.jobs(f.viewer)
	if len(got) != 6 {
		t.Fatal(got)
	}
	for name, job := range got {
		if !strings.HasSuffix(name, " fresh") {
			continue
		}
		if job["state"] != "never" || job["created_at"] != nil || job["finished_at"] != nil || job["reason"] != nil || jobHostName(job["host"]) != "pi4" || job["to_host"] != nil {
			t.Error(name, job)
		}
	}
	if got["backup fresh"]["next_run_at"] == nil || got["test fresh"]["next_run_at"] != got["backup fresh"]["next_run_at"] || got["restore fresh"]["next_run_at"] != nil {
		t.Fatal("next runs", got)
	}

	// The first backup and its test. Both pages say the same as the tab.
	for range 4 {
		f.sweep()
	}
	got = f.jobs(f.mcp)
	good, test := got["backup fresh"], got["test fresh"]
	if good["state"] != "succeeded" || good["bytes"].(float64) <= 0 || good["finished_at"] == nil || test["state"] != "succeeded" {
		t.Fatal(got)
	}
	ended, err := time.Parse(time.RFC3339, test["finished_at"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if next, err := time.Parse(time.RFC3339, test["next_run_at"].(string)); err != nil || !next.Equal(ended.Add(testEvery)) {
		t.Fatal("next test", test)
	}
	_, env = f.call(f.tok, http.MethodGet, f.path("/fresh"), "")
	if tab := objectPayload(t, env); tab["next_run_at"] != good["next_run_at"] || tab["last_run"].(map[string]any)["finished_at"] != good["finished_at"] {
		t.Fatal("the Databases tab differs", tab, good)
	}
	if host := f.hostJobs(f.tok); len(host) != 6 || host["backup fresh"]["project_id"] != f.sc.project.ID.String() {
		t.Fatal(host)
	}

	// A failed one says why, and a waiting one waits.
	f.onRun(func(mode string, task map[string]any) map[string]any {
		return bkReply(task, 1, `result {"v":1,"ok":false,"mode":"`+mode+`","reason":"`+string(backup.ReasonConnect)+`"}`)
	})
	f.later(time.Second)
	status, env = f.call(f.mcp, http.MethodPost, f.path("/fresh/backup"), "")
	mustHTTP(t, status, env, http.StatusAccepted, "ok", "ok")
	if job := f.jobs(f.tok)["backup fresh"]; job["state"] != "queued" || job["finished_at"] != nil {
		t.Fatal(job)
	}
	f.sweep()
	job := f.jobs(f.tok)["backup fresh"]
	if job["state"] != "failed" || noteCode(job["reason"]) != string(backup.ReasonConnect) || job["reason"].(map[string]any)["msg"] == "" {
		t.Fatal(job)
	}

	status, env = f.call(f.tok, http.MethodGet, "/v1/projects/"+f.sc.project.ID.String()+"/jobs", "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	body, _ := json.Marshal(env)
	f.noValue("jobs", string(body))
	for _, word := range []string{"db.URL", "object", "log_tail", "sha256"} {
		if strings.Contains(string(body), word) {
			t.Errorf("the answer has %s", word)
		}
	}

	// Without access to the host the project does not learn its name.
	if _, err := f.mem.DeleteHostAccess(context.Background(), f.sc.host.ID, f.sc.project.ID, true); err != nil {
		t.Fatal(err)
	}
	if job := f.jobs(f.tok)["backup fresh"]; job["host"] != nil {
		t.Fatal(job)
	}
}

func TestJobsShowAMoveAsAMove(t *testing.T) {
	f := newMVFixture(t)
	f.moved("rehearsal", `[]`)
	if job := f.jobs(f.tok)["move new"]; job["state"] != "running" || job["from"] != "shop" || job["mode"] != "rehearsal" || job["finished_at"] != nil {
		t.Fatal(job)
	}
	f.sweeps(3)
	got := f.jobs(f.viewer)
	if job := got["move new"]; job["state"] != "succeeded" || job["finished_at"] == nil {
		t.Fatal(job)
	}
	if job := got["restore new"]; job["state"] != "never" {
		t.Fatal("the move's restore shows as a restore", job)
	}
	if got["move shop"] != nil {
		t.Fatal("the source has a move of its own", got)
	}
}

// TestJobsAreOfReadableProjects: a stranger to a project sees none of its
// jobs, on its page or on the host's.
func TestJobsAreOfReadableProjects(t *testing.T) {
	f := newRSFixture(t)
	f.put("")
	ctx := context.Background()
	member := f.user("m@ex.com", "M")
	other, err := seedProject(ctx, f.mem, f.sc.project.OrgID, f.owner.ID, "Other", "other", f.now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seedMember(ctx, f.mem, other.ID, member.ID, "admin", f.owner.ID, f.now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.mem.PutHostAccess(ctx, f.sc.host.ID, other.ID, "deploy", f.owner.ID, f.now); err != nil {
		t.Fatal(err)
	}
	db, err := f.mem.GetDatabase(ctx, f.sc.project.ID, "shop")
	if err != nil {
		t.Fatal(err)
	}
	db.ID, db.ProjectID, db.Name = uuid.New(), other.ID, "theirs"
	if _, _, err := f.mem.PutDatabase(ctx, db); err != nil {
		t.Fatal(err)
	}
	if got := f.hostJobs(f.tok); len(got) != 6 {
		t.Fatal("the org's owner sees", got)
	}
	tok := f.token(member.ID)
	got := f.hostJobs(tok)
	if len(got) != 3 || got["backup theirs"] == nil {
		t.Fatal("a member of one project sees", got)
	}
	status, env := f.call(tok, http.MethodGet, "/v1/projects/"+f.sc.project.ID.String()+"/jobs", "")
	mustHTTP(t, status, env, http.StatusNotFound, "not_found", env.Msg)
}

func TestJobsOfAVolumeCopy(t *testing.T) {
	f := newVCFixture(t)
	f.start("rehearsal")
	for _, path := range []string{"/v1/projects/" + f.sc.project.ID.String(), "/v1/hosts/" + f.old.host.ID.String(), "/v1/hosts/" + f.new.host.ID.String()} {
		job := jobsAt(t, f.world, f.tok, path)["copy data"]
		if job == nil || job["mode"] != "rehearsal" || jobHostName(job["host"]) != "pi4" || jobHostName(job["to_host"]) != "azure1" || (job["state"] != "queued" && job["state"] != "running") {
			t.Fatal(path, job)
		}
	}
}
