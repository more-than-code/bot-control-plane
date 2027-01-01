package memstore

import (
	"bytes"
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// SSH relays and host sessions (api-v1 v1.135). Every method holds m.mu.

type relayState struct {
	relays   map[uuid.UUID]store.Relay // by organization
	sessions map[uuid.UUID]store.HostSession
	commands map[uuid.UUID][]store.HostCommand
	left     map[uuid.UUID]map[uuid.UUID]time.Time // by organization and host
}

func (m *Mem) relayLocked() *relayState {
	if m.relay == nil {
		m.relay = &relayState{relays: map[uuid.UUID]store.Relay{}, sessions: map[uuid.UUID]store.HostSession{}, commands: map[uuid.UUID][]store.HostCommand{}, left: map[uuid.UUID]map[uuid.UUID]time.Time{}}
	}
	return m.relay
}

// relayRowLocked is the row as a read returns it.
func (m *Mem) relayRowLocked(r store.Relay) store.Relay {
	r.SetByName, r.SetByEmail = "", ""
	if r.SetBy != nil {
		u := m.users[*r.SetBy]
		r.SetByName, r.SetByEmail = u.Name, u.Email
	}
	r.Hosts = append([]store.RelayHost{}, r.Hosts...)
	for i := range r.Hosts {
		r.Hosts[i].HostName = m.hosts[r.Hosts[i].HostID].Name
	}
	slices.SortFunc(r.Hosts, func(a, b store.RelayHost) int {
		if c := strings.Compare(a.HostName, b.HostName); c != 0 {
			return c
		}
		return bytes.Compare(a.HostID[:], b.HostID[:])
	})
	return r
}

func (m *Mem) PutRelay(_ context.Context, in store.Relay) (store.Relay, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.relayLocked()
	old, had := st.relays[in.OrgID]
	in.CreatedAt, in.LastSeenAt, in.ProvenAt = in.UpdatedAt, nil, nil
	if had {
		in.ID, in.CreatedAt, in.LastSeenAt = old.ID, old.CreatedAt, old.LastSeenAt
		if old.ServerID == in.ServerID {
			in.ProvenAt = old.ProvenAt
		}
		if old.GoogleProject == in.GoogleProject {
			in.SetBy = old.SetBy
		}
	}
	for org, r := range st.relays {
		if org != in.OrgID && r.ServerID == in.ServerID && r.ProvenAt != nil {
			return store.Relay{}, store.ErrConflict
		}
	}
	in.Hosts = append([]store.RelayHost{}, in.Hosts...)
	for i, h := range in.Hosts {
		host, ok := m.hosts[h.HostID]
		if !ok || host.OrgID != in.OrgID || host.ArchivedAt != nil {
			return store.Relay{}, store.ErrNotFound
		}
		for org, r := range st.relays {
			if _, taken := r.Host(h.HostID); taken && org != in.OrgID {
				return store.Relay{}, store.ErrNotFound
			}
		}
		was, _ := old.Host(h.HostID)
		h.LastLoginAt, h.OffAt, h.OffBy = was.LastLoginAt, was.OffAt, was.OffBy
		if h.TurnOn {
			h.OffAt, h.OffBy, h.TurnOn = nil, nil, false
		}
		in.Hosts[i] = h
	}
	st.leave(old, in, in.UpdatedAt)
	st.relays[in.OrgID] = in
	return m.relayRowLocked(in), nil
}

func (m *Mem) GetRelay(_ context.Context, orgID uuid.UUID) (store.Relay, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.relayLocked().relays[orgID]
	if !ok {
		return store.Relay{}, store.ErrNotFound
	}
	return m.relayRowLocked(r), nil
}

func (m *Mem) RelaysByServer(_ context.Context, serverID string) ([]store.Relay, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []store.Relay
	for _, r := range m.relayLocked().relays {
		if r.ServerID == serverID {
			r = m.relayRowLocked(r)
			r.Hosts = nil
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b store.Relay) int { return bytes.Compare(a.ID[:], b.ID[:]) })
	return out, nil
}

func (m *Mem) ProveRelay(_ context.Context, id uuid.UUID, serverID string, at time.Time) ([]store.Relay, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var mine store.Relay
	var drafts []store.Relay
	for _, r := range m.relayLocked().relays {
		switch {
		case r.ServerID != serverID:
		case r.ID == id:
			mine = r
		case r.ProvenAt != nil:
			return nil, store.ErrConflict
		default:
			r = m.relayRowLocked(r)
			r.Hosts = nil
			drafts = append(drafts, r)
		}
	}
	if mine.ID != id {
		return nil, store.ErrNotFound
	}
	if mine.ProvenAt == nil {
		mine.ProvenAt = &at
	}
	mine.LastSeenAt = &at
	m.relay.relays[mine.OrgID] = mine
	for _, r := range drafts {
		m.relay.leave(m.relay.relays[r.OrgID], store.Relay{}, at)
		delete(m.relay.relays, r.OrgID)
	}
	slices.SortFunc(drafts, func(a, b store.Relay) int { return bytes.Compare(a.ID[:], b.ID[:]) })
	return drafts, nil
}

func (m *Mem) ListLeftRelays(_ context.Context, userID uuid.UUID) ([]store.LeftRelay, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []store.LeftRelay{}
	for org, r := range m.relayLocked().relays {
		if m.orgMembers[orgMemberKey(org, userID)].Role != store.OrgRoleOwner || r.SetBy != nil && *r.SetBy == userID {
			continue
		}
		r = m.relayRowLocked(r)
		out = append(out, store.LeftRelay{RelayID: r.ID, OrgID: org, OrgName: m.orgs[org].Name, SetBy: r.SetBy, Email: r.SetByEmail, UpdatedAt: r.UpdatedAt})
	}
	slices.SortFunc(out, func(a, b store.LeftRelay) int { return bytes.Compare(a.RelayID[:], b.RelayID[:]) })
	return out, nil
}

func (m *Mem) DeleteRelay(_ context.Context, orgID uuid.UUID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.relayLocked().relays[orgID]
	if !ok {
		return store.ErrNotFound
	}
	m.relay.leave(r, store.Relay{}, at)
	delete(m.relay.relays, orgID)
	return nil
}

// leave notes the hosts of was that now does not have.
func (st *relayState) leave(was, now store.Relay, at time.Time) {
	for _, h := range was.Hosts {
		if _, kept := now.Host(h.HostID); kept {
			continue
		}
		if st.left[was.OrgID] == nil {
			st.left[was.OrgID] = map[uuid.UUID]time.Time{}
		}
		st.left[was.OrgID][h.HostID] = at
	}
}

func (m *Mem) ListLeftHosts(_ context.Context, orgID uuid.UUID) ([]store.LeftHost, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []store.LeftHost{}
	for id, at := range m.relayLocked().left[orgID] {
		if _, back := m.relay.relays[orgID].Host(id); !back {
			out = append(out, store.LeftHost{HostID: id, Name: m.hosts[id].Name, LeftAt: at})
		}
	}
	slices.SortFunc(out, func(a, b store.LeftHost) int {
		return cmp.Or(a.LeftAt.Compare(b.LeftAt), strings.Compare(a.Name, b.Name), bytes.Compare(a.HostID[:], b.HostID[:]))
	})
	return out, nil
}

func (m *Mem) ForgetLeftHosts(_ context.Context, orgID uuid.UUID, hosts []store.LeftHost) ([]uuid.UUID, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	left, out := m.relayLocked().left[orgID], []uuid.UUID{}
	for _, h := range hosts {
		if at, ok := left[h.HostID]; ok && at.Equal(h.LeftAt) {
			delete(left, h.HostID)
			out = append(out, h.HostID)
		}
	}
	return out, nil
}

func (m *Mem) SetRelaySeen(_ context.Context, id uuid.UUID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for org, r := range m.relayLocked().relays {
		if r.ID == id {
			r.LastSeenAt = &at
			m.relay.relays[org] = r
			return nil
		}
	}
	return store.ErrNotFound
}

// editRelayHostLocked changes the relay's entry for a host.
func (m *Mem) editRelayHostLocked(hostID uuid.UUID, edit func(*store.RelayHost)) error {
	for org, r := range m.relayLocked().relays {
		for i := range r.Hosts {
			if r.Hosts[i].HostID == hostID {
				edit(&r.Hosts[i])
				m.relay.relays[org] = r
				return nil
			}
		}
	}
	return store.ErrNotFound
}

func (m *Mem) TurnOffRelayHost(_ context.Context, hostID, userID uuid.UUID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.editRelayHostLocked(hostID, func(h *store.RelayHost) {
		if h.OffAt != nil && !at.After(*h.OffAt) {
			at = h.OffAt.Add(time.Microsecond)
		}
		h.OffAt, h.OffBy = &at, &userID
	})
}

func (m *Mem) TurnOnRelayHost(_ context.Context, relayID, hostID uuid.UUID, offAt *time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.relayLocked().relays {
		h, ok := r.Host(hostID)
		if ok && r.ID == relayID && (h.OffAt == nil && offAt == nil || h.OffAt != nil && offAt != nil && h.OffAt.Equal(*offAt)) {
			return m.editRelayHostLocked(hostID, func(h *store.RelayHost) { h.OffAt, h.OffBy = nil, nil })
		}
	}
	return store.ErrConflict
}

// hostSessionRowLocked is the row as a read returns it.
func (m *Mem) hostSessionRowLocked(s store.HostSession) store.HostSession {
	s.Hash, s.KeyHash = cloneBytes(s.Hash), cloneBytes(s.KeyHash)
	s.HostName = m.hosts[s.HostID].Name
	if s.UserID != nil {
		s.UserName, s.UserEmail = m.users[*s.UserID].Name, m.users[*s.UserID].Email
	}
	s.GrantRevoked = true
	if s.GrantID != nil {
		if g, ok := m.oauthGrants[*s.GrantID]; ok {
			at := g.CreatedAt
			s.ClientName, s.ConnectedAt, s.LastUsedAt = m.oauthClients[g.ClientID].Name, &at, g.LastUsedAt
			s.GrantRevoked = g.RevokedAt != nil
		} else {
			s.GrantID = nil
		}
	}
	return s
}

func (m *Mem) CreateHostSession(_ context.Context, in store.HostSession) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.relayLocked()
	for id, s := range st.sessions {
		if in.GrantID != nil && s.GrantID != nil && *s.GrantID == *in.GrantID && s.HostID == in.HostID && s.State == store.RequestPending && s.ExpiresAt.After(in.CreatedAt) {
			s.ExpiresAt = in.CreatedAt
			st.sessions[id] = s
		}
	}
	in.State = store.RequestPending
	st.sessions[in.ID] = in
	return nil
}

