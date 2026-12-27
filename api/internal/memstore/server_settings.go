package memstore

import (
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

func (m *Mem) SaveServerSettings(_ context.Context, sealed map[string][]byte, _ uuid.UUID, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.serverSettings == nil {
		m.serverSettings = map[string][]byte{}
	}
	for name, value := range sealed {
		m.serverSettings[name] = cloneBytes(value)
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
