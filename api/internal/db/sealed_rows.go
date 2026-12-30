package db

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Every sealed value of the database (api-v1 v1.144, migration 0086).

// sealedTable says where a table's sealed values are. All of it is fixed text.
type sealedTable struct {
	name  store.SealedTable
	id    []string // the columns of SealedRow.ID, with their types
	cells [][2]string
	// version is the column of the key version.
	version string
	// joined: the first cell is one column, the nonce in front.
	joined bool
}

var sealedTables = func() map[store.SealedTable]sealedTable {
	pair := [][2]string{{"nonce", "ciphertext"}}
	file := [][2]string{{"nonce", "content_cipher"}}
	out := map[store.SealedTable]sealedTable{}
	for _, t := range []sealedTable{
		{name: store.SealedEnvValues, id: []string{"project_id uuid", "set_name text", "key text"}, cells: pair},
		{name: store.SealedRetiredValues, id: []string{"id bigint", "project_id uuid", "set_name text", "key text"}, cells: pair},
		{name: store.SealedProjectFiles, id: []string{"project_id uuid", "name text"}, cells: file},
		{name: store.SealedRegistries, id: []string{"project_id uuid", "host text"}, cells: [][2]string{{"nonce", "ciphertext"}, {"refresh_nonce", "refresh_ciphertext"}}},
		{name: store.SealedHostFiles, id: []string{"host_id uuid", "name text", "version integer"}, cells: file},
		{name: store.SealedBackupStorage, id: []string{"org_id uuid", "id uuid"}, cells: pair},
		{name: store.SealedDatabases, id: []string{"project_id uuid", "id uuid"}, cells: pair},
		{name: store.SealedSQLResults, id: []string{"id uuid"}, cells: [][2]string{{"result_nonce", "result_ciphertext"}}, version: "result_key_version"},
		{name: store.SealedSettings, id: []string{"name text"}, cells: [][2]string{{"", "sealed"}}, joined: true},
		{name: store.SealedPictureKeys, id: []string{"id uuid"}, cells: [][2]string{{"", "file_key"}}, version: "0"},
	} {
		if t.version == "" {
			t.version = "key_version"
		}
		out[t.name] = t
	}
	return out
}()

func (t sealedTable) pictures() bool { return t.name == store.SealedPictureKeys }

func (t sealedTable) idText() string {
	cols := make([]string, len(t.id))
	for i, col := range t.id {
		cols[i] = strings.Fields(col)[0] + "::text"
	}
	return "ARRAY[" + strings.Join(cols, ", ") + "]"
}

// current is true for a row that is sealed for the keys whose mark is $1. It is
// never NULL for a row with a value.
func (t sealedTable) current() string {
	if t.pictures() {
		// The nonce, 12 bytes, is in front. CASE, so that decode sees only base64:
		// anything else is an error for the whole query.
		const digits = (12 + seal.PrefixLen + 2) / 3 * 4
		return fmt.Sprintf("(CASE WHEN file_key ~ '^%[1]s[A-Za-z0-9+/]{%[2]d}' THEN substring(decode(substr(file_key, %[3]d, %[2]d), 'base64') FROM 13 FOR %[4]d) = $1::bytea ELSE false END)",
			seal.TextPrefix, digits, len(seal.TextPrefix)+1, seal.PrefixLen)
	}
	from := 1
	if t.joined {
		from = 13
	}
	parts := []string{fmt.Sprintf("%s = %d", t.version, seal.EnvelopeVersion)}
	for i, c := range t.cells {
		same := fmt.Sprintf("substring(%s FROM %d FOR %d) = $1::bytea", c[1], from, seal.PrefixLen)
		if i > 0 {
			same = "(" + c[1] + " IS NULL OR " + same + ")"
		}
		parts = append(parts, same)
	}
	return "(" + strings.Join(parts, " AND ") + ")"
}

func (d *DB) ListOldSealed(ctx context.Context, table store.SealedTable, prefix []byte, after []string, limit int) ([]store.SealedRow, error) {
	t, ok := sealedTables[table]
	if !ok {
		return nil, store.ErrInvalid
	}
	var cols []string
	for _, c := range t.cells {
		if c[0] == "" {
			cols = append(cols, "NULL::bytea")
		} else {
			cols = append(cols, c[0])
		}
		if t.pictures() {
			cols = append(cols, "convert_to(file_key, 'UTF8')")
		} else {
			cols = append(cols, c[1])
		}
	}
	rows, err := d.pool.Query(ctx, fmt.Sprintf(`
SELECT %[1]s, %[2]s, %[3]s FROM app.%[4]s
WHERE %[5]s IS NOT NULL AND NOT %[6]s AND ($2::text[] IS NULL OR %[1]s > $2::text[])
ORDER BY 1 LIMIT $3`, t.idText(), t.version, strings.Join(cols, ", "), t.name, t.cells[0][1], t.current()), prefix, after, limit)
	if err != nil {
		return nil, mapErr(err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.SealedRow, error) {
		row := store.SealedRow{Table: table}
		cells := make([]store.SealedCell, len(t.cells))
		to := []any{&row.ID, &row.KeyVersion}
		for i := range cells {
			to = append(to, &cells[i].Nonce, &cells[i].Ciphertext)
		}
		if err := r.Scan(to...); err != nil {
			return row, err
		}
		if t.joined {
			v := seal.Joined(cells[0].Ciphertext, row.KeyVersion)
			cells[0] = store.SealedCell{Nonce: v.Nonce, Ciphertext: v.Ciphertext}
		}
		if len(cells) > 1 && cells[1].Ciphertext == nil {
			cells = cells[:1]
		}
		row.Cells = cells
		return row, nil
	})
	return out, mapErr(err)
}

