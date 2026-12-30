package api

import (
	"context"
	"errors"
	"strings"
	"time"

	"filippo.io/age"
	"github.com/google/uuid"

	"github.com/more-than-code/bot-control-plane/api/internal/kms"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	kitseal "github.com/more-than-code/product-kit/server/seal"
)

// What the commands on the host do with the saved values
// (docs/spec-keys-in-kms.md): lock-settings, relock and check-secrets. No route
// leads here.

// HostLockStore is what they need of the database.
type HostLockStore interface{ lockStore }

// ConfirmedRecoveryKey is the recovery key that the server's owner confirmed, or
// "" for none.
func ConfirmedRecoveryKey(ctx context.Context, st HostLockStore, from sealedOpener) (string, error) {
	rows, err := st.ServerSettingRows(ctx, []string{lockRecoveryKey})
	if err != nil || len(rows) == 0 {
		return "", err
	}
	plain, err := from.Open(ctx, seal.ServerSettingAAD(lockRecoveryKey), rows[0].Value())
	return string(plain), err
}

// RecoveryOpener opens values with the recovery key alone, and those in the old
// form with Old, which may be nil.
type RecoveryOpener struct {
	Key age.Identity
	Old *seal.Keeper
}

func (o RecoveryOpener) Open(ctx context.Context, ref seal.Ref, v seal.Sealed) ([]byte, error) {
	if v.KeyVersion == seal.EnvelopeVersion {
		return seal.OpenWithRecovery(o.Key, ref, v)
	}
	return o.Old.Open(ctx, ref, v)
}

// eachSealed calls do for every row whose values do not begin with prefix.
func eachSealed(ctx context.Context, st HostLockStore, prefix []byte, do func(store.SealedRow) error) error {
	for _, table := range store.SealedTables {
		var after []string
		for {
			rows, err := st.ListOldSealed(ctx, table, prefix, after, convertBatch)
			if err != nil {
				return err
			}
			for _, row := range rows {
				if err := do(row); err != nil {
					return err
				}
			}
			if len(rows) < convertBatch {
				break
			}
			after = rows[len(rows)-1].ID
		}
	}
	return nil
}

func sealedName(row store.SealedRow) string {
	return string(row.Table) + "/" + strings.Join(row.ID, "/")
}

func firstForm(row store.SealedRow) bool {
	if row.Table.Text() {
		return !strings.HasPrefix(string(row.Cells[0].Ciphertext), seal.TextPrefix)
	}
	return row.KeyVersion != seal.EnvelopeVersion
}

// Relocked is what RelockSaved did.
type Relocked struct {
	Done int
	// Closed are the values that did not open, and Changed those that somebody
	// else changed meanwhile. Both are as they were.
	Closed, Changed []string
	// SealKey: the connection to Defect Drainer is on the seal key and was left
	// there.
	SealKey bool
}

// Whole reports whether every value is on the new keys.
func (r Relocked) Whole() bool { return len(r.Closed) == 0 && len(r.Changed) == 0 }

// ErrOtherRecovery: the key is not the one that the server's owner confirmed.
var ErrOtherRecovery = errors.New("this is not the recovery key in use")

// RelockSaved seals every saved value again with to, after the KMS key it was
// locked with is lost, or to go on without AWS. It opens them with the recovery
// key. It can be run again after an error.
func RelockSaved(ctx context.Context, st HostLockStore, key *age.X25519Identity, box *kitseal.Box, to *seal.Keeper) (Relocked, error) {
	var out Relocked
	from := RecoveryOpener{Key: key, Old: to}
	confirmed, err := ConfirmedRecoveryKey(ctx, st, from)
	if err != nil && (!notOpened(err) || kms.Down(err)) {
		return out, err
	}
	if err != nil || confirmed != key.Recipient().String() {
		return out, ErrOtherRecovery
	}
	r := resealer{box: box, from: from, to: to}
	leave := to.Mark() == nil
	err = eachSealed(ctx, st, append([]byte{}, to.Mark()...), func(row store.SealedRow) error {
		if row.Table == store.SealedConnection && firstForm(row) {
			// On the seal key, where only Product Kit opens it. The API moves it when
			// it starts with an AWS key.
			out.SealKey = true
			return nil
		}
		if leave && firstForm(row) {
			// Moved by an earlier run, or never locked with AWS: only looked at.
			for i, ref := range sealedRefs(row) {
				if _, err := openCell(ctx, box, to, row, i, ref); err != nil {
					out.Closed = append(out.Closed, sealedName(row))
					break
				}
			}
			return nil
		}
		next, err := r.row(ctx, row)
		if err != nil {
			if !notOpened(err) || kms.Down(err) {
				return err
			}
			out.Closed = append(out.Closed, sealedName(row))
			return nil
		}
		ok, err := st.ReplaceSealed(ctx, row, next)
		if err != nil {
			return err
		}
		if !ok {
			out.Changed = append(out.Changed, sealedName(row))
			return nil
		}
		out.Done++
		return nil
	})
	return out, err
}

// ForgetLocks deletes the server's own rows about its keys: a server without AWS
// has none.
func ForgetLocks(ctx context.Context, st HostLockStore, at time.Time) error {
	rows, err := st.ServerSettings(ctx)
	if err != nil {
		return err
	}
	var swaps []store.SettingSwap
	for name := range rows {
		if strings.HasPrefix(name, lockPrefix) {
			swaps = append(swaps, store.SettingSwap{Name: name, Old: rows[name].Sealed})
		}
	}
	if len(swaps) == 0 {
		return nil
	}
	return st.SwapServerSettings(ctx, swaps, uuid.Nil, at, nil)
}

// RecoveryCheck is what a recovery key opens.
type RecoveryCheck struct {
	Opened map[store.SealedTable]int
	Closed []string
	// Old is how many values are still under the old keys, which no recovery key
	// opens.
	Old int
}

// CheckRecovery opens every saved value with the recovery key alone and changes
// nothing.
func CheckRecovery(ctx context.Context, st HostLockStore, key age.Identity) (RecoveryCheck, error) {
	out := RecoveryCheck{Opened: map[store.SealedTable]int{}}
	from := RecoveryOpener{Key: key}
	err := eachSealed(ctx, st, []byte{}, func(row store.SealedRow) error {
		if firstForm(row) {
			return nil
		}
		for i, ref := range sealedRefs(row) {
			plain, err := openCell(ctx, nil, from, row, i, ref)
			clear(plain)
			if err != nil {
				out.Closed = append(out.Closed, sealedName(row))
				return nil
			}
		}
		out.Opened[row.Table]++
		return nil
	})
	if err != nil {
		return out, err
	}
	out.Old, err = st.CountFirstForm(ctx)
	return out, err
}
