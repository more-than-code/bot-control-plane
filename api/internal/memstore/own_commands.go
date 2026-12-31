package memstore

import (
	"bytes"
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Single approved commands on Deploybot's own server (api-v1 v1.145). Every
// method holds m.mu.

func cloneSealed(v *seal.Sealed) *seal.Sealed {
	if v == nil {
		return nil
	}
	return &seal.Sealed{Nonce: cloneBytes(v.Nonce), Ciphertext: cloneBytes(v.Ciphertext), KeyVersion: v.KeyVersion}
}

// ownCommandRowLocked is the row as a read returns it.
func (m *Mem) ownCommandRowLocked(c store.OwnCommand) store.OwnCommand {
	s := m.hostSessionRowLocked(store.HostSession{HostID: c.HostID, UserID: c.UserID, GrantID: c.GrantID})
	c.Hash, c.KeyHash, c.Content = cloneBytes(c.Hash), cloneBytes(c.KeyHash), cloneSealed(c.Content)
	c.HostName, c.UserName, c.UserEmail, c.GrantID = s.HostName, s.UserName, s.UserEmail, s.GrantID
	c.ClientName, c.ConnectedAt, c.LastUsedAt, c.GrantRevoked = s.ClientName, s.ConnectedAt, s.LastUsedAt, s.GrantRevoked
	return c
}

// ownCommandsLocked is the commands keep accepts, newest first.
func (m *Mem) ownCommandsLocked(keep func(store.OwnCommand) bool) []store.OwnCommand {
	out := []store.OwnCommand{}
	for _, c := range m.ownCommands {
		if keep(c) {
			out = append(out, m.ownCommandRowLocked(c))
		}
	}
	slices.SortFunc(out, func(a, b store.OwnCommand) int {
		if c := b.CreatedAt.Compare(a.CreatedAt); c != 0 {
			return c
		}
		return bytes.Compare(b.ID[:], a.ID[:])
	})
	return out
}

func (m *Mem) undecidedOnLocked(host uuid.UUID) bool {
	return len(m.ownCommandsLocked(func(c store.OwnCommand) bool { return c.HostID == host && c.Undecided() })) > 0
}

func (m *Mem) CreateOwnCommand(_ context.Context, in store.OwnCommand) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.undecidedOnLocked(in.HostID) {
		return store.ErrCommandUndecided
	}
	for id, c := range m.ownCommands {
		if in.GrantID != nil && c.GrantID != nil && *c.GrantID == *in.GrantID && c.HostID == in.HostID && c.State == store.RequestPending && c.ExpiresAt.After(in.CreatedAt) {
			c.ExpiresAt = in.CreatedAt
			m.ownCommands[id] = c
		}
	}
	in.State, in.Content = store.RequestPending, cloneSealed(in.Content)
	if m.ownCommands == nil {
		m.ownCommands = map[uuid.UUID]store.OwnCommand{}
	}
	m.ownCommands[in.ID] = in
	return nil
}

func (m *Mem) oneOwnCommand(keep func(store.OwnCommand) bool) (store.OwnCommand, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	got := m.ownCommandsLocked(keep)
	if len(got) == 0 {
		return store.OwnCommand{}, store.ErrNotFound
	}
	return got[0], nil
}

func (m *Mem) GetOwnCommand(_ context.Context, hash []byte) (store.OwnCommand, error) {
	return m.oneOwnCommand(func(c store.OwnCommand) bool { return bytes.Equal(c.Hash, hash) })
}

func (m *Mem) OwnCommandByID(_ context.Context, id uuid.UUID) (store.OwnCommand, error) {
	return m.oneOwnCommand(func(c store.OwnCommand) bool { return c.ID == id })
}

func (m *Mem) ListOwnCommands(_ context.Context, hostID uuid.UUID, limit int) ([]store.OwnCommand, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.ownCommandsLocked(func(c store.OwnCommand) bool {
		return c.HostID == hostID && c.State != store.RequestPending && c.State != store.RequestDeclined && c.State != store.RequestWithdrawn
	})
	for i := range out {
		out[i].Content = nil
	}
	return out[:min(limit, len(out))], nil
}

func (m *Mem) ListUndecidedOwnCommands(context.Context) ([]store.OwnCommand, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.ownCommandsLocked(store.OwnCommand.Undecided)
	slices.Reverse(out)
	for i := range out {
		out[i].Content = nil
	}
	return out, nil
}

