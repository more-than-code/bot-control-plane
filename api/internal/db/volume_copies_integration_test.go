package db

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
	"github.com/more-than-code/bot-control-plane/volumecopy"
)

// Copies of volumes between hosts (api-v1 v1.141, migration 0085).

const (
	volumeCopyMigration     = "0085_volume_copies.sql"
	volumeCopyMigrationDown = "0085_volume_copies.down.sql"
)

// TestVolumeCopyMigration runs 0085 up, down and up again on a test database.
func TestVolumeCopyMigration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	body, err := migrations.FS.ReadFile(volumeCopyMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	if !numberedSQL(volumeCopyMigration) || numberedSQL(volumeCopyMigrationDown) {
		t.Fatal("0085 numbering")
	}
	d, url := openCopyTestDB(t, ctx)
	t.Cleanup(func() {
		if err := Migrate(context.Background(), url); err != nil {
			t.Errorf("restore 0085: %v", err)
		}
	})
	parts := func() (n int) {
		t.Helper()
		if err := d.pool.QueryRow(ctx, `
SELECT (SELECT count(*) FROM information_schema.tables WHERE table_schema = 'app' AND table_name IN ('volume_copy_requests', 'volume_copies'))
     + (SELECT count(*) FROM information_schema.columns WHERE table_schema = 'app' AND table_name = 'image_deploys' AND column_name = 'volumes')`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	assertUp := func() {
		t.Helper()
		if parts() != 3 {
			t.Fatal("0085 is not up")
		}
		assertTablePrivs(t, d, ctx, "volume_copy_requests", true, true, false, true, []string{"state", "expires_at", "done_at"})
		// What was approved is written once.
		assertTablePrivs(t, d, ctx, "volume_copies", true, true, false, true, []string{"held", "state", "step", "wait", "reason", "started_at", "deadline_at", "finished_at", "limit_sec",
			"old_side", "old_token_hash", "old_task_id", "new_side", "new_token_hash", "new_task_id", "signing_key", "certificate", "listens", "hostname", "path", "port", "route", "target", "open"})
	}
	assertUp()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	down, err := migrations.FS.ReadFile(volumeCopyMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	dropAssistantRequests(t, ctx, conn) // 0094 changed the table
	for _, sql := range []string{string(down), `DELETE FROM app.schema_migrations WHERE name IN ('` + withdrawMigration + `', '` + volumeCopyMigration + `')`} {
		if _, err := conn.PgConn().Exec(ctx, sql).ReadAll(); err != nil {
			t.Fatalf("0085 down: %v", err)
		}
	}
	if parts() != 0 {
		t.Fatal("0085 after down")
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	assertUp()
}

type volumeCopyWorld struct {
	backupWorld
	second, third uuid.UUID
}

func newVolumeCopyWorld(p parity) volumeCopyWorld {
	w := newBackupWorld(p)
	return volumeCopyWorld{backupWorld: w, second: p.enroll(w.org, nil, w.user, "vc2").ID, third: p.enroll(w.org, nil, w.user, "vc3").ID}
}

func (w volumeCopyWorld) is(err, want error) {
	w.t.Helper()
	if !errors.Is(err, want) {
		w.t.Fatalf("err = %v, want %v", err, want)
	}
}

func (w volumeCopyWorld) request(ask store.VolumeCopyAsk, at time.Time) []byte {
	w.t.Helper()
	_, hash, err := secret.NewToken()
	w.must(err)
	w.must(w.st.CreateVolumeCopyRequest(w.ctx, hash, store.VolumeCopyRequest{VolumeCopyAsk: ask,
		RequestMeta: store.RequestMeta{UserID: w.user, ProjectID: w.project, Reason: "move", CreatedAt: at, ExpiresAt: at.Add(24 * time.Hour)}}))
	return hash
}

func (w volumeCopyWorld) ask(volume, mode string) store.VolumeCopyAsk {
	return store.VolumeCopyAsk{Entry: "web", Volume: volume, ToVolume: volume + "2", FromHostID: w.host, ToHostID: w.second, Mode: mode}
}

func (w volumeCopyWorld) copyOf(ask store.VolumeCopyAsk, at time.Time, held ...store.HeldService) store.VolumeCopy {
	return store.VolumeCopy{ID: uuid.New(), ProjectID: w.project, Entry: ask.Entry, Volume: ask.Volume, ToVolume: ask.ToVolume, Mode: ask.Mode,
		CreatedAt: at, RequestedBy: &w.user, Via: "session", Old: store.VolumeCopySide{HostID: ask.FromHostID}, New: store.VolumeCopySide{HostID: ask.ToHostID}, Held: held}
}

func (w volumeCopyWorld) approved(ask store.VolumeCopyAsk, at time.Time, held ...store.HeldService) store.VolumeCopy {
	w.t.Helper()
	in := w.copyOf(ask, at, held...)
	w.must(w.st.ApproveVolumeCopyRequest(w.ctx, w.request(ask, at), w.user, in))
	got, err := w.st.GetVolumeCopy(w.ctx, in.ID)
	w.must(err)
	return got
}

func (w volumeCopyWorld) update(id uuid.UUID, change func(*store.VolumeCopy)) store.VolumeCopy {
	w.t.Helper()
	next, err := w.st.UpdateVolumeCopy(w.ctx, id, func(c *store.VolumeCopy) error { change(c); return nil })
	w.must(err)
	got, err := w.st.GetVolumeCopy(w.ctx, id)
	w.must(err)
	if !sameCopy(got, next) {
		w.t.Fatalf("stored %+v, returned %+v", got, next)
	}
	return got
}

// sameCopy compares two copies by their times' instants.
func sameCopy(a, b store.VolumeCopy) bool {
	utc := func(c store.VolumeCopy) store.VolumeCopy {
		c = c.Clone()
		c.CreatedAt = c.CreatedAt.UTC()
		for _, at := range []**time.Time{&c.StartedAt, &c.DeadlineAt, &c.FinishedAt, &c.Old.SentAt, &c.Old.SeenAt, &c.New.SentAt, &c.New.SeenAt} {
			if *at != nil {
				u := (*at).UTC()
				*at = &u
			}
		}
		return c
	}
	return reflect.DeepEqual(utc(a), utc(b))
}

func volumeCopyRequestScenario(w volumeCopyWorld) {
	ctx, st, at := w.ctx, w.st, w.at
	ask := w.ask("data", store.VolumeCopyFinal)
	first, second := w.request(ask, at), w.request(ask, at.Add(time.Second))
	old, err := st.GetVolumeCopyRequest(ctx, first)
	w.must(err)
	if old.StateAt(at.Add(2*time.Second)) != store.RequestExpired {
		w.t.Fatal("a second request for one volume leaves the first open")
	}
	got, err := st.GetVolumeCopyRequest(ctx, second)
	w.must(err)
	if got.VolumeCopyAsk != ask || got.UserID != w.user || got.ProjectID != w.project || got.Reason != "move" || got.StateAt(at.Add(2*time.Second)) != store.RequestPending {
		w.t.Fatalf("request %+v", got)
	}
	open, err := st.ListOpenRequests(ctx, w.user, at.Add(2*time.Second), 10)
	w.must(err)
	if len(open) != 1 || open[0].Type != store.RequestTypeVolumeCopy || open[0].Subject != "web.data" {
		w.t.Fatalf("open requests %+v", open)
	}
	// Another person's, a request that asks for something else, and both ends.
	now := at.Add(2 * time.Second)
	w.is(st.ApproveVolumeCopyRequest(ctx, second, uuid.New(), w.copyOf(ask, now)), store.ErrNotFound)
	other := ask
	other.ToVolume = "elsewhere"
	w.is(st.ApproveVolumeCopyRequest(ctx, second, w.user, w.copyOf(other, now)), store.ErrInvalid)
	w.is(st.DeclineVolumeCopyRequest(ctx, second, uuid.New(), now), store.ErrNotFound)
	w.must(st.DeclineVolumeCopyRequest(ctx, second, w.user, now))
	w.is(st.ApproveVolumeCopyRequest(ctx, second, w.user, w.copyOf(ask, now)), store.ErrRequestUsed)
	w.is(st.ApproveVolumeCopyRequest(ctx, w.request(ask, at), w.user, w.copyOf(ask, at.Add(24*time.Hour))), store.ErrRequestExpired)
	_, err = st.GetVolumeCopyRequest(ctx, []byte("nothing"))
	w.is(err, store.ErrNotFound)

	// One copy per volume of a host at a time.
	c := w.approved(ask, now)
	for _, clash := range []store.VolumeCopyAsk{
		ask,
		{Entry: "web", Volume: "x", ToVolume: "data", FromHostID: w.third, ToHostID: w.host, Mode: store.VolumeCopyRehearsal},
		{Entry: "web", Volume: "data2", ToVolume: "y", FromHostID: w.second, ToHostID: w.third, Mode: store.VolumeCopyRehearsal},
	} {
		hash := w.request(clash, now)
		w.is(st.ApproveVolumeCopyRequest(ctx, hash, w.user, w.copyOf(clash, now)), store.ErrConflict)
		if r, err := st.GetVolumeCopyRequest(ctx, hash); err != nil || r.StateAt(now) != store.RequestPending {
			w.t.Fatalf("a refused approval used the request: %+v %v", r, err)
		}
	}
	w.approved(w.ask("other", store.VolumeCopyRehearsal), now)
	if c.State != store.RunQueued || c.Step != store.VolumeCopyCheck || !c.Open || c.ProjectSlug == "" || c.Gone || c.Old.HostName == "" || c.New.HostName == "" || c.Via != "session" {
		w.t.Fatalf("approved %+v", c)
	}
	w.must(st.DeleteProject(ctx, w.project, now))
	if c, err = st.GetVolumeCopy(ctx, c.ID); err != nil || !c.Gone {
		w.t.Fatalf("copy of a deleted project %+v %v", c, err)
	}
	_, err = st.GetVolumeCopyRequest(ctx, second)
	w.is(err, store.ErrNotFound)
}

func volumeCopyScenario(w volumeCopyWorld) {
	ctx, st, at := w.ctx, w.st, w.at
	held := store.HeldService{EntryID: uuid.New(), Name: "web", HostID: w.host, HostName: "h"}
	c := w.approved(w.ask("data", store.VolumeCopyFinal), at, held)
	if len(c.Held) != 1 || c.Held[0] != held {
		w.t.Fatalf("held %+v", c.Held)
	}
	_, oldToken, _ := secret.NewToken()
	_, newToken, _ := secret.NewToken()
	oldTask, newTask, deadline := uuid.New(), uuid.New(), at.Add(time.Hour)
	c = w.update(c.ID, func(c *store.VolumeCopy) {
		c.State, c.StartedAt, c.DeadlineAt, c.LimitSec = store.RunRunning, &at, &deadline, 3600
		c.Old.TokenHash, c.Old.TaskID, c.Old.Run, c.Old.SentAt, c.Old.Key = oldToken, &oldTask, store.VolumeRunSent, &at, "old-key"
		c.New.TokenHash, c.New.TaskID, c.New.Run, c.New.State = newToken, &newTask, store.VolumeRunSent, volumecopy.StateCopying
		c.New.Counts = volumecopy.Counts{Items: 7, Files: 5, Bytes: 1 << 40}
		c.Listens, c.Hostname, c.Path, c.Port, c.Route = volumecopy.SideOld, "app.example.com", "/.deploybot-copy/x", 30001, store.VolumeRouteOn
		c.SigningKey, c.Certificate, c.Target = "ca", "cert", store.VolumeFilling
		c.Held[0].State = store.HeldStopped
	})
	for _, find := range []func() (store.VolumeCopy, error){
		func() (store.VolumeCopy, error) { return st.VolumeCopyByToken(ctx, oldToken) },
		func() (store.VolumeCopy, error) { return st.VolumeCopyByToken(ctx, newToken) },
		func() (store.VolumeCopy, error) { return st.VolumeCopyByTask(ctx, oldTask) },
		func() (store.VolumeCopy, error) { return st.VolumeCopyByTask(ctx, newTask) },
	} {
		if got, err := find(); err != nil || !sameCopy(got, c) {
			w.t.Fatalf("found %+v %v", got, err)
		}
	}
	_, err := st.VolumeCopyByToken(ctx, []byte("no"))
	w.is(err, store.ErrNotFound)
	_, err = st.VolumeCopyByTask(ctx, uuid.New())
	w.is(err, store.ErrNotFound)
	stop := errors.New("stop")
	_, err = st.UpdateVolumeCopy(ctx, c.ID, func(c *store.VolumeCopy) error { c.Step = store.VolumeCopyCopy; return stop })
	w.is(err, stop)
	_, err = st.UpdateVolumeCopy(ctx, uuid.New(), func(*store.VolumeCopy) error { return nil })
	w.is(err, store.ErrNotFound)

	final := func(change func(*store.VolumeCopy)) {
		w.t.Helper()
		before, err := st.GetVolumeCopy(ctx, c.ID)
		w.must(err)
		_, err = st.UpdateVolumeCopy(ctx, c.ID, func(c *store.VolumeCopy) error { change(c); return nil })
		w.is(err, store.ErrVolumeCopyFinal)
		if after, err := st.GetVolumeCopy(ctx, c.ID); err != nil || !sameCopy(before, after) {
			w.t.Fatalf("a refused change was stored: %+v %v", after, err)
		}
	}
	final(func(c *store.VolumeCopy) { c.State = store.RunQueued })
	final(func(c *store.VolumeCopy) { c.Old.Key = "another" })
	final(func(c *store.VolumeCopy) { c.SigningKey = "another" })
	final(func(c *store.VolumeCopy) { c.Certificate = "" })
	w.update(c.ID, func(c *store.VolumeCopy) { c.New.Key = "new-key" })
	final(func(c *store.VolumeCopy) { c.New.Key = "another" })

	// A copy stored as failed stays failed, whatever is reported later, and
	// the cleanup goes on.
	end := at.Add(time.Minute)
	w.update(c.ID, func(c *store.VolumeCopy) { c.State, c.Reason, c.FinishedAt = store.RunFailed, "lost", &end })
	later := end.Add(time.Second)
	final(func(c *store.VolumeCopy) { c.State, c.Reason = store.RunSucceeded, "" })
	final(func(c *store.VolumeCopy) { c.State, c.Reason, c.FinishedAt = store.RunRunning, "", nil })
	final(func(c *store.VolumeCopy) { c.Reason = "differs" })
	final(func(c *store.VolumeCopy) { c.FinishedAt = &later })
	w.update(c.ID, func(c *store.VolumeCopy) {
		c.Target, c.Route, c.Held[0].State = store.VolumeClean, store.VolumeRouteGone, store.HeldStarted
	})
	if open, err := st.ListOpenVolumeCopies(ctx); err != nil || !hasCopy(open, c.ID) {
		w.t.Fatalf("open %v %v", open, err)
	}
	w.update(c.ID, func(c *store.VolumeCopy) { c.Open, c.Old.TokenHash = false, nil })
	final(func(c *store.VolumeCopy) { c.Open = true })
	final(func(c *store.VolumeCopy) { c.Target = store.VolumeFilling })
	if open, err := st.ListOpenVolumeCopies(ctx); err != nil || hasCopy(open, c.ID) {
		w.t.Fatalf("open %v %v", open, err)
	}
	_, err = st.VolumeCopyByToken(ctx, newToken)
	w.is(err, store.ErrNotFound)

	// A good rehearsal, which the next one replaces.
	var rehearsals []uuid.UUID
	for i := range 2 {
		r := w.approved(w.ask("data", store.VolumeCopyRehearsal), at.Add(time.Duration(i)*time.Hour))
		done := r.CreatedAt.Add(time.Minute)
		w.update(r.ID, func(c *store.VolumeCopy) { c.State, c.StartedAt = store.RunRunning, &r.CreatedAt })
		w.update(r.ID, func(c *store.VolumeCopy) { c.State, c.FinishedAt = store.RunSucceeded, &done })
		final(func(*store.VolumeCopy) {}) // the closed one
		_, err := st.UpdateVolumeCopy(ctx, r.ID, func(c *store.VolumeCopy) error { c.State, c.Reason = store.RunFailed, "lost"; return nil })
		w.is(err, store.ErrVolumeCopyFinal)
		w.update(r.ID, func(c *store.VolumeCopy) { c.Open = false })
		rehearsals = append(rehearsals, r.ID)
	}
	last, err := st.LastVolumeRehearsal(ctx, w.project, w.host, w.second, "data")
	w.must(err)
	if last.ID != rehearsals[1] {
		w.t.Fatal("not the last rehearsal")
	}
	_, err = st.LastVolumeRehearsal(ctx, w.project, w.second, w.host, "data")
	w.is(err, store.ErrNotFound)

	open := w.approved(w.ask("open", store.VolumeCopyRehearsal), at.Add(-time.Hour))
	w.must(st.PruneVolumeCopies(ctx, at.Add(30*time.Minute)))
	for id, want := range map[uuid.UUID]error{c.ID: store.ErrNotFound, rehearsals[0]: store.ErrNotFound, rehearsals[1]: nil, open.ID: nil} {
		_, err := st.GetVolumeCopy(ctx, id)
		w.is(err, want)
	}
}

func hasCopy(all []store.VolumeCopy, id uuid.UUID) bool {
	for _, c := range all {
		if c.ID == id {
			return true
		}
	}
	return false
}

func deployedVolumesScenario(w volumeCopyWorld) {
	ctx, st, at := w.ctx, w.st, w.at
	img, err := catalog.BuildImage("web", []byte(`{"kind":"service","image":"nginx"}`), nil, nil)
	w.must(err)
	entry, err := st.CreateCatalogEntry(ctx, w.project, store.CatalogWrite{Name: "web", Kind: "image", ImageRaw: json.RawMessage(catalog.SpecJSON(img)),
		SpecHash: strings.Repeat("a", 64), CommandDisplay: "nginx", Actor: w.user, At: at})
	w.must(err)
	want := []store.DeployedVolumes{}
	for i, v := range []struct {
		action  string
		volumes []string
	}{{"deploy", nil}, {"deploy", []string{}}, {"rollback", []string{"data", "cache"}}} {
		begun := at.Add(time.Duration(i) * time.Minute)
		row, err := st.BeginImageOp(ctx, entry.ID, w.host, entry.SpecHash, w.user, "mcp", begun, begun.Add(time.Hour))
		w.must(err)
		w.must(st.SetImageOpTask(ctx, row.ID, uuid.New(), v.action, v.volumes))
		got := store.DeployedVolumes{Action: v.action, Outcome: "succeeded", SpecHash: entry.SpecHash, Volumes: v.volumes, Known: v.volumes != nil}
		if i < 2 {
			_, err = st.FinishImageDeployWith(ctx, row.ID, store.DeployFinish{Outcome: "succeeded", At: begun.Add(time.Second)})
			w.must(err)
		} else {
			got.InFlight, got.Outcome = true, row.Outcome
		}
		want = append([]store.DeployedVolumes{got}, want...)
	}
	got, err := st.ListDeployedVolumes(ctx, entry.ID, w.host, 5)
	w.must(err)
	if !reflect.DeepEqual(got, want) {
		w.t.Fatalf("got %+v\nwant %+v", got, want)
	}
	if got, err = st.ListDeployedVolumes(ctx, entry.ID, w.host, 1); err != nil || len(got) != 1 || !got[0].InFlight {
		w.t.Fatalf("newest %+v %v", got, err)
	}
	if got, err = st.ListDeployedVolumes(ctx, entry.ID, w.second, 5); err != nil || len(got) != 0 {
		w.t.Fatalf("another host %+v %v", got, err)
	}
}

var volumeCopyScenarios = map[string]func(volumeCopyWorld){"requests": volumeCopyRequestScenario, "copies": volumeCopyScenario, "deployed": deployedVolumesScenario, "jobs": jobsScenario}

func TestParityVolumeCopies(t *testing.T) {
	for name, scenario := range volumeCopyScenarios {
		t.Run(name, func(t *testing.T) { runParity(t, func(p parity) { scenario(newVolumeCopyWorld(p)) }) })
	}
}

// TestVolumeCopiesAsAPIRole runs the scenarios through a deploybot_api login,
// so a missing grant fails here.
func TestVolumeCopiesAsAPIRole(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, _ := openCopyTestDB(t, ctx)
	apiURL := os.Getenv("DEPLOYBOT_TEST_API_DATABASE_URL")
	if apiURL == "" {
		t.Fatal("DEPLOYBOT_TEST_API_DATABASE_URL is not set: give the deploybot_api login on the same test database")
	}
	api, err := Open(ctx, apiURL)
	if err != nil {
		t.Fatal("api login connect failed")
	}
	defer api.Close()
	for name, scenario := range volumeCopyScenarios {
		t.Run(name, func(t *testing.T) {
			w := newVolumeCopyWorld(parity{t: t, st: d, ctx: ctx, at: time.Now().UTC().Truncate(time.Second), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]})
			w.st = api
			scenario(w)
		})
	}
}
