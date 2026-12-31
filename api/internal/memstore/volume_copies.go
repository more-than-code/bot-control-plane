package memstore

import (
	"bytes"
	"context"
	"slices"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Copies of volumes between hosts (api-v1 v1.141). Every method holds m.mu.

func (m *Mem) CreateVolumeCopyRequest(_ context.Context, hash []byte, in store.VolumeCopyRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.projectAliveLocked(in.ProjectID) {
		return store.ErrNotFound
	}
	if m.volumeCopyRequests == nil {
		m.volumeCopyRequests = map[string]store.VolumeCopyRequest{}
	}
	rows := m.volumeCopyRequests
	pruneRequestsLocked(rows, in.CreatedAt)
	open, replaced := openRequestsLocked(rows, in.UserID, in.CreatedAt, func(r store.VolumeCopyRequest) bool {
		return r.ProjectID == in.ProjectID && r.Entry == in.Entry && r.Volume == in.Volume
	})
	if open >= store.MaxOpenRequests {
		return store.ErrTooManyVolumeCopyRequests
	}
	if replaced != "" {
		r := rows[replaced]
		r.ExpiresAt = in.CreatedAt
		rows[replaced] = r
	}
	in.State, in.DoneAt = store.RequestPending, nil
	rows[hashKey(hash)] = in
	return nil
}

func (m *Mem) GetVolumeCopyRequest(_ context.Context, hash []byte) (store.VolumeCopyRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.volumeCopyRequests[hashKey(hash)]
	if !ok || !m.projectAliveLocked(r.ProjectID) {
		return store.VolumeCopyRequest{}, store.ErrNotFound
	}
	return r, nil
}

func (m *Mem) DeclineVolumeCopyRequest(_ context.Context, hash []byte, userID uuid.UUID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.volumeCopyRequests[hashKey(hash)]
	if err := m.answerableLocked(r.RequestMeta, ok, userID, at); err != nil {
		return err
	}
	r.State, r.DoneAt = store.RequestDeclined, &at
	m.volumeCopyRequests[hashKey(hash)] = r
	return nil
}

func (m *Mem) ApproveVolumeCopyRequest(_ context.Context, hash []byte, userID uuid.UUID, in store.VolumeCopy) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.volumeCopyRequests[hashKey(hash)]
	if err := m.answerableLocked(r.RequestMeta, ok, userID, in.CreatedAt); err != nil {
		return err
	}
	if !in.Asked(r) {
		return store.ErrInvalid
	}
	for _, h := range in.Held {
		if len(m.holdingLocked(h.EntryID)) > 0 {
			return store.ErrServiceHeld
		}
	}
	for _, c := range m.volumeCopies {
		if c.Open && c.Overlaps(in) {
			return store.ErrConflict
		}
	}
	r.State, r.DoneAt = store.RequestApproved, &in.CreatedAt
	m.volumeCopyRequests[hashKey(hash)] = r
	if m.volumeCopies == nil {
		m.volumeCopies = map[uuid.UUID]store.VolumeCopy{}
	}
	m.volumeCopies[in.ID] = store.VolumeCopy{ID: in.ID, ProjectID: in.ProjectID, Entry: in.Entry, Volume: in.Volume, ToVolume: in.ToVolume, Mode: in.Mode,
		CreatedAt: in.CreatedAt, RequestedBy: in.RequestedBy, Via: in.Via, State: store.RunQueued, Step: store.VolumeCopyCheck,
		Old: store.VolumeCopySide{HostID: in.Old.HostID}, New: store.VolumeCopySide{HostID: in.New.HostID}, Held: slices.Clone(in.Held), Open: true}
	return nil
}

// volumeCopyLocked is a row with what is read beside it.
func (m *Mem) volumeCopyLocked(c store.VolumeCopy) store.VolumeCopy {
	c = c.Clone()
	c.ProjectSlug, c.Gone = m.projects[c.ProjectID].Slug, !m.projectAliveLocked(c.ProjectID)
	c.Old.HostName, c.New.HostName = m.hosts[c.Old.HostID].Name, m.hosts[c.New.HostID].Name
	return c
}

// findVolumeCopies is the copies that keep accepts, oldest first.
func (m *Mem) findVolumeCopies(keep func(store.VolumeCopy) bool) []store.VolumeCopy {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []store.VolumeCopy{}
	for _, c := range m.volumeCopies {
		if keep(c) {
			out = append(out, m.volumeCopyLocked(c))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return bytes.Compare(out[i].ID[:], out[j].ID[:]) < 0
	})
	return out
}

func (m *Mem) oneVolumeCopy(keep func(store.VolumeCopy) bool) (store.VolumeCopy, error) {
	got := m.findVolumeCopies(keep)
	if len(got) == 0 {
		return store.VolumeCopy{}, store.ErrNotFound
	}
	return got[0], nil
}