// hostSessionsLocked is the sessions keep accepts, newest first.
func (m *Mem) hostSessionsLocked(keep func(store.HostSession) bool) []store.HostSession {
	out := []store.HostSession{}
	for _, s := range m.relayLocked().sessions {
		if keep(s) {
			out = append(out, m.hostSessionRowLocked(s))
		}
	}
	slices.SortFunc(out, func(a, b store.HostSession) int {
		if c := b.CreatedAt.Compare(a.CreatedAt); c != 0 {
			return c
		}
		return bytes.Compare(b.ID[:], a.ID[:])
	})
	return out
}

func (m *Mem) oneHostSession(keep func(store.HostSession) bool) (store.HostSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	got := m.hostSessionsLocked(keep)
	if len(got) == 0 {
		return store.HostSession{}, store.ErrNotFound
	}
	return got[0], nil
}

func (m *Mem) GetHostSession(_ context.Context, hash []byte) (store.HostSession, error) {
	return m.oneHostSession(func(s store.HostSession) bool { return bytes.Equal(s.Hash, hash) })
}

func (m *Mem) HostSessionByID(_ context.Context, id uuid.UUID) (store.HostSession, error) {
	return m.oneHostSession(func(s store.HostSession) bool { return s.ID == id })
}

func (m *Mem) ListHostSessions(_ context.Context, hostID uuid.UUID, limit int) ([]store.HostSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.hostSessionsLocked(func(s store.HostSession) bool {
		return s.HostID == hostID && s.State != store.RequestPending && s.State != store.RequestDeclined && s.State != store.RequestWithdrawn
	})
	return out[:min(limit, len(out))], nil
}