func (m *Mem) answerOwnCommand(id, userID uuid.UUID, state string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.ownCommands[id]
	if !ok || c.UserID == nil || *c.UserID != userID {
		return store.ErrNotFound
	}
	if err := m.ownCommandRowLocked(c).OpenErr(at); err != nil {
		return err
	}
	if state == store.OwnCommandRunning && m.undecidedOnLocked(c.HostID) {
		return store.ErrCommandUndecided
	}
	c.State, c.AnsweredAt = state, &at
	m.ownCommands[id] = c
	return nil
}

func (m *Mem) StartOwnCommand(_ context.Context, id, userID uuid.UUID, at time.Time) error {
	return m.answerOwnCommand(id, userID, store.OwnCommandRunning, at)
}

func (m *Mem) DeclineOwnCommand(_ context.Context, id, userID uuid.UUID, at time.Time) error {
	return m.answerOwnCommand(id, userID, store.RequestDeclined, at)
}

// editOwnCommand changes a command that is in one of the states.
func (m *Mem) editOwnCommand(id uuid.UUID, edit func(*store.OwnCommand), states ...string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.ownCommands[id]
	if !ok || !slices.Contains(states, c.State) {
		return store.ErrNotFound
	}
	edit(&c)
	m.ownCommands[id] = c
	return nil
}

func (m *Mem) OwnCommandStarted(_ context.Context, id uuid.UUID, passkey string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.ownCommands[id]
	if !ok || c.State != store.OwnCommandRunning || c.StartedAt != nil {
		return store.ErrNotFound
	}
	c.Passkey, c.StartedAt = passkey, &at
	m.ownCommands[id] = c
	_ = m.editRelayHostLocked(c.HostID, func(h *store.RelayHost) { h.LastLoginAt = &at })
	return nil
}

func (m *Mem) FailOwnCommand(_ context.Context, id uuid.UUID, failure string, at time.Time) error {
	return m.editOwnCommand(id, func(c *store.OwnCommand) { c.State, c.Failure, c.EndedAt = store.OwnCommandFailed, failure, &at }, store.OwnCommandRunning)
}

func (m *Mem) HoldOwnCommand(_ context.Context, id uuid.UUID, content seal.Sealed, at time.Time) error {
	return m.editOwnCommand(id, func(c *store.OwnCommand) {
		c.State, c.EndedAt, c.Content = store.OwnCommandHeld, &at, cloneSealed(&content)
	}, store.OwnCommandRunning, store.OwnCommandUnknown)
}

func (m *Mem) LoseOwnCommand(_ context.Context, id uuid.UUID, at time.Time) error {
	return m.editOwnCommand(id, func(c *store.OwnCommand) { c.State, c.EndedAt = store.OwnCommandUnknown, &at }, store.OwnCommandRunning)
}

func (m *Mem) StopOwnCommand(_ context.Context, id uuid.UUID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.ownCommands[id]
	if !ok || !c.MayRun() {
		return store.ErrNotFound
	}
	if c.State, c.Stopped = store.OwnCommandUnknown, true; c.EndedAt == nil {
		c.EndedAt = &at
	}
	m.ownCommands[id] = c
	return nil
}

func (m *Mem) SendOwnCommand(_ context.Context, id uuid.UUID, from string, at time.Time) error {
	if from != store.OwnCommandHeld && from != store.OwnCommandUnknown {
		return store.ErrNotFound
	}
	return m.editOwnCommand(id, func(c *store.OwnCommand) { c.State, c.DecidedAt = store.OwnCommandSent, &at }, from)
}

func (m *Mem) DeleteOwnCommand(_ context.Context, id uuid.UUID, content *seal.Sealed, at time.Time) error {
	return m.editOwnCommand(id, func(c *store.OwnCommand) {
		c.State, c.DecidedAt, c.Content = store.OwnCommandDeleted, &at, cloneSealed(content)
	}, store.OwnCommandHeld, store.OwnCommandUnknown)
}

func (m *Mem) ForgetOwnCommands(_ context.Context, before time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, c := range m.ownCommands {
		if c.CreatedAt.Before(before) && !c.Undecided() {
			c.Content = nil
			m.ownCommands[id] = c
		}
	}
	return nil
}
