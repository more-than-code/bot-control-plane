package memstore

import (
	"bytes"
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Changes the assistant prepared (api-v1 v1.124), as db/assistant_actions.go.

func (m *Mem) dropAssistantActionsLocked(drop func(*store.AssistantAction) bool) {
	m.assistantActions = slices.DeleteFunc(m.assistantActions, drop)
}

func (m *Mem) assistantActionLocked(id uuid.UUID) *store.AssistantAction {
	i := slices.IndexFunc(m.assistantActions, func(a *store.AssistantAction) bool { return a.ID == id })
	if i < 0 {
		return nil
	}
	return m.assistantActions[i]
}

// openAssistantRequestLocked is the chat's action whose request nobody has
// answered at at.
func (m *Mem) openAssistantRequestLocked(userID, chatID uuid.UUID, at time.Time) *store.AssistantAction {
	for _, a := range slices.Backward(m.assistantActions) {
		if a.UserID == userID && a.ChatID == chatID && a.State == store.ActionOpen && a.PlanTable == store.PlanRequest && m.requestPendingLocked(a, at) {
			return a
		}
	}
	return nil
}

func (m *Mem) requestPendingLocked(a *store.AssistantAction, at time.Time) bool {
	key := hashKey(a.PlanHash)
	for _, meta := range []store.RequestMeta{
		m.setupRequests[key].RequestMeta, m.databasesLocked().requests[key].RequestMeta, m.volumeCopyRequests[key].RequestMeta,
		m.removalRequests[key].RequestMeta, m.hostApprovals[key].RequestMeta,
	} {
		if meta.UserID == a.UserID && meta.StateAt(at) == store.RequestPending {
			return true
		}
	}
	return false
}

func (m *Mem) OpenAssistantRequest(_ context.Context, userID, chatID uuid.UUID, at time.Time) (store.AssistantAction, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.openAssistantRequestLocked(userID, chatID, at)
	if a == nil {
		return store.AssistantAction{}, store.ErrNotFound
	}
	return *a, nil
}

func (m *Mem) SettleAssistantRequest(_ context.Context, id uuid.UUID, end store.AssistantActionEnd, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.assistantActionLocked(id)
	if a == nil || a.State != store.ActionOpen || a.PlanTable != store.PlanRequest {
		return store.ErrNotFound
	}
	a.State, a.Outcome, a.Detail, a.DecidedAt = end.State, end.Outcome, end.Detail, &at
	return nil
}

// undecided says whether a press of Confirm can still run the action.
func undecided(a *store.AssistantAction) bool {
	return a.State == store.ActionWaiting || a.State == store.ActionOpen && a.PlanTable == store.PlanStep
}

func (m *Mem) spendPlanLocked(a *store.AssistantAction, at time.Time) {
	key := hashKey(a.PlanHash)
	switch a.PlanTable {
	case store.PlanCatalog:
		if c, ok := m.confirmations[key]; ok && c.row.UsedAt == nil {
			c.row.UsedAt = &at
			m.confirmations[key] = c
		}
	case store.PlanCatalogWrite:
		if c, ok := m.catalogWriteConfirmations[key]; ok && c.row.UsedAt == nil {
			c.row.UsedAt = &at
			m.catalogWriteConfirmations[key] = c
		}
	case store.PlanService:
		if c, ok := m.serviceConfirmations[key]; ok && c.row.UsedAt == nil {
			c.row.UsedAt = &at
			m.serviceConfirmations[key] = c
		}
	case store.PlanEnvSet:
		if c, ok := m.envSetConfirmations[key]; ok && c.row.UsedAt == nil {
			c.row.UsedAt = &at
			m.envSetConfirmations[key] = c
		}
	case store.PlanEdge:
		if c, ok := m.edgeLocked().confirmations[key]; ok && c.UsedAt == nil {
			m.markPlanLocked(a.PlanHash, at)
		}
	}
}

func (m *Mem) PutAssistantAction(_ context.Context, a store.AssistantAction) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.assistant[assistantKey{a.UserID, a.ChatID}] == nil {
		return store.ErrNotFound
	}
	if m.assistantActionLocked(a.ID) != nil {
		return store.ErrConflict
	}
	at := a.CreatedAt
	if open := m.openAssistantRequestLocked(a.UserID, a.ChatID, at); open != nil && (a.PlanTable != store.PlanStep || !bytes.Equal(a.PlanHash, open.PlanHash)) {
		return store.ErrConflict
	}
	for _, old := range m.assistantActions {
		if old.UserID == a.UserID && old.ChatID == a.ChatID && undecided(old) {
			old.State, old.DecidedAt = store.ActionWithdrawn, &at
			m.spendPlanLocked(old, at)
		}
	}
	a.State, a.Outcome, a.Detail, a.DeployID, a.DecidedAt = store.ActionWaiting, "", "", nil, nil
	if a.PlanTable == store.PlanRequest || a.PlanTable == store.PlanStep {
		a.State = store.ActionOpen
	}
	a.Changes, a.PlanHash = slices.Clone(a.Changes), slices.Clone(a.PlanHash)
	m.assistantActions = append(m.assistantActions, &a)
	return nil
}

