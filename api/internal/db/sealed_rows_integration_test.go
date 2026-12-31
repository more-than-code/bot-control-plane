package db

import (
	"bytes"
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
	"github.com/more-than-code/product-kit/server/oauth/connect"
)

// Every sealed value of the database (api-v1 v1.144, migration 0086).

const (
	sealedMigration     = "0086_sealed_envelopes.sql"
	sealedMigrationDown = "0086_sealed_envelopes.down.sql"
)

// dropSealedSchema runs the 0086 down script on conn (already deploybot_owner)
// and forgets 0086, so Migrate applies it again. Tests that take down an older
// migration with a sealed column call it first. The down script refuses values
// of the new form, so those that other tests left go first.
func dropSealedSchema(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	var applied bool
	if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM app.schema_migrations WHERE name = $1)`, sealedMigration).Scan(&applied); err != nil {
		t.Fatal(err)
	}
	if !applied {
		return
	}
	down, err := migrations.FS.ReadFile(sealedMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{clearNewForm, string(down), `DELETE FROM app.schema_migrations WHERE name = '` + sealedMigration + `'`} {
		if _, err := conn.PgConn().Exec(ctx, sql).ReadAll(); err != nil {
			t.Fatalf("0086 down: %v", err)
		}
	}
}

// clearNewForm deletes env values first: their trigger keeps them as replaced.
const clearNewForm = `
DELETE FROM app.env_values WHERE key_version > 1;
DELETE FROM app.env_retired_values WHERE key_version > 1;
DELETE FROM app.project_files WHERE key_version > 1;
DELETE FROM app.registries WHERE key_version > 1;
DELETE FROM app.host_file_versions WHERE key_version > 1;
DELETE FROM app.sql_runs WHERE result_key_version > 1;
DELETE FROM app.project_databases WHERE key_version > 1;
DELETE FROM app.backup_storage WHERE key_version > 1;
DELETE FROM app.server_settings WHERE key_version > 1;
DELETE FROM app.report_pictures WHERE file_key LIKE 'locked:%';
UPDATE app.feedback_connection SET id = NULL, client_id = NULL, sealed_token = NULL, fields = NULL, connected_at = NULL, ended = false
WHERE sealed_token LIKE 'locked:%'`

// TestSealedMigration runs 0086 up, down and up again on a test database.
func TestSealedMigration(t *testing.T) {
	ctx, d, _ := reportStores(t)
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	t.Cleanup(func() {
		if err := Migrate(context.Background(), url); err != nil {
			t.Errorf("restore 0086: %v", err)
		}
	})
	body, err := migrations.FS.ReadFile(sealedMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	if !numberedSQL(sealedMigration) || numberedSQL(sealedMigrationDown) {
		t.Fatal("0086 numbering")
	}
	if seal.MaxEnvelope != 2069 {
		t.Fatalf("the checks of 0086 allow 2069 bytes more, the code writes up to %d", seal.MaxEnvelope)
	}
	// What the schema says, in one text.
	schema := func() string {
		t.Helper()
		var out string
		if err := d.pool.QueryRow(ctx, `
