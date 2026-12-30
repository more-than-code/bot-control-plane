package limits

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/kms"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/settings"
)

// sealed keeps the saved limits in the table of the server's other saved
// settings (migration 0074), sealed like them and bound to their name.
type sealed struct {
	st  store.ServerSettingStore
	box *seal.Keeper
	// opened is every value once opened, by its sealed bytes: a limit is no
	// secret, and its page must work while AWS does not answer.
	opened *sync.Map
}

type auditKey struct{}

// WithAudit has a Save under ctx write the row that audit makes of the changes
// in its own transaction, so that no change goes without one.
func WithAudit(ctx context.Context, audit func([]settings.Write) store.AuditRow) context.Context {
	return context.WithValue(ctx, auditKey{}, audit)
}

// SavedIn is the table as the kit's settings package reads and writes it.
func SavedIn(st store.ServerSettingStore, box *seal.Keeper) settings.Store {
	return sealed{st, box, &sync.Map{}}
}

var errNoSecretsKey = errors.New("limits: a value can't be saved without BOT_SECRETS_KEY")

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
// When AWS is the reason, it is an error instead: nothing is wrong with the value.
func (s sealed) open(ctx context.Context, r store.SealedSetting) (string, error) {
	id := r.Name + "|" + string(r.Sealed)
	if v, ok := s.opened.Load(id); ok {
		return v.(string), nil
	}
	plain, err := s.box.Open(ctx, seal.ServerSettingAAD(r.Name), seal.Joined(r.Sealed, seal.KeyVersion))
	if kms.Down(err) {
		return "", err
	}
	if err != nil {
		return "", nil
	}
	s.opened.Store(id, string(plain))
	return string(plain), nil
}

func (s sealed) Saved(ctx context.Context) ([]settings.Saved, error) {
	rows, err := s.rows(ctx)
	if err != nil {
		return nil, err
	}
	var out []settings.Saved
	for _, def := range list(0, func(string) string { return "" }) {
		if r, ok := rows[rowName(def.Key)]; ok {
			value, err := s.open(ctx, r)
			if err != nil {
				return nil, err
			}
			out = append(out, settings.Saved{Key: def.Key, Value: value, At: r.At})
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
		if exists != (w.Old != nil) {
			return settings.ErrChanged
		}
		if exists {
			value, err := s.open(ctx, row)
			if err != nil {
				return err
			}
			if value != *w.Old {
				return settings.ErrChanged
			}
		}
		swap := store.SettingSwap{Name: name, Old: row.Sealed}
		if w.New != nil {
			if s.box == nil {
				return errNoSecretsKey
			}
			v, err := s.box.Seal(ctx, seal.ServerSettingAAD(name), []byte(*w.New))
			if err != nil {
				return err
			}
			swap.New = v.Join()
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
