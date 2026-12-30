package seal

import (
	"crypto/sha256"
	"sync"
	"time"
)

// memory keeps opened small keys for a short time, never on disk, so that a page
// of masked log lines does not ask AWS for every secret each time.
type memory struct {
	keep time.Duration // 0 keeps nothing

	mu    sync.Mutex
	keys  map[[sha256.Size]byte]remembered
	sweep *time.Timer // set while there is something to forget
}

type remembered struct {
	small []byte
	until time.Time
}

func newMemory(keep time.Duration) *memory {
	return &memory{keep: keep, keys: map[[sha256.Size]byte]remembered{}}
}

// memoryID names a lock together with the record it was opened for, so that a
// lock moved to another record is not found here and AWS refuses it.
func memoryID(lock []byte, ref Ref) [sha256.Size]byte {
	h := sha256.New()
	for _, part := range []string{ref.Text, ref.Kind, ref.Owner} {
		sum := sha256.Sum256([]byte(part))
		h.Write(sum[:])
	}
	h.Write(lock)
	return [sha256.Size]byte(h.Sum(nil))
}

func (m *memory) get(id [sha256.Size]byte) ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.keys[id]
	if !ok || !time.Now().Before(r.until) {
		return nil, false
	}
	return append([]byte(nil), r.small...), true
}

func (m *memory) put(id [sha256.Size]byte, small []byte) {
	if m.keep <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.keys[id] = remembered{small: append([]byte(nil), small...), until: time.Now().Add(m.keep)}
	if m.sweep == nil {
		m.sweep = time.AfterFunc(m.keep, m.forget)
	}
}

// forget overwrites and drops what is over its time, and comes back for the rest.
func (m *memory) forget() {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	var next time.Time
	for id, r := range m.keys {
		if !now.Before(r.until) {
			clear(r.small)
			delete(m.keys, id)
		} else if next.IsZero() || r.until.Before(next) {
			next = r.until
		}
	}
	m.sweep = nil
	if !next.IsZero() {
		m.sweep = time.AfterFunc(next.Sub(now), m.forget)
	}
}
