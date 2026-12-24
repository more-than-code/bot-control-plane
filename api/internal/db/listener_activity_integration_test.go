package db

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

const listenerActivityMigration = "0053_host_listener_activity.sql"

func addLooks(t *testing.T, st store.Store, host uuid.UUID, at time.Time, looks ...store.ListenerLook) {
	t.Helper()
	if err := st.AddListenerLooks(t.Context(), host, looks, at); err != nil {
		t.Fatal(err)
	}
}

func wantListenerDays(t *testing.T, st store.Store, host uuid.UUID, want ...store.ListenerDay) {
	t.Helper()
	got, err := st.ListListenerDays(t.Context(), host)
	if err != nil || got == nil || len(got) != len(want) {
		t.Fatalf("days %+v %v, want %+v", got, err, want)
	}
	for i, w := range want {
		g := got[i]
		if !g.Day.Equal(w.Day) {
			t.Errorf("day %s, want %s", g.Day, w.Day)
		}
		g.Day = w.Day
		if g != w {
			t.Errorf("%+v, want %+v", g, w)
		}
	}
}

func TestParityListenerDays(t *testing.T) {
	runParity(t, func(p parity) {
		t := p.t
		owner := p.user("la")
		host, other := p.enroll(p.org(owner.ID), nil, owner.ID, "la"), p.enroll(p.org(owner.ID), nil, owner.ID, "lb")
		wantListenerDays(t, p.st, host.ID)
		late := time.Date(2026, 12, 23, 23, 59, 59, 0, time.UTC)
		day := store.UTCDay(late)
		addLooks(t, p.st, host.ID, late)
		addLooks(t, p.st, host.ID, late, store.ListenerLook{Port: 5432, Local: true}, store.ListenerLook{Port: 22})
		addLooks(t, p.st, host.ID, late, store.ListenerLook{Port: 5432, Private: true}, store.ListenerLook{Port: 22})
		// The day is UTC, whatever zone the time is in.
		addLooks(t, p.st, host.ID, late.Add(time.Second).In(time.FixedZone("west", -8*3600)), store.ListenerLook{Port: 5432, Public: true})
		addLooks(t, p.st, other.ID, late, store.ListenerLook{Port: 80})
		next := store.ListenerDay{Port: 5432, Day: day.AddDate(0, 0, 1), Looks: 1, Public: true}
		wantListenerDays(t, p.st, host.ID, store.ListenerDay{Port: 22, Day: day, Looks: 2},
			store.ListenerDay{Port: 5432, Day: day, Looks: 2, Local: true, Private: true}, next)
		if err := p.st.PruneListenerDays(p.ctx, late); err != nil {
			t.Fatal(err)
		}
		wantListenerDays(t, p.st, other.ID, store.ListenerDay{Port: 80, Day: day, Looks: 1})
		if err := p.st.PruneListenerDays(p.ctx, late.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		wantListenerDays(t, p.st, host.ID, next)
		wantListenerDays(t, p.st, other.ID)
	})
}

// TestListenerDaysAsAPIRole runs the store code as deploybot_api and checks
// that the role cannot move a row.
func TestListenerDaysAsAPIRole(t *testing.T) {
	d, _ := orgHandlesDB(t)
	apiURL := os.Getenv("DEPLOYBOT_TEST_API_DATABASE_URL")
	if apiURL == "" {
		t.Fatal("DEPLOYBOT_TEST_API_DATABASE_URL is not set: give the deploybot_api login on the same test database")
	}
	api, err := Open(t.Context(), apiURL)
	if err != nil {
		t.Fatal("api login connect failed")
	}
	defer api.Close()
	var role string
	if err := api.pool.QueryRow(t.Context(), `SELECT current_user`).Scan(&role); err != nil || role != "deploybot_api" {
		t.Fatalf("api login is %q %v", role, err)
	}
	p := parity{t: t, st: d, ctx: t.Context(), at: time.Now().UTC().Truncate(time.Microsecond), tag: newTag()}
	owner := p.user("lr")
	host := p.enroll(p.org(owner.ID), nil, owner.ID, "lr")
	old := time.Date(2001, 1, 2, 3, 0, 0, 0, time.UTC)
	addLooks(t, api, host.ID, old, store.ListenerLook{Port: 22})
	addLooks(t, api, host.ID, p.at, store.ListenerLook{Port: 22})
	addLooks(t, api, host.ID, p.at, store.ListenerLook{Port: 22, Local: true, Private: true, Public: true})
	if err := api.PruneListenerDays(t.Context(), old.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	wantListenerDays(t, api, host.ID, store.ListenerDay{Port: 22, Day: store.UTCDay(p.at), Looks: 2, Local: true, Private: true, Public: true})

	assertTablePrivs(t, d, t.Context(), "host_listener_activity", true, true, false, true, []string{"looks", "seen_local", "seen_private", "seen_public"})
	for _, col := range []string{"host_id = host_id", "port = port", "day = day"} {
		var pg *pgconn.PgError
		if _, err := api.pool.Exec(t.Context(), `UPDATE app.host_listener_activity SET `+col); !errors.As(err, &pg) || pg.Code != "42501" {
			t.Fatalf("%s: %v, want permission denied", col, err)
		}
	}
}

func TestListenerActivityMigration(t *testing.T) {
	const downName = "0053_host_listener_activity.down.sql"
	if !numberedSQL(listenerActivityMigration) || numberedSQL(downName) {
		t.Fatal("0053 numbering")
	}
	down, err := migrations.FS.ReadFile(downName)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(down), "DELETE FROM app.schema_migrations WHERE name = '"+listenerActivityMigration+"'") {
		t.Fatal("the down script does not name its applied row")
	}
	d, url := orgHandlesDB(t)
	ctx := t.Context()
	t.Cleanup(func() { _ = Migrate(context.Background(), url) })
	p := parity{t: t, st: d, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: newTag()}
	owner := p.user("lm")
	host := p.enroll(p.org(owner.ID), nil, owner.ID, "lm")
	addLooks(t, d, host.ID, p.at, store.ListenerLook{Port: 22})
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(context.Background())
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(down)).ReadAll(); err != nil {
		t.Fatalf("0053 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = $1`, listenerActivityMigration); err != nil {
		t.Fatal(err)
	}
	var left *string
	if err := conn.QueryRow(ctx, `SELECT to_regclass('app.host_listener_activity')::text`).Scan(&left); err != nil || left != nil {
		t.Fatalf("0053 down left %v %v", left, err)
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	wantListenerDays(t, d, host.ID)
	addLooks(t, d, host.ID, p.at, store.ListenerLook{Port: 22})
}