SELECT coalesce((SELECT string_agg(conrelid::regclass || ' ' || conname || ' ' || pg_get_constraintdef(oid), E'\n' ORDER BY conrelid::regclass::text, conname)
	FROM pg_constraint WHERE connamespace = 'app'::regnamespace), '')
 || (SELECT string_agg(table_name || '.' || column_name || ' ' || privilege_type, E'\n' ORDER BY table_name, column_name, privilege_type)
	FROM information_schema.column_privileges WHERE grantee = 'deploybot_api' AND table_schema = 'app')
 || (SELECT string_agg(table_name || '.' || column_name || ' ' || data_type || coalesce(column_default, ''), E'\n' ORDER BY table_name, column_name)
	FROM information_schema.columns WHERE table_schema = 'app')
 || (SELECT prosrc FROM pg_proc WHERE proname = 'env_values_retire')`).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	up := schema()
	conn := ownerConn(t, ctx)

	// The down script refuses while a value has the new form, and changes nothing.
	p := parity{t: t, st: d, ctx: ctx, at: time.Now().UTC().Truncate(time.Second), tag: newTag()}
	by := p.user("sealed")
	value := seal.Sealed{Nonce: make([]byte, 12), Ciphertext: make([]byte, 20), KeyVersion: seal.EnvelopeVersion}
	if err := d.SaveServerSettings(ctx, map[string]seal.Sealed{"SEALED_TEST": value}, by.ID, p.at); err != nil {
		t.Fatal(err)
	}
	down, err := migrations.FS.ReadFile(sealedMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(down)).ReadAll(); err == nil || !strings.Contains(err.Error(), "values in the new form exist") {
		t.Fatalf("down with a value of the new form: %v", err)
	}
	if _, err := conn.Exec(ctx, `ROLLBACK`); err != nil {
		t.Fatal(err)
	}
	if schema() != up {
		t.Fatal("the refused down script changed something")
	}
	// The connection to Defect Drainer alone is enough to refuse.
	if _, err := conn.PgConn().Exec(ctx, clearNewForm).ReadAll(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.FeedbackConnection().Connect(ctx, connect.Connection{ID: "c", ClientID: "c", SealedToken: value.Text(), ConnectedAt: p.at}); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(down)).ReadAll(); err == nil || !strings.Contains(err.Error(), "values in the new form exist") {
		t.Fatalf("down with a connection of the new form: %v", err)
	}
	if _, err := conn.Exec(ctx, `ROLLBACK`); err != nil {
		t.Fatal(err)
	}

	dropSealedSchema(t, ctx, conn)
	before := schema()
	if before == up || strings.Contains(before, "result_key_version") || strings.Contains(before, "deploybot.reseal") || strings.Contains(before, "2069") {
		t.Fatal("0086 after down")
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	if schema() != up {
		t.Fatal("0086 up again is not as before")
	}
}

func TestParitySealedRows(t *testing.T) { runParity(t, sealedRows) }

func TestSealedRowsAsAPIRole(t *testing.T) {
	ctx, _, api := reportStores(t)
	sealedRows(parity{t: t, st: api, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: newTag()})
}

// sealedRows puts one value into every table, finds it, and replaces it with the
// longest one of the new form.
func sealedRows(p parity) {
	t := p.t
	w := newSQLWorld(p)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	bytesOf := func(b byte, n int) []byte { return bytes.Repeat([]byte{b}, n) }
	nonce, at, project := bytesOf(1, 12), p.at, w.project

	for _, c := range []byte{2, 3} { // the first one becomes a replaced value
		_, _, err := p.st.PutEnvKey(p.ctx, project, "app", store.EnvKeyPut{Key: "KEY", Plain: "x", Nonce: nonce, Ciphertext: bytesOf(c, 4112), KeyVersion: 1}, w.user, at)
		must(err)
	}
	_, err := p.st.PutProjectFile(p.ctx, project, "f.json", store.FileWrite{IsSecret: true, Nonce: nonce, Ciphertext: bytesOf(4, 65536+16), KeyVersion: 1,
		SHA256: strings.Repeat("a", 64), Size: 65536}, w.user, at)
	must(err)
	later := at.Add(time.Hour)
	_, err = p.st.PutRegistry(p.ctx, project, "ghcr.io", store.RegistryWrite{Username: "octo", Nonce: nonce, Ciphertext: bytesOf(5, 4112), KeyVersion: 1,
		Source: store.RegistrySourceGitHub, ConnectedBy: &w.user, RegistryRefreshMaterial: store.RegistryRefreshMaterial{RefreshNonce: bytesOf(6, 12), RefreshCiphertext: bytesOf(7, 4112),
			AccessExpiresAt: &later, RefreshExpiresAt: &later}}, w.user, at)
	must(err)
	_, err = p.st.SaveHostFileVersion(p.ctx, store.HostFileSave{HostID: w.host, Name: "dd-secrets", Secret: true, Size: 40, CreatedBy: w.user, At: at,
		Seal: func(int) ([]byte, []byte, int, error) { return nonce, bytesOf(8, 56), 1, nil }})
	must(err)
	storage := w.storage(at)
	storage.Nonce, storage.Ciphertext = nonce, bytesOf(9, 60)
	must(p.st.SetBackupStorage(p.ctx, storage))
	run := w.run("read", "SELECT 1", nil, at)
	job, _ := w.started(run, at)
	_, err = p.st.TakeSQLJob(p.ctx, job, at, at.Add(time.Minute))
	must(err)
	must(p.st.FinishSQLRun(p.ctx, run.ID, job, store.SQLFinish{Result: &store.SealedResult{Nonce: nonce, Ciphertext: bytesOf(10, 100), KeyVersion: 1, Until: later}}, at))
	command := store.OwnCommand{ID: uuid.New(), OrgID: w.org, HostID: w.host, UserID: &w.user, KeyHash: bytesOf(1, 32), Reason: "r", Seconds: 1,
		Content: &seal.Sealed{Nonce: nonce, Ciphertext: bytesOf(12, 300), KeyVersion: 1}, CreatedAt: at, ExpiresAt: later}
	_, command.Hash, err = secret.NewToken()
	must(err)
	must(p.st.CreateOwnCommand(p.ctx, command))
	setting := "SEALED_" + p.tag
	must(p.st.SaveServerSettings(p.ctx, map[string]seal.Sealed{setting: {Nonce: nonce, Ciphertext: bytesOf(11, 1012), KeyVersion: 1}}, w.user, at))
	picture := p.pictures(1, 10)
	p.report(w.user, "sealed", "", at)
	must(p.st.SaveReportPictures(p.ctx, w.user, "sealed", "", picture, manyPictures, at))

	// There is one connection, also of other tests: this one takes its place.
	connection := connect.Connection{ID: "c-" + p.tag, ClientID: "client", SealedToken: "v1.k1.first", Fields: map[string]string{"project_name": "P"}, ConnectedAt: at}
	connections := p.st.(interface{ FeedbackConnection() connect.Store }).FeedbackConnection()
	_, err = connections.Connect(p.ctx, connection)
	must(err)

	ids := map[store.SealedTable][]string{
		store.SealedEnvValues:     {project.String(), "app", "KEY"},
		store.SealedRetiredValues: {"", project.String(), "app", "KEY"},
		store.SealedProjectFiles:  {project.String(), "f.json"},
		store.SealedRegistries:    {project.String(), "ghcr.io"},
		store.SealedHostFiles:     {w.host.String(), "dd-secrets", "1"},
		store.SealedBackupStorage: {w.org.String(), storage.ID.String()},
		store.SealedDatabases:     {project.String(), w.db.ID.String()},
		store.SealedSQLResults:    {run.ID.String()},
		store.SealedOwnCommands:   {command.ID.String()},
		store.SealedSettings:      {setting},
		store.SealedPictureKeys:   {picture[0].ID.String()},
		store.SealedConnection:    {connection.ID},
	}
	mark := append([]byte{seal.EnvelopeVersion}, bytesOf(0xaa, seal.PrefixLen-1)...)
	other := append([]byte{seal.EnvelopeVersion}, bytesOf(0xbb, seal.PrefixLen-1)...)
	find := func(table store.SealedTable, mark []byte) *store.SealedRow {
		t.Helper()
		var after []string
		for {
			rows, err := p.st.ListOldSealed(p.ctx, table, mark, after, 7)
			must(err)
			for i, r := range rows {
				if after != nil && slices.Compare(r.ID, after) <= 0 || i > 0 && slices.Compare(r.ID, rows[i-1].ID) <= 0 {
					t.Fatalf("%s: rows out of order", table)
				}
				if table == store.SealedRetiredValues && slices.Equal(r.ID[1:], ids[table][1:]) || slices.Equal(r.ID, ids[table]) {
					return &r
				}
			}
			if len(rows) < 7 {
				return nil
			}
			after = rows[len(rows)-1].ID
		}
	}
	count := func() store.SealedCount {
		t.Helper()
		n, err := p.st.CountSealed(p.ctx, mark)
		must(err)
		return n
	}
	first := func() int {
		t.Helper()
		n, err := p.st.CountFirstForm(p.ctx)
		must(err)
		return n
	}
	start, startFirst := count(), first()
	if len(ids) != len(store.SealedTables) {
		t.Fatal("a table is missing here")
	}
	for i, table := range store.SealedTables {
		old := find(table, mark)
		if old == nil {
			t.Fatalf("%s: the row is not found", table)
		}
		if want := map[bool]int{true: 2, false: 1}[table == store.SealedRegistries]; len(old.Cells) != want {
			t.Fatalf("%s: %d cells", table, len(old.Cells))
		}
		next := *old
		next.Cells, next.KeyVersion = nil, seal.EnvelopeVersion
		for _, c := range old.Cells {
			body := append(slices.Clone(mark), bytesOf(12, len(c.Ciphertext)+seal.MaxEnvelope-len(mark))...)
			if table.Text() {
				next.KeyVersion = 0
				next.Cells = append(next.Cells, store.SealedCell{Ciphertext: []byte(seal.Sealed{Nonce: nonce, Ciphertext: append(slices.Clone(mark), bytesOf(12, 80)...), KeyVersion: seal.EnvelopeVersion}.Text())})
				continue
			}
			next.Cells = append(next.Cells, store.SealedCell{Nonce: bytesOf(13, 12), Ciphertext: body})
		}
		// Only over the row as it was read.
		stale := *old
		stale.Cells = slices.Clone(old.Cells)
		stale.Cells[0].Ciphertext = append(slices.Clone(old.Cells[0].Ciphertext[1:]), 99)
		if ok, err := p.st.ReplaceSealed(p.ctx, stale, next); err != nil || ok {
			t.Fatalf("%s: replaced a row that changed: %v %v", table, ok, err)
		}
		if ok, err := p.st.ReplaceSealed(p.ctx, *old, next); err != nil || !ok {
			t.Fatalf("%s: not replaced: %v", table, err)
		}
		if find(table, mark) != nil {
			t.Fatalf("%s: still old", table)
		}
		if find(table, []byte{}) == nil {
			t.Fatalf("%s: a server without keys in use misses the row", table)
		}
		got := find(table, other)
		if got == nil || got.KeyVersion != next.KeyVersion || !slices.EqualFunc(got.Cells, next.Cells, func(a, b store.SealedCell) bool {
			return bytes.Equal(a.Nonce, b.Nonce) && bytes.Equal(a.Ciphertext, b.Ciphertext)
		}) {
			t.Fatalf("%s: read back another value", table)
		}
		if n := count(); n.Total != start.Total || n.Old != start.Old-i-1 {
			t.Fatalf("%s: %+v, before %+v", table, n, start)
		}
		if n := first(); n != startFirst-i-1 {
			t.Fatalf("%s: %d in the first form, before %d", table, n, startFirst)
		}
	}
	if n, err := p.st.CountSealed(p.ctx, []byte{}); err != nil || n.Old != n.Total {
		t.Fatalf("without keys in use: %+v %v", n, err)
	}
	// The replaced env value was not kept again.
	kept, err := p.st.ListOldSealed(p.ctx, store.SealedRetiredValues, other, nil, 1000)
	must(err)
	if n := len(slices.DeleteFunc(kept, func(r store.SealedRow) bool { return r.ID[1] != project.String() })); n != 1 {
		t.Fatalf("%d replaced values", n)
	}
	// A change by a person still keeps the old value.
	_, _, err = p.st.PutEnvKey(p.ctx, project, "app", store.EnvKeyPut{Key: "KEY", Plain: "x", Nonce: nonce, Ciphertext: bytesOf(20, 30), KeyVersion: 1}, w.user, at)
	must(err)
	kept, err = p.st.ListOldSealed(p.ctx, store.SealedRetiredValues, other, nil, 1000)
	must(err)
	if n := len(slices.DeleteFunc(kept, func(r store.SealedRow) bool { return r.ID[1] != project.String() })); n != 2 {
		t.Fatalf("%d replaced values after a change", n)
	}
	if _, err := p.st.ListOldSealed(p.ctx, "users", mark, nil, 1); err != store.ErrInvalid {
		t.Fatalf("another table: %v", err)
	}
	// A picture's key that is damaged behind the mark of its form counts as old,
	// and is no error for all the others.
	picked := find(store.SealedPictureKeys, other)
	good := string(picked.Cells[0].Ciphertext)
	for _, text := range []string{seal.TextPrefix + "not base64, and long enough to be read as such", seal.TextPrefix + "AAAA", seal.TextPrefix, good} {
		next := *picked
		next.Cells = []store.SealedCell{{Ciphertext: []byte(text)}}
		if ok, err := p.st.ReplaceSealed(p.ctx, *picked, next); err != nil || !ok {
			t.Fatalf("%q: %v", text, err)
		}
		damaged := text != good
		if got := find(store.SealedPictureKeys, mark); (got != nil) != damaged {
			t.Fatalf("%q: old %v", text, got)
		}
		count()
		picked = &next
	}
	// Nothing else of the connection changed.
	conn, err := connections.Connection(p.ctx)
	must(err)
	text := conn.SealedToken
	conn.SealedToken = connection.SealedToken
	if !strings.HasPrefix(text, seal.TextPrefix) || !conn.ConnectedAt.Equal(at) || conn.ID != connection.ID || conn.ClientID != "client" || conn.Fields["project_name"] != "P" || conn.Ended {
		t.Fatalf("%q %+v", text, conn)
	}
	must(connections.Delete(p.ctx, connection.ID))
	// The setting and the picture belong to nobody's project: they go again.
	_, err = p.st.ClearServerSettings(p.ctx, []string{setting})
	must(err)
}