func (m *Mem) GetVolumeCopy(_ context.Context, id uuid.UUID) (store.VolumeCopy, error) {
	return m.oneVolumeCopy(func(c store.VolumeCopy) bool { return c.ID == id })
}

func (m *Mem) VolumeCopyByToken(_ context.Context, hash []byte) (store.VolumeCopy, error) {
	return m.oneVolumeCopy(func(c store.VolumeCopy) bool { return c.Open && c.SideOf(hash) != "" })
}

func (m *Mem) VolumeCopyByTask(_ context.Context, taskID uuid.UUID) (store.VolumeCopy, error) {
	is := func(id *uuid.UUID) bool { return id != nil && *id == taskID }
	return m.oneVolumeCopy(func(c store.VolumeCopy) bool { return is(c.Old.TaskID) || is(c.New.TaskID) })
}

func (m *Mem) ListOpenVolumeCopies(context.Context) ([]store.VolumeCopy, error) {
	return m.findVolumeCopies(func(c store.VolumeCopy) bool { return c.Open }), nil
}

func (m *Mem) ListLastVolumeCopies(_ context.Context, of store.VolumeCopyScope, max int) ([]store.VolumeCopy, error) {
	type route struct {
		project  uuid.UUID
		volume   string
		from, to uuid.UUID
	}
	all := m.findVolumeCopies(func(c store.VolumeCopy) bool {
		return (of.ProjectID == nil || c.ProjectID == *of.ProjectID) &&
			(of.HostID == nil || c.Old.HostID == *of.HostID || c.New.HostID == *of.HostID) &&
			(of.Projects == nil || slices.Contains(of.Projects, c.ProjectID))
	})
	slices.Reverse(all)
	seen, out := map[route]bool{}, []store.VolumeCopy{}
	for _, c := range all {
		key := route{c.ProjectID, c.Volume, c.Old.HostID, c.New.HostID}
		if c.Gone || seen[key] || len(out) == max {
			continue
		}
		seen[key] = true
		out = append(out, c)
	}
	return out, nil
}

func (m *Mem) LastVolumeRehearsal(_ context.Context, projectID, fromHostID, toHostID uuid.UUID, volume string) (store.VolumeCopy, error) {
	got := m.findVolumeCopies(func(c store.VolumeCopy) bool {
		return c.ProjectID == projectID && c.Old.HostID == fromHostID && c.New.HostID == toHostID && c.Volume == volume &&
			c.Mode == store.VolumeCopyRehearsal && c.State == store.RunSucceeded
	})
	if len(got) == 0 {
		return store.VolumeCopy{}, store.ErrNotFound
	}
	return slices.MaxFunc(got, func(a, b store.VolumeCopy) int { return a.FinishedAt.Compare(*b.FinishedAt) }), nil
}

func (m *Mem) UpdateVolumeCopy(_ context.Context, id uuid.UUID, change func(*store.VolumeCopy) error) (store.VolumeCopy, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.volumeCopies[id]
	if !ok {
		return store.VolumeCopy{}, store.ErrNotFound
	}
	old := m.volumeCopyLocked(rec)
	next := old.Clone()
	if err := change(&next); err != nil {
		return old, err
	}
	if err := store.VolumeCopyChange(old, next); err != nil {
		return old, err
	}
	m.volumeCopies[id] = next.Clone()
	return next, nil
}

func (m *Mem) PruneVolumeCopies(_ context.Context, before time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, c := range m.volumeCopies {
		if !c.Open && c.FinishedAt.Before(before) {
			delete(m.volumeCopies, id)
		}
	}
	return nil
}

func (m *Mem) ListDeployedVolumes(_ context.Context, entryID, hostID uuid.UUID, max int) ([]store.DeployedVolumes, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := []store.ImageDeploy{}
	for _, row := range m.imageDeploys {
		if row.EntryID == entryID && row.HostID == hostID {
			rows = append(rows, row)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if !rows[i].StartedAt.Equal(rows[j].StartedAt) {
			return rows[i].StartedAt.After(rows[j].StartedAt)
		}
		return bytes.Compare(rows[i].ID[:], rows[j].ID[:]) > 0
	})
	out := []store.DeployedVolumes{}
	for _, row := range rows[:min(len(rows), max)] {
		task := m.deployTasks[row.ID]
		out = append(out, store.DeployedVolumes{Action: task.action, Outcome: row.Outcome, InFlight: row.InFlight, SpecHash: row.SpecHash,
			Volumes: slices.Clone(task.volumes), Known: task.volumes != nil})
	}
	return out, nil
}