func (m *Mem) ListActiveHostSessions(context.Context) ([]store.HostSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.hostSessionsLocked(store.HostSession.Active)
	slices.Reverse(out)
	return out, nil
}

func (m *Mem) answerHostSession(id, userID uuid.UUID, state string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.relayLocked().sessions[id]
	if !ok || s.UserID == nil || *s.UserID != userID {
		return store.ErrNotFound
	}
	if err := m.hostSessionRowLocked(s).OpenErr(at); err != nil {
		return err
	}
	if state == store.HostSessionOpening && len(m.hostSessionsLocked(func(o store.HostSession) bool { return o.OrgID == s.OrgID && o.Active() })) > 0 {
		return store.ErrConflict
	}
	s.State, s.AnsweredAt = state, &at
	m.relay.sessions[id] = s
	return nil
}

func (m *Mem) StartHostSession(_ context.Context, id, userID uuid.UUID, at time.Time) error {
	return m.answerHostSession(id, userID, store.HostSessionOpening, at)
}

func (m *Mem) DeclineHostSession(_ context.Context, id, userID uuid.UUID, at time.Time) error {
	return m.answerHostSession(id, userID, store.RequestDeclined, at)
}

// editHostSessionLocked changes the session when ok accepts it.
func (m *Mem) editHostSessionLocked(id uuid.UUID, ok func(store.HostSession) bool, edit func(*store.HostSession)) error {
	s, found := m.relayLocked().sessions[id]
	if !found || !ok(s) {
		return store.ErrNotFound
	}
	edit(&s)
	m.relay.sessions[id] = s
	return nil
}

func hostSessionOpening(s store.HostSession) bool { return s.State == store.HostSessionOpening }

