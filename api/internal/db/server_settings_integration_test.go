package db

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
	"github.com/more-than-code/product-kit/server/settings"
	"github.com/more-than-code/product-kit/server/settings/settingstest"
)

// Settings of the server saved in the console (api-v1 v1.118, migration 0074).

const (
	serverSettingsMigration     = "0074_server_settings.sql"
	serverSettingsMigrationDown = "0074_server_settings.down.sql"
)

func TestServerSettingsMigrationText(t *testing.T) {
	if !numberedSQL(serverSettingsMigration) || numberedSQL(serverSettingsMigrationDown) {
		t.Fatal("0074 numbering")
	}
	body, err := migrations.FS.ReadFile(serverSettingsMigration)
	if err != nil {
		t.Fatal(err)
	}
	// The table, the revoke and the grant.
	if stmts := splitSQL(string(body)); len(stmts) != 3 {
		t.Fatalf("0074 splits into %d statements, want 3", len(stmts))
	}
	down, err := migrations.FS.ReadFile(serverSettingsMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(down); !strings.Contains(s, "DELETE FROM app.schema_migrations WHERE name = '"+serverSettingsMigration+"'") ||
		!strings.Contains(s, "\nBEGIN;") || !strings.HasSuffix(strings.TrimSpace(s), "COMMIT;") {
		t.Fatal("down script")
	}
}

func TestParityServerSettings(t *testing.T) { runParity(t, serverSettingsScenario) }

// TestServerSettingsAsAPIRole runs the scenario with the grants the API has.
func TestServerSettingsAsAPIRole(t *testing.T) {
	ctx, owner, api := reportStores(t)
	if _, err := owner.pool.Exec(ctx, `DELETE FROM app.server_settings`); err != nil {
		t.Fatal(err)
	}
	p := parity{t: t, st: api, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: newTag()}
	serverSettingsScenario(p)
	limitsScenario(p)

	// Who saved it is kept, and forgotten with the account.
	u := p.user("saver")
	if err := api.SaveServerSettings(ctx, map[string]seal.Sealed{"A": sealedTest(1)}, u.ID, p.at); err != nil {
		t.Fatal(err)
	}
	saver := func() (id *string) {
		t.Helper()
		if err := owner.pool.QueryRow(ctx, `SELECT saved_by::text FROM app.server_settings WHERE name = 'A'`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	if id := saver(); id == nil || *id != u.ID.String() {
		t.Fatalf("saved by %v", id)
	}
	var rule string
	if err := owner.pool.QueryRow(ctx, `SELECT confdeltype::text FROM pg_constraint WHERE conname = 'server_settings_saved_by_fk'`).Scan(&rule); err != nil || rule != "n" {
		t.Fatalf("on delete %q %v", rule, err)
	}
	if _, err := api.ClearServerSettings(ctx, []string{"A"}); err != nil {
		t.Fatal(err)
	}
}

// TestParityLimits runs Product Kit's rules for a store of settings (api-v1 v1.142).
func TestParityLimits(t *testing.T) { runParity(t, limitsScenario) }

func limitsScenario(p parity) {
	t := p.t
	u := p.user("limits")
	key, err := seal.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	table := limits.SavedIn(p.st, seal.NewKeeper(key, nil, 0))
	keys := []string{limits.AssistantDay, limits.AssistantPersonDay}
	settingstest.Run(t, settingstest.Harness{Store: table, By: u.ID.String(), Keys: keys})

	// The audit row goes with the change, or neither is there.
	audits := func() int {
		t.Helper()
		rows, err := p.st.ListServerSettingsAudit(p.ctx, u.ID, p.at, 10)
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}
	five, six := "5", "6"
	ctx := limits.WithAudit(p.ctx, func(w []settings.Write) store.AuditRow {
		return store.AuditRow{At: p.at, ActorUserID: &u.ID, Via: "console", Action: "server_settings.save", Decision: "allowed", Detail: map[string]any{"changes": len(w)}}
	})
	if err := table.Save(ctx, u.ID.String(), p.at, []settings.Write{{Key: keys[0], New: &five}}); err != nil || audits() != 1 {
		t.Fatalf("%v, %d rows", err, audits())
	}
	if err := table.Save(ctx, u.ID.String(), p.at, []settings.Write{{Key: keys[0], Old: &six, New: &five}}); !errors.Is(err, settings.ErrChanged) || audits() != 1 {
		t.Fatalf("%v, %d rows", err, audits())
	}
	// A row that another key sealed is there and holds nothing usable.
	other, err := seal.New(bytes.Repeat([]byte{8}, 32))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := limits.SavedIn(p.st, seal.NewKeeper(other, nil, 0)).Saved(p.ctx)
	if err != nil || len(rows) != 1 || rows[0].Key != keys[0] || rows[0].Value != "" {
		t.Fatalf("%+v %v", rows, err)
	}
	if err := table.Save(ctx, u.ID.String(), p.at, []settings.Write{{Key: keys[0], Old: &five}}); err != nil {
		t.Fatal(err)
	}
}

func sealedTest(b byte) seal.Sealed { return seal.Joined(bytes.Repeat([]byte{b}, 40), 1+int(b)%2) }

func serverSettingsScenario(p parity) {
	t := p.t
	u := p.user("keys")
	stored := func(want map[string]seal.Sealed) {
		t.Helper()
		got, err := p.st.ServerSettings(p.ctx)
		if err != nil || got == nil || len(got) != len(want) {
			t.Fatalf("%v %v, want %v", got, err, want)
		}
		for name, v := range want {
			if row := got[name]; !bytes.Equal(row.Sealed, v.Join()) || row.KeyVersion != v.KeyVersion || row.Name != name || !row.At.Equal(p.at) {
				t.Fatalf("%s: %v", name, got[name])
			}
		}
	}
	stored(nil)
	if had, err := p.st.ClearServerSettings(p.ctx, []string{"A", "B"}); err != nil || had {
		t.Fatalf("clear nothing %v %v", had, err)
	}
	save := func(v map[string]seal.Sealed) {
		t.Helper()
		if err := p.st.SaveServerSettings(p.ctx, v, u.ID, p.at); err != nil {
			t.Fatal(err)
		}
	}
	save(map[string]seal.Sealed{"A": sealedTest(1), "B": sealedTest(2)})
	save(map[string]seal.Sealed{"C": sealedTest(3)})
	save(map[string]seal.Sealed{"A": sealedTest(4), "B": sealedTest(5)})
	stored(map[string]seal.Sealed{"A": sealedTest(4), "B": sealedTest(5), "C": sealedTest(3)})
	if had, err := p.st.ClearServerSettings(p.ctx, []string{"A", "B"}); err != nil || !had {
		t.Fatalf("clear %v %v", had, err)
	}
	stored(map[string]seal.Sealed{"C": sealedTest(3)})
	if _, err := p.st.ClearServerSettings(p.ctx, []string{"C"}); err != nil {
		t.Fatal(err)
	}

	other := p.user("keyso")
	for i, action := range []string{"server_settings.read", "server_settings.save", "server_settings.clear", "server_settings.save"} {
		by := u.ID
		if i == 3 {
			by = other.ID
		}
		if err := p.st.InsertAudit(p.ctx, store.AuditRow{At: p.at.Add(time.Duration(i) * time.Second), ActorUserID: &by, Via: "console", Action: action, Decision: "allowed", Detail: map[string]any{"group": "g"}}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := p.st.ListServerSettingsAudit(p.ctx, u.ID, p.at, 10)
	if err != nil || len(rows) != 2 || rows[0].Action != "server_settings.clear" || rows[1].Action != "server_settings.save" || !strings.Contains(string(rows[0].Detail), "g") {
		t.Fatalf("audit %+v %v", rows, err)
	}
	if rows, err := p.st.ListServerSettingsAudit(p.ctx, u.ID, p.at.Add(time.Hour), 10); err != nil || len(rows) != 0 {
		t.Fatalf("old audit %v %v", rows, err)
	}
}

// TestServerSettingsMigration runs 0074 up, down and up again on a test database.
func TestServerSettingsMigration(t *testing.T) {
	ctx, d, _ := reportStores(t)
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	t.Cleanup(func() {
		if err := Migrate(context.Background(), url); err != nil {
			t.Errorf("restore 0074: %v", err)
		}
	})
	assertTablePrivs(t, d, ctx, "server_settings", true, true, true, true, []string{"name", "sealed", "key_version", "saved_by", "saved_at"})
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	dropSealedSchema(t, ctx, conn) // 0086 added a column
	body, err := migrations.FS.ReadFile(serverSettingsMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0074 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+serverSettingsMigration+`'`); err != nil {
		t.Fatal(err)
	}
	var table *string
	if err := d.pool.QueryRow(ctx, `SELECT to_regclass('app.server_settings')::text`).Scan(&table); err != nil || table != nil {
		t.Fatalf("after down: %v %v", table, err)
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("up again: %v", err)
	}
	assertTablePrivs(t, d, ctx, "server_settings", true, true, true, true, []string{"name", "sealed", "key_version", "saved_by", "saved_at"})
}