func (m *Mem) GetAssistantAction(_ context.Context, userID, id uuid.UUID) (store.AssistantAction, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.assistantActionLocked(id)
	if a == nil || a.UserID != userID {
		return store.AssistantAction{}, store.ErrNotFound
	}
	return *a, nil
}

func (m *Mem) ListAssistantActions(_ context.Context, userID, chatID uuid.UUID) ([]store.AssistantAction, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []store.AssistantAction
	for _, a := range m.assistantActions {
		if a.UserID == userID && a.ChatID == chatID {
			out = append(out, *a)
		}
	}
	return out, nil
}

func (m *Mem) CountAssistantActions(_ context.Context, userID uuid.UUID, since time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, a := range m.assistantActions {
		if a.UserID == userID && !a.CreatedAt.Before(since) {
			n++
		}
	}
	return n, nil
}

func (m *Mem) ClaimAssistantAction(_ context.Context, userID, id uuid.UUID, at time.Time) (store.AssistantAction, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.assistantActionLocked(id)
	if a == nil || a.UserID != userID {
		return store.AssistantAction{}, store.ErrNotFound
	}
	if !undecided(a) || !a.ExpiresAt.After(at) {
		return store.AssistantAction{}, store.ErrConflict
	}
	a.State, a.DecidedAt = store.ActionRunning, &at
	return *a, nil
}

func (m *Mem) CancelAssistantAction(_ context.Context, userID, id uuid.UUID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.assistantActionLocked(id)
	if a == nil || a.UserID != userID {
		return store.ErrNotFound
	}
	if a.State != store.ActionWaiting && a.State != store.ActionOpen {
		return store.ErrConflict
	}
	a.State, a.DecidedAt = store.ActionCancelled, &at
	m.spendPlanLocked(a, at)
	return nil
}

func (m *Mem) FollowUpAssistantAction(_ context.Context, userID, id uuid.UUID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.assistantActionLocked(id)
	if a == nil || a.UserID != userID {
		return store.ErrNotFound
	}
	if a.State != store.ActionDone && a.State != store.ActionFailed || a.FollowedUpAt != nil {
		return store.ErrConflict
	}
	a.FollowedUpAt = &at
	return nil
}

func (m *Mem) SetAssistantActionDeploy(_ context.Context, id, deployID uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.assistantActionLocked(id)
	if a == nil || a.State != store.ActionRunning {
		return store.ErrNotFound
	}
	a.DeployID = &deployID
	return nil
}

func (m *Mem) EndAssistantAction(_ context.Context, id uuid.UUID, end store.AssistantActionEnd) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.assistantActionLocked(id)
	if a == nil || a.State != store.ActionRunning {
		return store.ErrNotFound
	}
	a.State, a.Outcome, a.Detail = end.State, end.Outcome, end.Detail
	if end.State == store.ActionWaiting {
		a.DecidedAt = nil
	}
	return nil
}
