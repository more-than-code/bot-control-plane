package db

import (
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// jobsScenario is what GET /v1/projects/{id}/jobs and GET /v1/hosts/{id}/jobs
// read (api-v1 v1.151). It runs with the volume copies' scenarios.
func jobsScenario(w volumeCopyWorld) {
	t, st, ctx, at := w.t, w.st, w.ctx, w.at
	other := w.parity.project(w.org, w.user, "jobs2").ID

	put := func(project, host uuid.UUID, name string) store.Database {
		t.Helper()
		in := w.database(name, at)
		in.ProjectID, in.HostID = project, host
		v, _, err := st.PutDatabase(ctx, in)
		w.must(err)
		return v
	}
	main, spare := put(w.project, w.host, "main"), put(w.project, w.host, "gone")
	away, theirs := put(w.project, w.second, "away"), put(other, w.host, "theirs")
	w.must(st.RemoveDatabase(ctx, w.project, spare.Name, w.user, at))
	databases := func(host uuid.UUID, projects []uuid.UUID, want ...uuid.UUID) {
		t.Helper()
		got, err := st.ListHostDatabases(ctx, host, projects)
		w.must(err)
		ids := []uuid.UUID{}
		for _, v := range got {
			ids = append(ids, v.ID)
		}
		if len(ids) != len(want) || slices.ContainsFunc(want, func(id uuid.UUID) bool { return !slices.Contains(ids, id) }) {
			t.Fatalf("databases %v, want %v", ids, want)
		}
	}
	databases(w.host, nil, main.ID, theirs.ID)
	databases(w.host, []uuid.UUID{w.project}, main.ID)
	databases(w.host, []uuid.UUID{})
	databases(w.second, nil, away.ID)

	_, err := st.LastMoveInto(ctx, away.ID)
	w.is(err, store.ErrNotFound)
	for i, reason := range []string{"failed", ""} {
		start := at.Add(time.Duration(i+1) * time.Minute)
		hash, move, backup := w.move(main.ID, away, store.MoveRehearsal, start)
		w.must(st.ApproveMoveRequest(ctx, hash, w.user, move, backup))
		got, err := st.LastMoveInto(ctx, away.ID)
		if err != nil || got.ID != move.ID || got.State != store.RunRunning {
			t.Fatalf("move %+v %v", got, err)
		}
		w.must(st.FinishRun(ctx, backup.ID, store.RunFinish{Reason: reason}, start))
		w.must(st.SetRunHeld(ctx, backup.ID, nil, false))
		w.must(st.FinishMove(ctx, move.ID, reason, start))
	}
	_, err = st.LastMoveInto(ctx, main.ID)
	w.is(err, store.ErrNotFound)

	ended := func(volume string, from, to uuid.UUID, start time.Time) uuid.UUID {
		t.Helper()
		ask := w.ask(volume, store.VolumeCopyRehearsal)
		ask.FromHostID, ask.ToHostID = from, to
		c := w.approved(ask, start)
		w.update(c.ID, func(c *store.VolumeCopy) {
			c.State, c.FinishedAt, c.Open = store.RunSucceeded, &start, false
		})
		return c.ID
	}
	copies := func(of store.VolumeCopyScope, max int, want ...uuid.UUID) {
		t.Helper()
		got, err := st.ListLastVolumeCopies(ctx, of, max)
		w.must(err)
		ids := []uuid.UUID{}
		for _, c := range got {
			ids = append(ids, c.ID)
		}
		if !slices.Equal(ids, want) {
			t.Fatalf("copies %v, want %v", ids, want)
		}
	}
	mine := store.VolumeCopyScope{ProjectID: &w.project}
	copies(mine, 10)
	ended("data", w.host, w.second, at)
	data := ended("data", w.host, w.second, at.Add(time.Minute))
	back := ended("data", w.second, w.host, at.Add(2*time.Minute))
	media := ended("media", w.second, w.third, at.Add(3*time.Minute))
	copies(mine, 10, media, back, data)
	copies(mine, 2, media, back)
	copies(store.VolumeCopyScope{ProjectID: &other}, 10)
	copies(store.VolumeCopyScope{HostID: &w.host}, 10, back, data)
	copies(store.VolumeCopyScope{HostID: &w.third, Projects: []uuid.UUID{w.project}}, 10, media)
	copies(store.VolumeCopyScope{HostID: &w.host, Projects: []uuid.UUID{other}}, 10)
	copies(store.VolumeCopyScope{HostID: &w.host, Projects: []uuid.UUID{}}, 10)

	w.must(st.DeleteProject(ctx, w.project, at.Add(time.Hour)))
	databases(w.host, nil, theirs.ID)
	copies(store.VolumeCopyScope{HostID: &w.host}, 10)
}
