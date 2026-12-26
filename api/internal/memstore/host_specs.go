package memstore

import (
	"context"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

func (m *Mem) SetHostSpecs(_ context.Context, hostID uuid.UUID, specs store.HostSpecs) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	h, ok := m.hosts[hostID]
	if !ok {
		return store.ErrNotFound
	}
	h.Specs = &specs
	m.hosts[hostID] = h
	return nil
}
