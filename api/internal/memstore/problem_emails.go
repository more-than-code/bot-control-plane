package memstore

import (
	"context"
	"slices"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Emails about host problems (api-v1 v1.95), as db/problem_emails.go.

type problemEmailKey struct {
	user          uuid.UUID
	kind, subject string
}

func (m *Mem) ProblemEmailsOn(_ context.Context, userID uuid.UUID) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.users[userID]; !ok {
		return false, store.ErrNotFound
	}
	return !m.problemEmailsOff[userID], nil
}

func (m *Mem) SetProblemEmails(_ context.Context, userID uuid.UUID, on bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.users[userID]; !ok {
		return store.ErrNotFound
	}
	m.problemEmailsOff[userID] = !on
	return nil
}

func (m *Mem) ListProblemRecipients(_ context.Context, orgIDs []uuid.UUID) ([]store.ProblemRecipient, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []store.ProblemRecipient{}
	for _, om := range m.orgMembers {
		if !slices.Contains(orgIDs, om.OrgID) || !store.OrgAdmin(om.Role) {
			continue
		}
		if _, ok := m.liveOrgLocked(om.OrgID); !ok {
			continue
		}
		u := m.users[om.UserID]
		if u.DisabledAt != nil || !m.secrets[u.ID].verified || m.problemEmailsOff[u.ID] {
			continue
		}
		out = append(out, store.ProblemRecipient{OrgID: om.OrgID, UserID: u.ID, Email: u.Email, Language: m.languages[u.ID]})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UserID != out[j].UserID {
			return out[i].UserID.String() < out[j].UserID.String()
		}
		return out[i].OrgID.String() < out[j].OrgID.String()
	})
	return out, nil
}

func (m *Mem) ListProblemEmails(_ context.Context, userIDs []uuid.UUID) ([]store.ProblemEmail, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []store.ProblemEmail{}
	for _, e := range m.problemEmails {
		if slices.Contains(userIDs, e.UserID) {
			e.SentAt = copyTime(e.SentAt)
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.UserID != b.UserID {
			return a.UserID.String() < b.UserID.String()
		}
		return a.Kind < b.Kind || a.Kind == b.Kind && a.Subject < b.Subject
	})
	return out, nil
}

func (m *Mem) RecordProblemEmails(_ context.Context, rows []store.ProblemEmail) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range rows {
		if _, ok := m.users[e.UserID]; !ok {
			return store.ErrNotFound
		}
	}
	for _, e := range rows {
		e.SentAt = copyTime(e.SentAt)
		m.problemEmails[problemEmailKey{e.UserID, e.Kind, e.Subject}] = e
	}
	return nil
}

func (m *Mem) PruneProblemEmails(_ context.Context, before time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, e := range m.problemEmails {
		if e.TriedAt.Before(before) {
			delete(m.problemEmails, k)
		}
	}
	return nil
}
