package memstore

import (
	"bytes"
	"context"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Retired secret values (api-v1 v1.74), as migration 0048's trigger keeps
// them: every write of a set's values goes through setEnvValuesLocked.

type retiredRec struct {
	id        int
	projectID uuid.UUID
	value     store.RetiredValue
}

// setEnvValuesLocked stores next as the set's values and retires each
// secret value it replaces or removes. The caller holds m.mu.
func (m *Mem) setEnvValuesLocked(projectID uuid.UUID, name string, next []envValueRec, at time.Time) {
	id := envKey(projectID, name)
	m.retireLocked(projectID, name, m.envValues[id], next, at)
	if next == nil {
		delete(m.envValues, id)
		return
	}
	m.envValues[id] = next
}

// retireLocked keeps each secret value of old (not a placeholder) whose key
// is gone from next or holds other ciphertext there. The caller holds m.mu.
func (m *Mem) retireLocked(projectID uuid.UUID, name string, old, next []envValueRec, at time.Time) {
	if _, ok := m.projects[projectID]; !ok {
		return
	}
	now := map[string][]byte{}
	for _, v := range next {
		if v.IsSecret {
			now[v.Key] = v.Ciphertext
		}
	}
	for _, v := range old {
		if !v.IsSecret || v.NeedsValue || len(v.Ciphertext) == 0 {
			continue
		}
		if c, ok := now[v.Key]; ok && bytes.Equal(c, v.Ciphertext) {
			continue
		}
		m.retiredSeq++
		m.retired = append(m.retired, retiredRec{id: m.retiredSeq, projectID: projectID, value: store.RetiredValue{
			SetName: name, Key: v.Key, Nonce: append([]byte(nil), v.Nonce...), Ciphertext: append([]byte(nil), v.Ciphertext...),
			KeyVersion: v.KeyVersion, Generated: v.Generated, RetiredAt: at,
		}})
	}
}

// lastSwapsLocked is, per host, the newest row of the entry that put a
// container in place (a successful deploy or rollback, or an agent
// rollback), and whether it was a deploy. The caller holds m.mu.
func (m *Mem) lastSwapsLocked(entryID uuid.UUID) map[uuid.UUID]store.ImageDeploy {
	out := map[uuid.UUID]store.ImageDeploy{}
	for id, row := range m.imageDeploys {
		if row.EntryID != entryID || (row.Outcome != "succeeded" && row.Outcome != "auto_rolled_back") {
			continue
		}
		if prev, ok := out[row.HostID]; ok && !row.StartedAt.After(prev.StartedAt) {
			continue
		}
		if m.deployTasks[id].action == "rollback" {
			row.Outcome = "rollback"
		}
		out[row.HostID] = row
	}
	return out
}

// liveForLocked reports whether the entry may still hold a value retired at.
func (m *Mem) liveForLocked(entryID uuid.UUID, at time.Time) bool {
	for _, row := range m.lastSwapsLocked(entryID) {
		if !(row.Outcome == "succeeded" && row.StartedAt.After(at.Add(store.RetiredFreshMargin))) {
			return true
		}
	}
	return false
}

// ListLiveRetired implements store.Store.ListLiveRetired.
func (m *Mem) ListLiveRetired(_ context.Context, projectID, entryID uuid.UUID) ([]store.RetiredValue, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []store.RetiredValue{}
	if e, ok := m.entries[entryID]; !ok || e.ProjectID != projectID {
		return out, nil
	}
	for _, r := range m.retired {
		if r.projectID == projectID && m.liveForLocked(entryID, r.value.RetiredAt) {
			v := r.value
			v.Nonce = append([]byte(nil), v.Nonce...)
			v.Ciphertext = append([]byte(nil), v.Ciphertext...)
			out = append(out, v)
		}
	}
	return out, nil
}

// PruneRetired implements store.Store.PruneRetired.
func (m *Mem) PruneRetired(_ context.Context, projectID *uuid.UUID) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	kept := m.retired[:0]
	n := 0
	for _, r := range m.retired {
		if projectID != nil && r.projectID != *projectID {
			kept = append(kept, r)
			continue
		}
		live := false
		for _, e := range m.entries {
			if e.ProjectID == r.projectID && e.Kind == "image" && m.liveForLocked(e.ID, r.value.RetiredAt) {
				live = true
				break
			}
		}
		if live {
			kept = append(kept, r)
			continue
		}
		n++
	}
	m.retired = kept
	sort.Slice(m.retired, func(i, j int) bool { return m.retired[i].id < m.retired[j].id })
	return n, nil
}
