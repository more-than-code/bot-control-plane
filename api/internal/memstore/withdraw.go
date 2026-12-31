package memstore

import (
	"bytes"
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// withdrawRow takes the request key out of rows back. meta is the shared
// part of a row, about its type and what it is about.
func withdrawRow[T any](rows map[string]T, key string, userID uuid.UUID, at time.Time, meta func(*T) *store.RequestMeta, about func(T) store.ClosedRequest) (store.ClosedRequest, bool, error) {
	row, ok := rows[key]
	if !ok || meta(&row).UserID != userID {
		return store.ClosedRequest{}, false, nil
	}
	out, m := about(row), meta(&row)
	var err error
	if out.State, out.Withdrawn, err = m.Withdraw(at); out.Withdrawn {
		m.State, m.DoneAt = out.State, &at
		rows[key] = row
	}
	return out, true, err
}

func (m *Mem) WithdrawRequest(_ context.Context, hash []byte, userID uuid.UUID, at time.Time) (store.ClosedRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := hashKey(hash)
	inProject := func(kind string, id uuid.UUID) store.ClosedRequest {
		return store.ClosedRequest{Type: kind, ProjectID: &id}
	}
	inOrg := func(kind string, id uuid.UUID) store.ClosedRequest {
		return store.ClosedRequest{Type: kind, OrgID: &id}
	}
	dbs := m.databasesLocked()
	for _, take := range []func() (store.ClosedRequest, bool, error){
		func() (store.ClosedRequest, bool, error) {
			return withdrawRow(m.valueRequests, key, userID, at, func(r *store.ValueRequest) *store.RequestMeta { return &r.RequestMeta },
				func(r store.ValueRequest) store.ClosedRequest { return inProject(store.RequestTypeValue, r.ProjectID) })
		},
		func() (store.ClosedRequest, bool, error) {
			return withdrawRow(m.fileRequests, key, userID, at, func(r *store.FileRequest) *store.RequestMeta { return &r.RequestMeta },
				func(r store.FileRequest) store.ClosedRequest { return inProject(store.RequestTypeFile, r.ProjectID) })
		},
		func() (store.ClosedRequest, bool, error) {
			return withdrawRow(m.connectRequests, key, userID, at, func(r *store.ConnectRequest) *store.RequestMeta { return &r.RequestMeta },
				func(r store.ConnectRequest) store.ClosedRequest {
					return inProject(store.RequestTypeConnect, r.ProjectID)
				})
		},
		func() (store.ClosedRequest, bool, error) {
			return withdrawRow(m.copyRequests, key, userID, at, func(r *store.CopyRequest) *store.RequestMeta { return &r.RequestMeta },
				func(r store.CopyRequest) store.ClosedRequest { return inProject(store.RequestTypeCopy, r.ProjectID) })
		},
		func() (store.ClosedRequest, bool, error) {
			return withdrawRow(dbs.requests, key, userID, at, func(r *store.DatabaseRequest) *store.RequestMeta { return &r.RequestMeta },
				func(r store.DatabaseRequest) store.ClosedRequest {
					return inProject(databaseRequestType(r.Kind), r.ProjectID)
				})
		},
		func() (store.ClosedRequest, bool, error) {
			return withdrawRow(m.volumeCopyRequests, key, userID, at, func(r *store.VolumeCopyRequest) *store.RequestMeta { return &r.RequestMeta },
				func(r store.VolumeCopyRequest) store.ClosedRequest {
					return inProject(store.RequestTypeVolumeCopy, r.ProjectID)
				})
		},
		func() (store.ClosedRequest, bool, error) {
			return withdrawRow(m.unlockRequests, key, userID, at, func(r *store.UnlockRequest) *store.RequestMeta { return &r.RequestMeta },
				func(r store.UnlockRequest) store.ClosedRequest {
					return inProject(store.RequestTypeUnlock, r.ProjectID)
				})
		},
		func() (store.ClosedRequest, bool, error) {
			return withdrawRow(dbs.sqlRequests, key, userID, at, func(r *store.SQLRequest) *store.RequestMeta { return &r.RequestMeta },
				func(r store.SQLRequest) store.ClosedRequest { return inProject("sql_"+r.Kind, r.ProjectID) })
		},
		func() (store.ClosedRequest, bool, error) {
			return withdrawRow(m.setupRequests, key, userID, at, func(r *store.SetupRequest) *store.RequestMeta { return &r.RequestMeta },
				func(r store.SetupRequest) store.ClosedRequest {
					out := inOrg(store.RequestTypeSetup, r.OrgID)
					if len(r.Projects) == 1 && r.Projects[0].ID != uuid.Nil {
						out.ProjectID = &r.Projects[0].ID
					}
					return out
				})
		},
		func() (store.ClosedRequest, bool, error) {
			return withdrawRow(m.removalRequests, key, userID, at, func(r *store.RemovalRequest) *store.RequestMeta { return &r.RequestMeta },
				func(r store.RemovalRequest) store.ClosedRequest { return inOrg(store.RequestTypeRemoval, r.OrgID) })
		},
		func() (store.ClosedRequest, bool, error) {
			return withdrawRow(m.hostApprovals, key, userID, at, func(r *store.HostApprovalRequest) *store.RequestMeta { return &r.RequestMeta },
				func(r store.HostApprovalRequest) store.ClosedRequest {
					return inOrg(store.RequestTypeHostApproval, r.OrgID)
				})
		},
	} {
		if out, found, err := take(); found {
			return out, err
		}
	}
	for id, s := range m.relayLocked().sessions {
		if !bytes.Equal(s.Hash, hash) || s.UserID == nil || *s.UserID != userID {
			continue
		}
		out := inOrg(store.RequestTypeHostSession, s.OrgID)
		out.HostID = &s.HostID
		var err error
		if out.State, out.Withdrawn, err = (store.RequestMeta{State: s.State, ExpiresAt: s.ExpiresAt}).Withdraw(at); out.Withdrawn {
			s.State, s.AnsweredAt = out.State, &at
			m.relay.sessions[id] = s
		}
		return out, err
	}
	for id, c := range m.ownCommands {
		if !bytes.Equal(c.Hash, hash) || c.UserID == nil || *c.UserID != userID {
			continue
		}
		out := inOrg(store.RequestTypeHostCommand, c.OrgID)
		out.HostID = &c.HostID
		var err error
		if out.State, out.Withdrawn, err = (store.RequestMeta{State: c.State, ExpiresAt: c.ExpiresAt}).Withdraw(at); out.Withdrawn {
			c.State, c.AnsweredAt = out.State, &at
			m.ownCommands[id] = c
		}
		return out, err
	}
	return store.ClosedRequest{}, store.ErrNotFound
}