func (d *DB) ReplaceSealed(ctx context.Context, old, next store.SealedRow) (bool, error) {
	t, ok := sealedTables[old.Table]
	if !ok || len(old.ID) != len(t.id) || len(old.Cells) != len(next.Cells) || len(old.Cells) == 0 || len(old.Cells) > len(t.cells) {
		return false, store.ErrInvalid
	}
	var set, where []string
	var args []any
	arg := func(v any) string { args = append(args, v); return fmt.Sprintf("$%d", len(args)) }
	for i, col := range t.id {
		f := strings.Fields(col)
		where = append(where, fmt.Sprintf("%s = %s::text::%s", f[0], arg(old.ID[i]), f[1]))
	}
	cell := func(c store.SealedCell) any {
		if t.joined {
			return seal.Sealed{Nonce: c.Nonce, Ciphertext: c.Ciphertext}.Join()
		}
		if t.pictures() {
			return string(c.Ciphertext)
		}
		return c.Ciphertext
	}
	for i := range old.Cells {
		c := t.cells[i]
		set = append(set, c[1]+" = "+arg(cell(next.Cells[i])))
		where = append(where, c[1]+" = "+arg(cell(old.Cells[i])))
		if c[0] != "" {
			set = append(set, c[0]+" = "+arg(next.Cells[i].Nonce))
			where = append(where, c[0]+" = "+arg(old.Cells[i].Nonce))
		}
	}
	// A cell that is there now and was not when the row was read.
	for _, c := range t.cells[len(old.Cells):] {
		where = append(where, c[1]+" IS NULL")
	}
	if !t.pictures() {
		set = append(set, t.version+" = "+arg(next.KeyVersion))
		where = append(where, t.version+" = "+arg(old.KeyVersion))
	}
	done := false
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		// For the trigger env_values_retire: the value stays the same.
		if _, err := tx.Exec(ctx, `SELECT set_config('deploybot.reseal', 'on', true)`); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, "UPDATE app."+string(t.name)+" SET "+strings.Join(set, ", ")+" WHERE "+strings.Join(where, " AND "), args...)
		done = err == nil && tag.RowsAffected() == 1
		return err
	})
	return done && err == nil, mapErr(err)
}

func (d *DB) CountSealed(ctx context.Context, prefix []byte) (store.SealedCount, error) {
	var parts []string
	for _, name := range store.SealedTables {
		t := sealedTables[name]
		parts = append(parts, fmt.Sprintf("SELECT count(*) FILTER (WHERE NOT %s) AS old, count(*) AS total FROM app.%s WHERE %s IS NOT NULL", t.current(), t.name, t.cells[0][1]))
	}
	parts = append(parts, `SELECT count(*), count(*) FROM app.feedback_connection WHERE sealed_token IS NOT NULL`)
	var out store.SealedCount
	err := d.pool.QueryRow(ctx, "SELECT sum(old)::integer, sum(total)::integer FROM ("+strings.Join(parts, " UNION ALL ")+") AS t", prefix).Scan(&out.Old, &out.Total)
	return out, mapErr(err)
}

func (d *DB) CountFirstForm(ctx context.Context) (int, error) {
	var parts []string
	for _, name := range store.SealedTables {
		t := sealedTables[name]
		first := fmt.Sprintf("%s < %d", t.version, seal.EnvelopeVersion)
		if t.pictures() {
			first = "NOT starts_with(file_key, '" + seal.TextPrefix + "')"
		}
		parts = append(parts, fmt.Sprintf("SELECT count(*) AS n FROM app.%s WHERE %s IS NOT NULL AND %s", t.name, t.cells[0][1], first))
	}
	parts = append(parts, `SELECT count(*) FROM app.feedback_connection WHERE sealed_token IS NOT NULL`)
	var n int
	err := d.pool.QueryRow(ctx, "SELECT sum(n)::integer FROM ("+strings.Join(parts, " UNION ALL ")+") AS t").Scan(&n)
	return n, mapErr(err)
}
