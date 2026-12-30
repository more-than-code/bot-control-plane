package api

import (
	"bytes"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/kms"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	kitseal "github.com/more-than-code/product-kit/server/seal"
)

// The change of every saved value to the keys in use (docs/spec-keys-in-kms.md,
// "Changing over"). Each value is opened, sealed again, opened again, compared,
// and replaced only if it has not changed since it was read. It can stop and go
// on at any time: what is left is what the database counts as old.

const (
	convertBatch = 50
	convertEvery = time.Hour       // for what a request saved while a key was confirmed
	convertRetry = 1 * time.Minute // while AWS or the database does not answer
)

// convertSoon starts a round now.
func (l *Locks) convertSoon() {
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// RunLocks tells the owner about a new recovery key and converts what is saved,
// until ctx ends.
func (s *Server) RunLocks(ctx context.Context) {
	if s.Locks == nil {
		return
	}
	for {
		wait := convertEvery
		if err := s.tellNewRecoveryKey(ctx); err != nil {
			s.logger().Error("the email about a new recovery key was not prepared", "sqlstate", dbErrCode(err))
			wait = convertRetry
		}
		if err := s.convertSealed(ctx); err != nil && ctx.Err() == nil {
			s.logger().Warn("the change of saved values to the new keys stopped; it goes on by itself", "reason", keysDown(err), "sqlstate", dbErrCode(err))
			wait = convertRetry
		}
		select {
		case <-ctx.Done():
			return
		case <-s.Locks.wake:
		case <-time.After(wait):
		}
	}
}

// convertSealed is one round over every table. Its error is of AWS or the
// database; a value that does not open, or that the database refuses, is counted
// and left as it is. It does nothing while the recovery key in use is not the one
// in the host's file: no value is ever moved back to an earlier key.
func (s *Server) convertSealed(ctx context.Context) error {
	l := s.Locks
	mark := l.Secrets.Mark()
	if mark == nil || l.newKey() != "" {
		return nil
	}
	if err := l.forgetConverted(ctx); err != nil {
		return err
	}
	done, failed := 0, 0
	for _, table := range store.SealedTables {
		var after []string
		for {
			rows, err := l.Store.ListOldSealed(ctx, table, mark, after, convertBatch)
			if err != nil {
				return err
			}
			for _, row := range rows {
				ok, err := s.convertRow(ctx, row)
				switch {
				case ctx.Err() != nil:
					return ctx.Err()
				case err == nil && ok:
					done++
				case err != nil && (notOpened(err) && !kms.Down(err) || refusedRow(err)):
					failed++
					l.logStuck(row, err)
				case err != nil:
					return err
				}
			}
			if len(rows) < convertBatch {
				break
			}
			after = rows[len(rows)-1].ID
		}
	}
	if done > 0 {
		s.logger().Info("saved values were locked with the new keys", "count", done, "not_opened", failed)
	}
	return l.markConverted(ctx)
}

// refusedRow reports whether err is the database's no to one row, and not a sign
// that it is down, busy or being changed.
func refusedRow(err error) bool {
	code := dbErrCode(err)
	return len(code) == 5 && !slices.Contains([]string{"08", "25", "40", "53", "55", "57", "58", "XX"}, code[:2])
}

// logStuck names a value that can't be converted, once in this process.
func (l *Locks) logStuck(row store.SealedRow, err error) {
	id := string(row.Table) + "/" + strings.Join(row.ID, "/")
	if !l.stuck[id] {
		l.stuck[id] = true
		l.Log.Error("a saved value could not be changed to the new keys and stays as it is", "sqlstate", dbErrCode(err), "table", string(row.Table), "id", strings.Join(row.ID, "/"))
	}
}

// forgetConverted deletes that time when a value is under the old keys again, so
// that the next one counts the backups made since.
func (l *Locks) forgetConverted(ctx context.Context) error {
	rows, err := l.Store.ServerSettings(ctx)
	if err != nil {
		return err
	}
	row, ok := rows[lockConverted]
	if !ok {
		return nil
	}
	left, err := l.Store.CountFirstForm(ctx)
	if err != nil || left == 0 {
		return err
	}
	return l.Store.SwapServerSettings(ctx, []store.SettingSwap{{Name: lockConverted, Old: row.Sealed}}, uuid.Nil, l.Now(), nil)
}

// markConverted keeps when the last value left the old keys, once.
func (l *Locks) markConverted(ctx context.Context) error {
	rows, err := l.Store.ServerSettingRows(ctx, []string{lockConverted})
	if err != nil || len(rows) > 0 {
		return err
	}
	left, err := l.Store.CountFirstForm(ctx)
	if err != nil || left > 0 {
		return err
	}
	v, err := l.Secrets.Seal(ctx, seal.ServerSettingAAD(lockConverted), []byte("converted"))
	if err != nil {
		return err
	}
	err = l.Store.SwapServerSettings(ctx, []store.SettingSwap{{Name: lockConverted, New: &v}}, uuid.Nil, l.Now(), nil)
	if err == nil {
		l.Log.Info("no saved value is under the old keys any more")
	}
	return err
}

// convertRow is one row. false without an error: the row changed meanwhile.
func (s *Server) convertRow(ctx context.Context, row store.SealedRow) (bool, error) {
	if row.Table == store.SealedRegistries {
		// A refresh of the login must find the row as it read it, or the new token
		// is lost.
		project, err := uuid.Parse(row.ID[0])
		if err != nil {
			return false, err
		}
		st, unlock, err := s.refresh.lock(ctx, registrySubject(project, row.ID[1]), s.now)
		if err != nil {
			return false, err
		}
		defer unlock()
		if st.pending != nil || st.rejectedNonce != nil {
			return false, nil
		}
	}
	next, err := s.Locks.relocked(ctx, row)
	if err != nil {
		return false, err
	}
	return s.Locks.Store.ReplaceSealed(ctx, row, next)
}

// relocked is row with its values sealed again, each checked by opening it.
func (l *Locks) relocked(ctx context.Context, row store.SealedRow) (store.SealedRow, error) {
	next := row
	next.Cells, next.KeyVersion = nil, seal.EnvelopeVersion
	for i, ref := range sealedRefs(row) {
		plain, err := l.openCell(ctx, row, i, ref)
		if err != nil {
			return next, err
		}
		v, err := l.Secrets.Seal(ctx, ref, plain)
		if err != nil {
			return next, err
		}
		again, err := l.Secrets.Open(ctx, ref, v)
		if err != nil {
			return next, err
		}
		if !bytes.Equal(plain, again) {
			return next, errDecrypt
		}
		if row.Table == store.SealedPictureKeys {
			next.Cells = append(next.Cells, store.SealedCell{Ciphertext: []byte(v.Text())})
			next.KeyVersion = 0
			continue
		}
		next.Cells = append(next.Cells, store.SealedCell{Nonce: v.Nonce, Ciphertext: v.Ciphertext})
	}
	return next, nil
}

func (l *Locks) openCell(ctx context.Context, row store.SealedRow, i int, ref seal.Ref) ([]byte, error) {
	if row.Table == store.SealedPictureKeys {
		id, err := uuid.Parse(row.ID[0])
		if err != nil {
			return nil, err
		}
		key, err := openPictureKey(ctx, l.box, l.Secrets, id, string(row.Cells[i].Ciphertext))
		return []byte(key), err
	}
	return l.Secrets.Open(ctx, ref, seal.Sealed{Nonce: row.Cells[i].Nonce, Ciphertext: row.Cells[i].Ciphertext, KeyVersion: row.KeyVersion})
}

// sealedRefs is the record of each of the row's cells.
func sealedRefs(row store.SealedRow) []seal.Ref {
	id := row.ID
	switch row.Table {
	case store.SealedEnvValues:
		return []seal.Ref{seal.EnvAAD(id[0], id[1], id[2])}
	case store.SealedRetiredValues:
		return []seal.Ref{seal.EnvAAD(id[1], id[2], id[3])}
	case store.SealedProjectFiles:
		return []seal.Ref{seal.FileAAD(id[0], id[1])}
	case store.SealedRegistries:
		return []seal.Ref{seal.RegistryAAD(id[0], id[1]), seal.RegistryRefreshAAD(id[0], id[1])}[:len(row.Cells)]
	case store.SealedHostFiles:
		version, _ := strconv.Atoi(id[2])
		return []seal.Ref{seal.HostFileAAD(id[0], id[1], version)}
	case store.SealedBackupStorage:
		return []seal.Ref{seal.BackupStorageAAD(id[0], id[1])}
	case store.SealedDatabases:
		return []seal.Ref{seal.DatabaseKeyAAD(id[0], id[1])}
	case store.SealedSQLResults:
		return []seal.Ref{seal.SQLResultAAD(id[0])}
	case store.SealedSettings:
		return []seal.Ref{seal.ServerSettingAAD(id[0])}
	case store.SealedPictureKeys:
		return []seal.Ref{seal.PictureKeyAAD(id[0])}
	}
	return nil
}

// sealPictureKey seals the key of a report picture: in the new form when the
// server writes it, and with the seal key before that.
func sealPictureKey(ctx context.Context, box *kitseal.Box, k *seal.Keeper, id uuid.UUID, key string) (string, error) {
	if k.OldFormAllowed() {
		return box.Seal(key, keyBinding(id)), nil
	}
	v, err := k.Seal(ctx, seal.PictureKeyAAD(id.String()), []byte(key))
	if err != nil {
		return "", err
	}
	return v.Text(), nil
}

func openPictureKey(ctx context.Context, box *kitseal.Box, k *seal.Keeper, id uuid.UUID, text string) (string, error) {
	if v, ok := seal.ParseText(text); ok {
		plain, err := k.Open(ctx, seal.PictureKeyAAD(id.String()), v)
		return string(plain), err
	}
	if box == nil {
		return "", errSecretsKey
	}
	key, err := box.Open(text, keyBinding(id))
	if err != nil {
		return "", errDecrypt
	}
	return key, nil
}
