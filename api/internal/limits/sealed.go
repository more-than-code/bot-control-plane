package limits

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/settings"
)

// sealed keeps the saved limits in the table of the server's other saved
// settings (migration 0074), sealed like them and bound to their name.
type sealed struct {
	st  store.ServerSettingStore
	box *seal.Box
}

type auditKey struct{}

// WithAudit has a Save under ctx write the row that audit makes of the changes
// in its own transaction, so that no change goes without one.
func WithAudit(ctx context.Context, audit func([]settings.Write) store.AuditRow) context.Context {
	return context.WithValue(ctx, auditKey{}, audit)
}

// SavedIn is the table as the kit's settings package reads and writes it.
func SavedIn(st store.ServerSettingStore, box *seal.Box) settings.Store { return sealed{st, box} }

var errNoSecretsKey = errors.New("limits: a value can't be saved without BOT_SECRETS_KEY")

const nonceLen = 12

// rowName is the name of a limit's row.
func rowName(key string) string { return envName(key) }

var rowNames = func() (names []string) {
	for _, s := range list(0, func(string) string { return "" }) {
		names = append(names, rowName(s.Key))
	}
	return names
}()

func (s sealed) rows(ctx context.Context) (map[string]store.SealedSetting, error) {
	all, err := s.st.ServerSettingRows(ctx, rowNames)
	if err != nil {
		return nil, err
	}
	out := make(map[string]store.SealedSetting, len(all))
	for _, r := range all {
		out[r.Name] = r
	}
	return out, nil
}

// open is a row's text. One that does not open is "", which no limit takes: the
// page then says that the saved value can't be used, and it can be removed.
func (s sealed) open(r store.SealedSetting) string {
	if s.box == nil || len(r.Sealed) <= nonceLen {
		return ""
	}
	plain, err := s.box.Open(seal.ServerSettingAAD(r.Name), r.Sealed[:nonceLen], r.Sealed[nonceLen:])
	if err != nil {
		return ""
	}
	return string(plain)
}

func (s sealed) Saved(ctx context.Context) ([]settings.Saved, error) {
	rows, err := s.rows(ctx)
	if err != nil {
		return nil, err
	}
	var out []settings.Saved
	for _, def := range list(0, func(string) string { return "" }) {
		if r, ok := rows[rowName(def.Key)]; ok {
			out = append(out, settings.Saved{Key: def.Key, Value: s.open(r), At: r.At})
		}
	}
	return out, nil
}

// Save compares by the sealed bytes, which change with every save.
func (s sealed) Save(ctx context.Context, by string, at time.Time, writes []settings.Write) error {
	who, err := uuid.Parse(by)
	if err != nil {
		return errors.New("limits: saved by nobody")
	}
	rows, err := s.rows(ctx)
	if err != nil {
		return err
	}
	swaps := make([]store.SettingSwap, 0, len(writes))
	for _, w := range writes {
		name := rowName(w.Key)
		if !slices.Contains(rowNames, name) {
			return fmt.Errorf("limits: %q is not in the list", w.Key)
		}
		row, exists := rows[name]
		if exists != (w.Old != nil) || exists && s.open(row) != *w.Old {
			return settings.ErrChanged
		}
		swap := store.SettingSwap{Name: name, Old: row.Sealed}
		if w.New != nil {
			if s.box == nil {
				return errNoSecretsKey
			}
			nonce, ciphertext, err := s.box.Seal(seal.ServerSettingAAD(name), []byte(*w.New))
			if err != nil {
				return err
			}
			swap.New = append(nonce, ciphertext...)
		}
		swaps = append(swaps, swap)
	}
	var row *store.AuditRow
	if audit, ok := ctx.Value(auditKey{}).(func([]settings.Write) store.AuditRow); ok {
		r := audit(writes)
		row = &r
	}
	err = s.st.SwapServerSettings(ctx, swaps, who, at, row)
	if errors.Is(err, store.ErrSettingChanged) {
		return settings.ErrChanged
	}
	return err
}
