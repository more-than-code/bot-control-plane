package memstore

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/turns"
	"github.com/more-than-code/product-kit/server/usage"
)

// Chats with the support agent (api-v1 v1.116), as db/assistant.go.

type assistantKey struct{ user, chat uuid.UUID }

type assistantRec struct {
	store.AssistantChat
	messages []store.AssistantMessage
}

func (m *Mem) EmailConfirmed(_ context.Context, userID uuid.UUID) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.secrets[userID].verified, nil
}

// SetEmailConfirmed sets what EmailConfirmed answers, for tests.
func (m *Mem) SetEmailConfirmed(userID uuid.UUID, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sec := m.secrets[userID]
	sec.verified = ok
	m.secrets[userID] = sec
}

func (m *Mem) StartAssistantChat(_ context.Context, userID, chatID uuid.UUID, title string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := assistantKey{userID, chatID}
	if m.assistant == nil {
		m.assistant = map[assistantKey]*assistantRec{}
	}
	if m.assistant[key] == nil {
		m.assistant[key] = &assistantRec{AssistantChat: store.AssistantChat{ID: chatID, Title: title, CreatedAt: at, UpdatedAt: at}}
	}
	return nil
}

func (m *Mem) ListAssistantChats(_ context.Context, userID uuid.UUID, limit int) ([]store.AssistantChat, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []store.AssistantChat
	for key, rec := range m.assistant {
		if key.user == userID && len(rec.messages) > 0 {
			out = append(out, rec.AssistantChat)
		}
	}
	slices.SortFunc(out, func(a, b store.AssistantChat) int {
		return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), cmp.Compare(a.ID.String(), b.ID.String()))
	})
	return out[:min(limit, len(out))], nil
}

func (m *Mem) GetAssistantChat(_ context.Context, userID, chatID uuid.UUID, limit int) (store.AssistantChat, []store.AssistantMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec := m.assistant[assistantKey{userID, chatID}]
	if rec == nil {
		return store.AssistantChat{}, nil, store.ErrNotFound
	}
	return rec.AssistantChat, slices.Clone(rec.messages[max(0, len(rec.messages)-limit):]), nil
}

func (m *Mem) SaveAssistantTurn(_ context.Context, userID, chatID, replaces uuid.UUID, messages []store.AssistantMessage) error {
	if len(messages) == 0 {
		return store.ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	rec := m.assistant[assistantKey{userID, chatID}]
	if rec == nil {
		return store.ErrNotFound
	}
	if replaces != uuid.Nil {
		rec.messages = slices.DeleteFunc(rec.messages, func(msg store.AssistantMessage) bool { return msg.TurnID == replaces })
	}
	rec.messages = append(rec.messages, messages...)
	rec.UpdatedAt = messages[len(messages)-1].CreatedAt
	return nil
}

func (m *Mem) DeleteAssistantChat(_ context.Context, userID, chatID uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := assistantKey{userID, chatID}
	if m.assistant[key] == nil {
		return store.ErrNotFound
	}
	delete(m.assistant, key)
	m.dropAssistantActionsLocked(func(a *store.AssistantAction) bool { return a.UserID == userID && a.ChatID == chatID })
	return nil
}

// PruneAssistant leaves the kit's in-memory stops and usage rows alone.
func (m *Mem) PruneAssistant(_ context.Context, messages, _, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, rec := range m.assistant {
		rec.messages = slices.DeleteFunc(rec.messages, func(msg store.AssistantMessage) bool { return msg.CreatedAt.Before(messages) })
		if len(rec.messages) == 0 && rec.UpdatedAt.Before(messages) {
			delete(m.assistant, key)
		}
	}
	m.dropAssistantActionsLocked(func(a *store.AssistantAction) bool {
		return a.CreatedAt.Before(messages) || m.assistant[assistantKey{a.UserID, a.ChatID}] == nil
	})
	return nil
}

func (m *Mem) AssistantStops() turns.Store { return m.assistantStops }

func (m *Mem) AIUsage() usage.Store { return &m.aiUsage }
