package store

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// The Users page (api-v1 v1.98, migration 0059, spec docs/spec-users-page.md).

// ListedUser is one account on the Users page.
type ListedUser struct {
	ID       uuid.UUID
	Email    string
	Name     string
	JoinedAt time.Time
	// LastUsedAt is the newest use of a session that is still valid, or nil.
	LastUsedAt *time.Time
	Owner      bool
	Verified   bool
	Blocked    bool
}

// UserListStore is implemented by both stores. The owner is set only by hand
// in SQL, so no method writes it.
type UserListStore interface {
	// IsServerOwner says whether the account owns this server. It is false
	// for an account that does not exist.
	IsServerOwner(ctx context.Context, userID uuid.UUID) (bool, error)
	// ListUsers is the newest accounts, at most limit, and how many there are
	// in all. now decides which sessions are still valid.
	ListUsers(ctx context.Context, now time.Time, limit int) ([]ListedUser, int, error)
}