func (m *Mem) HostSessionOpened(_ context.Context, id uuid.UUID, passkey string, at, ends time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.editHostSessionLocked(id, hostSessionOpening, func(s *store.HostSession) {
		s.State, s.Passkey, s.OpenedAt, s.EndsAt = store.HostSessionOpen, passkey, &at, &ends
		_ = m.editRelayHostLocked(s.HostID, func(h *store.RelayHost) { h.LastLoginAt = &at })
	})
}

func (m *Mem) FailHostSession(_ context.Context, id uuid.UUID, failure string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.editHostSessionLocked(id, hostSessionOpening, func(s *store.HostSession) { s.State, s.Failure = store.HostSessionFailed, failure })
}

func (m *Mem) EndHostSession(_ context.Context, id uuid.UUID, by *uuid.UUID, why string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.editHostSessionLocked(id, store.HostSession.Active, func(s *store.HostSession) {
		s.State, s.EndedAt, s.EndedBy, s.EndReason = store.HostSessionEnded, &at, by, why
		for i := range m.relay.commands[id] {
			if c := &m.relay.commands[id][i]; c.State == store.HostCommandRunning {
				c.State, c.FinishedAt, c.ChangedAt = store.HostCommandUnknown, &at, at
			}
		}
	})
}

func (m *Mem) AddHostCommand(_ context.Context, sessionID uuid.UUID, command string, seconds, most int, at time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.relayLocked().sessions[sessionID]
	if !ok {
		return 0, store.ErrNotFound
	}
	if s.State != store.HostSessionOpen {
		return 0, store.ErrState
	}
	had := m.relay.commands[sessionID]
	if len(had) >= most {
		return 0, store.ErrTooManyHostCommands
	}
	if len(had) > 0 && had[len(had)-1].State == store.HostCommandRunning {
		return 0, store.ErrConflict
	}
	m.relay.commands[sessionID] = append(had, store.HostCommand{Number: len(had) + 1, Command: command, Seconds: seconds, State: store.HostCommandRunning, StartedAt: at, ChangedAt: at})
	return len(had) + 1, nil
}

func (m *Mem) editHostCommand(sessionID uuid.UUID, number int, edit func(*store.HostCommand)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.relayLocked().commands[sessionID]
	if number < 1 || number > len(list) || list[number-1].State != store.HostCommandRunning {
		return store.ErrNotFound
	}
	edit(&list[number-1])
	return nil
}

func (m *Mem) SetHostCommandOutput(_ context.Context, sessionID uuid.UUID, number int, stdout, stderr store.HostOutput, at time.Time) error {
	return m.editHostCommand(sessionID, number, func(c *store.HostCommand) { c.Stdout, c.Stderr, c.ChangedAt = stdout, stderr, at })
}

func (m *Mem) FinishHostCommand(_ context.Context, sessionID uuid.UUID, in store.HostCommand) error {
	return m.editHostCommand(sessionID, in.Number, func(c *store.HostCommand) {
		c.Stdout, c.Stderr, c.State, c.Exit, c.FinishedAt, c.ChangedAt = in.Stdout, in.Stderr, in.State, in.Exit, in.FinishedAt, *in.FinishedAt
	})
}

func (m *Mem) GetHostCommand(_ context.Context, sessionID uuid.UUID, number int) (store.HostCommand, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.relayLocked().commands[sessionID]
	if number == 0 {
		number = len(list)
	}
	if number < 1 || number > len(list) {
		return store.HostCommand{}, store.ErrNotFound
	}
	return list[number-1], nil
}

func (m *Mem) ListHostCommands(_ context.Context, sessionID uuid.UUID, since time.Time, maxBytes int) ([]store.HostCommand, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []store.HostCommand{}
	for _, c := range m.relayLocked().commands[sessionID] {
		if !c.ChangedAt.Before(since) {
			out = append(out, c)
		}
	}
	slices.SortStableFunc(out, func(a, b store.HostCommand) int { return a.ChangedAt.Compare(b.ChangedAt) })
	size := 0
	for i, c := range out {
		size += len(c.Command) + len(c.Stdout.Head) + len(c.Stdout.Tail) + len(c.Stderr.Head) + len(c.Stderr.Tail)
		if size > maxBytes && i >= 2 {
			return out[:i], true, nil
		}
	}
	return out, false, nil
}

func (m *Mem) ForgetHostCommands(_ context.Context, before time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, list := range m.relayLocked().commands {
		for i := range list {
			if c := &list[i]; c.StartedAt.Before(before) && c.State != store.HostCommandRunning {
				c.Command, c.Stdout.Head, c.Stdout.Tail, c.Stderr.Head, c.Stderr.Tail = "", "", "", "", ""
			}
		}
	}
	return nil
}
