package store

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Settings of the server saved in the console (api-v1 v1.118, migration 0074,
// spec docs/spec-server-keys-in-console.md).

// ServerSettingStore keeps them sealed. It does not know which names may be
// saved: the caller checks them.
type ServerSettingStore interface {
	// ServerSettings is every saved setting's sealed value, by name.
	ServerSettings(ctx context.Context) (map[string][]byte, error)
	// SaveServerSettings stores all of sealed or nothing, over what was there.
	SaveServerSettings(ctx context.Context, sealed map[string][]byte, by uuid.UUID, at time.Time) error
	// ClearServerSettings deletes the named settings and says whether there
	// was one.
	ClearServerSettings(ctx context.Context, names []string) (bool, error)
	// ListServerSettingsAudit is the user's own "server_settings.save" and
	// "server_settings.clear" rows at or after since, newest first, at most limit.
	ListServerSettingsAudit(ctx context.Context, userID uuid.UUID, since time.Time, limit int) ([]AuditEntry, error)
}
