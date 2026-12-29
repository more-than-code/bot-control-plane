package memstore

import (
	"bytes"
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Settings of the server saved in the console (api-v1 v1.118, migration 0074).

func (m *Mem) ServerSettings(context.Context) (map[string][]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string][]byte{}
	for name, sealed := range m.serverSettings {
		out[name] = cloneBytes(sealed)
	}
	return out, nil
}

func (m *Mem) SaveServerSettings(_ context.Context, sealed map[string][]byte, _ uuid.UUID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for name, value := range sealed {
		m.putServerSetting(name, value, at)
	}
	return nil
}

func (m *Mem) ClearServerSettings(_ context.Context, names []string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	had := false
	for _, name := range names {
		if _, ok := m.serverSettings[name]; ok {
			had = true
			delete(m.serverSettings, name)
		}
	}
	return had, nil
}

func (m *Mem) ListServerSettingsAudit(_ context.Context, userID uuid.UUID, since time.Time, limit int) ([]store.AuditEntry, error) {
	items, _, err := m.listAudit(func(a store.AuditEntry) bool {
		return a.ActorUserID != nil && *a.ActorUserID == userID && !a.At.Before(since) &&
			(a.Action == "server_settings.save" || a.Action == "server_settings.clear")
	}, limit, nil)
	return items, err
}

func (m *Mem) ServerSettingRows(_ context.Context, names []string) ([]store.SealedSetting, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []store.SealedSetting
	for _, name := range names {
		if sealed, ok := m.serverSettings[name]; ok {
			out = append(out, store.SealedSetting{Name: name, Sealed: cloneBytes(sealed), At: m.serverSettingsAt[name]})
		}
	}
	return out, nil
}

func (m *Mem) SwapServerSettings(_ context.Context, swaps []store.SettingSwap, _ uuid.UUID, at time.Time, audit *store.AuditRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, w := range swaps {
		now, there := m.serverSettings[w.Name]
		if there != (w.Old != nil) || !bytes.Equal(now, w.Old) {
			return store.ErrSettingChanged
		}
	}
	for _, w := range swaps {
		if w.New == nil {
			delete(m.serverSettings, w.Name)
			continue
		}
		m.putServerSetting(w.Name, w.New, at)
	}
	if audit != nil {
		m.insertAuditLocked(*audit)
	}
	return nil
}

// putServerSetting needs m.mu.
func (m *Mem) putServerSetting(name string, sealed []byte, at time.Time) {
	if m.serverSettings == nil {
		m.serverSettings, m.serverSettingsAt = map[string][]byte{}, map[string]time.Time{}
	}
	m.serverSettings[name], m.serverSettingsAt[name] = cloneBytes(sealed), at
}
