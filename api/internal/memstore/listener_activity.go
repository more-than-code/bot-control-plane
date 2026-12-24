package memstore

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

type listenerKey struct {
	host uuid.UUID
	port int
	day  time.Time
}

func (m *Mem) AddListenerLooks(_ context.Context, hostID uuid.UUID, looks []store.ListenerLook, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, l := range looks {
		key := listenerKey{hostID, l.Port, store.UTCDay(at)}
		d := m.listenerDays[key]
		m.listenerDays[key] = store.ListenerDay{
			Port: l.Port, Day: key.day, Looks: d.Looks + 1,
			Local: d.Local || l.Local, Private: d.Private || l.Private, Public: d.Public || l.Public,
		}
	}
	return nil
}

func (m *Mem) ListListenerDays(_ context.Context, hostID uuid.UUID) ([]store.ListenerDay, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []store.ListenerDay{}
	for key, d := range m.listenerDays {
		if key.host == hostID {
			out = append(out, d)
		}
	}
	slices.SortFunc(out, func(a, b store.ListenerDay) int {
		return cmp.Or(a.Port-b.Port, a.Day.Compare(b.Day))
	})
	return out, nil
}

func (m *Mem) PruneListenerDays(_ context.Context, before time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key := range m.listenerDays {
		if key.day.Before(store.UTCDay(before)) {
			delete(m.listenerDays, key)
		}
	}
	return nil
}

// PutListenerDay sets one port's day (tests).
func (m *Mem) PutListenerDay(hostID uuid.UUID, d store.ListenerDay) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d.Day = store.UTCDay(d.Day)
	m.listenerDays[listenerKey{hostID, d.Port, d.Day}] = d
}
