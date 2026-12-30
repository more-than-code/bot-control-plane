package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
)

// Settings of the server saved in the console (api-v1 v1.118, migration 0074,
// spec docs/spec-server-keys-in-console.md).

// SealedSetting is one saved setting.
type SealedSetting struct {
	Name       string
	Sealed     []byte // the nonce and the ciphertext
	KeyVersion int
	At         time.Time
}

// Value is the sealed value.
func (s SealedSetting) Value() seal.Sealed { return seal.Joined(s.Sealed, s.KeyVersion) }

// SettingSwap is one change of SwapServerSettings: Old is the row as it was
// read, nil for none, and New the value to be, nil to delete it.
type SettingSwap struct {
	Name string
	Old  []byte
	New  *seal.Sealed
}

// ErrSettingChanged is SwapServerSettings' error when a row is not as Old says.
var ErrSettingChanged = errors.New("store: a saved setting changed in the meantime")

// ServerSettingStore keeps them sealed. It does not know which names may be
// saved: the caller checks them.
type ServerSettingStore interface {
	// ServerSettings is every saved setting, by name.
	ServerSettings(ctx context.Context) (map[string]SealedSetting, error)
	// ServerSettingRows is the saved ones of the names, with when each was saved.
	ServerSettingRows(ctx context.Context, names []string) ([]SealedSetting, error)
	// SwapServerSettings makes every change and writes the audit row, or does
	// nothing (api-v1 v1.142). When a row is not as Old says it answers
	// ErrSettingChanged. audit may be nil.
	SwapServerSettings(ctx context.Context, swaps []SettingSwap, by uuid.UUID, at time.Time, audit *AuditRow) error
	// SaveServerSettings stores all of sealed or nothing, over what was there.
	SaveServerSettings(ctx context.Context, sealed map[string]seal.Sealed, by uuid.UUID, at time.Time) error
	// ClearServerSettings deletes the named settings and says whether there
	// was one.
	ClearServerSettings(ctx context.Context, names []string) (bool, error)
	// ListServerSettingsAudit is the user's own "server_settings.save" and
	// "server_settings.clear" rows at or after since, newest first, at most limit.
	ListServerSettingsAudit(ctx context.Context, userID uuid.UUID, since time.Time, limit int) ([]AuditEntry, error)
}
