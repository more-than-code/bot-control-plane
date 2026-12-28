package db

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

const (
	peopleMigration     = "0078_personal_spaces.sql"
	peopleMigrationDown = "0078_personal_spaces.down.sql"
)

// dropPeopleSchema runs the 0078 down script on conn (already deploybot_owner)
// and forgets 0078, so Migrate applies it again. Tests that take an older
// migration down, whose tables 0078 changes, call it first. A database
// without 0078 is left as it is.
func dropPeopleSchema(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	var n int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema = 'app' AND table_name = 'org_adoption'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		return
	}
	body, err := migrations.FS.ReadFile(peopleMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0078 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+peopleMigration+`'`); err != nil {
		t.Fatal(err)
	}
}
