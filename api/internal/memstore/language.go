package memstore

import (
	"context"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// The language of the emails to a person (api-v1 v1.106), as db/language.go.

func (m *Mem) UserLanguage(_ context.Context, userID uuid.UUID) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.users[userID]; !ok {
		return "", store.ErrNotFound
	}
	return m.languages[userID], nil
}

func (m *Mem) SetUserLanguage(_ context.Context, userID uuid.UUID, language string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.users[userID]; !ok {
		return store.ErrNotFound
	}
	m.languages[userID] = language
	return nil
}
