package memstore

import (
	"bytes"
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Every sealed value (api-v1 v1.144), as db/sealed_rows.go.

// sealedPlace is one row, and set writes its cells back.
type sealedPlace struct {
	store.SealedRow
	set func(store.SealedRow)
}

func cell(nonce, ciphertext []byte) store.SealedCell {
	return store.SealedCell{Nonce: nonce, Ciphertext: ciphertext}
}

// sealedPlaces is every row of a table that holds a value. The caller holds m.mu.
func (m *Mem) sealedPlaces(table store.SealedTable) []sealedPlace {
	var out []sealedPlace
	add := func(version int, set func(store.SealedRow), cells []store.SealedCell, id ...string) {
		out = append(out, sealedPlace{store.SealedRow{Table: table, ID: id, Cells: cells, KeyVersion: version}, set})
	}
	one := func(nonce, ciphertext []byte) []store.SealedCell { return []store.SealedCell{cell(nonce, ciphertext)} }
	switch table {
	case store.SealedEnvValues:
		for key, values := range m.envValues {
			project, set, _ := strings.Cut(key, "/")
			for i, v := range values {
				if v.IsSecret {
					add(v.KeyVersion, func(r store.SealedRow) {
						values[i].Nonce, values[i].Ciphertext, values[i].KeyVersion = r.Cells[0].Nonce, r.Cells[0].Ciphertext, r.KeyVersion
					}, one(v.Nonce, v.Ciphertext), project, set, v.Key)
				}
			}
		}
	case store.SealedRetiredValues:
		for i, r := range m.retired {
			add(r.value.KeyVersion, func(n store.SealedRow) {
				v := &m.retired[i].value
				v.Nonce, v.Ciphertext, v.KeyVersion = n.Cells[0].Nonce, n.Cells[0].Ciphertext, n.KeyVersion
			}, one(r.value.Nonce, r.value.Ciphertext), strconv.Itoa(r.id), r.projectID.String(), r.value.SetName, r.value.Key)
		}
	case store.SealedProjectFiles:
		for key, f := range m.projectFiles {
			if f.IsSecret {
				add(f.KeyVersion, func(r store.SealedRow) {
					f.Nonce, f.Ciphertext, f.KeyVersion = r.Cells[0].Nonce, r.Cells[0].Ciphertext, r.KeyVersion
					m.projectFiles[key] = f
				}, one(f.Nonce, f.Ciphertext), f.ProjectID.String(), f.Name)
			}
		}
	case store.SealedRegistries:
		for key, r := range m.registries {
			project, _, _ := strings.Cut(key, "/")
			cells := one(r.Nonce, r.Ciphertext)
			if len(r.Refresh.RefreshCiphertext) > 0 {
				cells = append(cells, cell(r.Refresh.RefreshNonce, r.Refresh.RefreshCiphertext))
			}
			add(r.KeyVersion, func(n store.SealedRow) {
				r.Nonce, r.Ciphertext, r.KeyVersion = n.Cells[0].Nonce, n.Cells[0].Ciphertext, n.KeyVersion
				if len(n.Cells) > 1 {
					r.Refresh.RefreshNonce, r.Refresh.RefreshCiphertext = n.Cells[1].Nonce, n.Cells[1].Ciphertext
				}
				m.registries[key] = r
			}, cells, project, r.Host)
		}
	case store.SealedHostFiles:
		for _, rows := range m.hostFilesLocked().versions {
			for i, v := range rows {
				if v.Secret {
					add(v.KeyVersion, func(r store.SealedRow) {
						rows[i].Nonce, rows[i].Ciphertext, rows[i].KeyVersion = r.Cells[0].Nonce, r.Cells[0].Ciphertext, r.KeyVersion
					}, one(v.Nonce, v.Ciphertext), v.HostID.String(), v.Name, strconv.Itoa(v.Version))
				}
			}
		}
	case store.SealedBackupStorage:
		for id, s := range m.databasesLocked().storages {
			add(s.KeyVersion, func(r store.SealedRow) {
				s.Nonce, s.Ciphertext, s.KeyVersion = r.Cells[0].Nonce, r.Cells[0].Ciphertext, r.KeyVersion
				m.databases.storages[id] = s
			}, one(s.Nonce, s.Ciphertext), s.OrgID.String(), id.String())
		}
	case store.SealedDatabases:
		for id, d := range m.databasesLocked().rows {
			add(d.KeyVersion, func(r store.SealedRow) {
				d.Nonce, d.Ciphertext, d.KeyVersion = r.Cells[0].Nonce, r.Cells[0].Ciphertext, r.KeyVersion
				m.databases.rows[id] = d
			}, one(d.Nonce, d.Ciphertext), d.ProjectID.String(), id.String())
		}
	case store.SealedSQLResults:
		for id, run := range m.databasesLocked().sqlRuns {
			if run.Result != nil {
				add(run.Result.KeyVersion, func(r store.SealedRow) {
					run.Result = &store.SealedResult{Nonce: r.Cells[0].Nonce, Ciphertext: r.Cells[0].Ciphertext, KeyVersion: r.KeyVersion, Until: run.Result.Until}
					m.databases.sqlRuns[id] = run
				}, one(run.Result.Nonce, run.Result.Ciphertext), id.String())
			}
		}
	case store.SealedOwnCommands:
		for id, c := range m.ownCommands {
			if c.Content != nil {
				add(c.Content.KeyVersion, func(r store.SealedRow) {
					c.Content = &seal.Sealed{Nonce: r.Cells[0].Nonce, Ciphertext: r.Cells[0].Ciphertext, KeyVersion: r.KeyVersion}
					m.ownCommands[id] = c
				}, one(c.Content.Nonce, c.Content.Ciphertext), id.String())
			}
		}
	case store.SealedSettings:
		for name, s := range m.serverSettings {
			v := s.Value()
			add(s.KeyVersion, func(r store.SealedRow) {
				s.Sealed, s.KeyVersion = seal.Sealed{Nonce: r.Cells[0].Nonce, Ciphertext: r.Cells[0].Ciphertext}.Join(), r.KeyVersion
				m.serverSettings[name] = s
			}, one(v.Nonce, v.Ciphertext), name)
		}
	case store.SealedPictureKeys:
		for i, p := range m.reportPictures {
			add(0, func(r store.SealedRow) { m.reportPictures[i].FileKey = string(r.Cells[0].Ciphertext) }, one(nil, []byte(p.FileKey)), p.ID.String())
		}
	case store.SealedConnection:
		if c, _ := m.connection.Connection(context.Background()); c != nil {
			add(0, func(r store.SealedRow) {
				c.SealedToken = string(r.Cells[0].Ciphertext)
				_, _ = m.connection.Connect(context.Background(), *c)
			}, one(nil, []byte(c.SealedToken)), c.ID)
		}
	}
	slices.SortFunc(out, func(a, b sealedPlace) int { return slices.Compare(a.ID, b.ID) })
	return out
}

// sealedFor reports whether every value of the row is in the new form and begins
// with prefix.
func sealedFor(r store.SealedRow, prefix []byte) bool {
	if r.Table.Text() {
		v, ok := seal.ParseText(string(r.Cells[0].Ciphertext))
		return ok && bytes.HasPrefix(v.Ciphertext, prefix)
	}
	return r.KeyVersion == seal.EnvelopeVersion && !slices.ContainsFunc(r.Cells, func(c store.SealedCell) bool { return !bytes.HasPrefix(c.Ciphertext, prefix) })
}

func (m *Mem) ListOldSealed(_ context.Context, table store.SealedTable, prefix []byte, after []string, limit int) ([]store.SealedRow, error) {
	if !slices.Contains(store.SealedTables, table) {
		return nil, store.ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []store.SealedRow
	for _, p := range m.sealedPlaces(table) {
		if len(out) < limit && (len(prefix) == 0 || !sealedFor(p.SealedRow, prefix)) && (after == nil || slices.Compare(p.ID, after) > 0) {
			out = append(out, p.SealedRow)
		}
	}
	return out, nil
}

func (m *Mem) ReplaceSealed(_ context.Context, old, next store.SealedRow) (bool, error) {
	if !slices.Contains(store.SealedTables, old.Table) || len(old.Cells) == 0 || len(old.Cells) != len(next.Cells) {
		return false, store.ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.sealedPlaces(old.Table) {
		if !slices.Equal(p.ID, old.ID) {
			continue
		}
		same := p.KeyVersion == old.KeyVersion && slices.EqualFunc(p.Cells, old.Cells, func(a, b store.SealedCell) bool {
			return bytes.Equal(a.Nonce, b.Nonce) && bytes.Equal(a.Ciphertext, b.Ciphertext)
		})
		if same {
			p.set(next)
		}
		return same, nil
	}
	return false, nil
}

func (m *Mem) CountSealed(_ context.Context, prefix []byte) (store.SealedCount, error) {
	return m.countSealed(func(r store.SealedRow) bool { return len(prefix) == 0 || !sealedFor(r, prefix) })
}

func (m *Mem) CountFirstForm(_ context.Context) (int, error) {
	n, err := m.countSealed(func(r store.SealedRow) bool { return !sealedFor(r, nil) })
	return n.Old, err
}

func (m *Mem) countSealed(old func(store.SealedRow) bool) (store.SealedCount, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out store.SealedCount
	for _, table := range store.SealedTables {
		for _, p := range m.sealedPlaces(table) {
			out.Total++
			if old(p.SealedRow) {
				out.Old++
			}
		}
	}
	return out, nil
}
