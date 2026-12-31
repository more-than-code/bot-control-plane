package db

import (
	"bytes"
	"context"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

// Single approved commands on Deploybot's own server (api-v1 v1.145, migration
// 0087).

const (
	ownCommandMigration = "0087_host_commands.sql"
	ownCommandDown      = "0087_host_commands.down.sql"
)

func dropOwnCommandSchema(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	down, err := migrations.FS.ReadFile(ownCommandDown)
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{string(down), `DELETE FROM app.schema_migrations WHERE name = '` + ownCommandMigration + `'`} {
		if _, err := conn.PgConn().Exec(ctx, sql).ReadAll(); err != nil {
			t.Fatalf("0087 down: %v", err)
		}
	}
}

// TestOwnCommandMigration runs 0087 up, down and up again on a test database.
// It is applied after later numbers there, as on a server that has them.
func TestOwnCommandMigration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	body, err := migrations.FS.ReadFile(ownCommandMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	if !numberedSQL(ownCommandMigration) || numberedSQL(ownCommandDown) {
		t.Fatal("0087 numbering")
	}
	d, url := openCopyTestDB(t, ctx)
	lockMigrations(t)
	t.Cleanup(func() {
		if err := Migrate(context.Background(), url); err != nil {
			t.Errorf("restore 0087: %v", err)
		}
	})
	there := func() (ok bool) {
		t.Helper()
		if err := d.pool.QueryRow(ctx, `SELECT to_regclass('app.host_commands') IS NOT NULL`).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	assertUp := func() {
		t.Helper()
		if !there() {
			t.Fatal("0087 is not up")
		}
		assertTablePrivs(t, d, ctx, "host_commands", true, true, false, false, []string{"content_nonce", "content_ciphertext", "content_key_version", "state", "failure", "passkey",
			"expires_at", "answered_at", "started_at", "ended_at", "decided_at", "stopped"})
	}
	assertUp()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	dropOwnCommandSchema(t, ctx, conn)
	if there() {
		t.Fatal("0087 after down")
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	assertUp()
}

func sealedOf(b byte, n int) *seal.Sealed {
	return &seal.Sealed{Nonce: bytes.Repeat([]byte{b}, 12), Ciphertext: bytes.Repeat([]byte{b}, n), KeyVersion: 1}
}

func (w relayWorld) command(host uuid.UUID, at time.Time) store.OwnCommand {
	_, hash, _ := secret.NewToken()
	_, key, _ := secret.NewToken()
	return store.OwnCommand{ID: uuid.New(), Hash: hash, OrgID: w.org, HostID: host, UserID: &w.user, GrantID: &w.agent.ID, KeyHash: key,
		Reason: "look", Seconds: 60, Network: true, Content: sealedOf(1, 40), CreatedAt: at, ExpiresAt: at.Add(time.Hour)}
}

func ownCommandScenario(w relayWorld) {
	ctx, st, t := w.ctx, w.st, w.t
	_, err := st.PutRelay(ctx, w.relay(w.host, w.second))
	w.must(err)
	read := func(id uuid.UUID) store.OwnCommand {
		t.Helper()
		c, err := st.OwnCommandByID(ctx, id)
		w.must(err)
		return c
	}
	first := w.command(w.host, w.at)
	w.must(st.CreateOwnCommand(ctx, first))
	got := read(first.ID)
	if got.State != store.RequestPending || !got.Network || got.Seconds != 60 || !reflect.DeepEqual(got.Content, first.Content) || !bytes.Equal(got.KeyHash, first.KeyHash) || got.HostName == "" ||
		got.UserEmail == "" || got.ClientName == "" || got.ConnectedAt == nil || got.GrantRevoked || got.OpenErr(w.at) != nil {
		t.Fatalf("%+v", got)
	}
	byHash, err := st.GetOwnCommand(ctx, first.Hash)
	w.must(err)
	if !reflect.DeepEqual(byHash, got) {
		t.Fatalf("by hash %+v", byHash)
	}
	// A second request of the connection replaces the first one, on this host.
	now := w.at.Add(time.Second)
	other := w.command(w.second, now)
	w.must(st.CreateOwnCommand(ctx, other))
	if read(first.ID).StateAt(now) != store.RequestPending {
		t.Fatal("a request for another host replaced it")
	}
	a := w.command(w.host, now)
	w.must(st.CreateOwnCommand(ctx, a))
	if read(first.ID).StateAt(now) != store.RequestExpired {
		t.Fatal("the first request is still open")
	}
	w.is(st.StartOwnCommand(ctx, first.ID, w.user, now), store.ErrRequestExpired)
	w.is(st.StartOwnCommand(ctx, a.ID, uuid.New(), now), store.ErrNotFound)

	// What only a running command may do.
	w.is(st.OwnCommandStarted(ctx, a.ID, "SHA256:p", now), store.ErrNotFound)
	w.is(st.FailOwnCommand(ctx, a.ID, "used", now), store.ErrNotFound)
	w.is(st.HoldOwnCommand(ctx, a.ID, *sealedOf(2, 50), now), store.ErrNotFound)
	w.is(st.LoseOwnCommand(ctx, a.ID, now), store.ErrNotFound)
	w.is(st.StopOwnCommand(ctx, a.ID, now), store.ErrNotFound)
	for _, from := range []string{store.OwnCommandHeld, store.OwnCommandUnknown, store.RequestPending} {
		w.is(st.SendOwnCommand(ctx, a.ID, from, now), store.ErrNotFound)
	}
	w.is(st.DeleteOwnCommand(ctx, a.ID, nil, now), store.ErrNotFound)
	w.must(st.StartOwnCommand(ctx, a.ID, w.user, now))
	w.is(st.StartOwnCommand(ctx, a.ID, w.user, now), store.ErrRequestUsed)
	w.is(st.DeclineOwnCommand(ctx, a.ID, w.user, now), store.ErrRequestUsed)
	w.must(st.OwnCommandStarted(ctx, a.ID, "SHA256:p", now))
	w.is(st.OwnCommandStarted(ctx, a.ID, "SHA256:q", now), store.ErrNotFound)
	if c := read(a.ID); c.State != store.OwnCommandRunning || c.Passkey != "SHA256:p" || c.StartedAt == nil || c.EndedAt != nil || !c.Undecided() {
		t.Fatalf("%+v", c)
	}
	relay, err := st.GetRelay(ctx, w.org)
	w.must(err)
	if h, _ := relay.Host(w.host); h.LastLoginAt == nil || !h.LastLoginAt.Equal(now) {
		t.Fatalf("last login %v", h.LastLoginAt)
	}

	// One undecided command on a host, until the person decided.
	undecided := func(want ...uuid.UUID) {
		t.Helper()
		list, err := st.ListUndecidedOwnCommands(ctx)
		w.must(err)
		var ids []uuid.UUID
		for _, c := range list {
			if c.OrgID == w.org {
				ids = append(ids, c.ID)
				if c.Content != nil {
					t.Fatal("the list holds the content")
				}
			}
		}
		if !reflect.DeepEqual(ids, want) {
			t.Fatalf("undecided %v, want %v", ids, want)
		}
	}
	w.is(st.CreateOwnCommand(ctx, w.command(w.host, now)), store.ErrCommandUndecided)
	w.must(st.LoseOwnCommand(ctx, a.ID, now))
	undecided(a.ID)
	w.is(st.CreateOwnCommand(ctx, w.command(w.host, now)), store.ErrCommandUndecided)
	w.must(st.HoldOwnCommand(ctx, a.ID, *sealedOf(2, 50), now)) // the answer came after all
	w.is(st.HoldOwnCommand(ctx, a.ID, *sealedOf(3, 50), now), store.ErrNotFound)
	w.is(st.SendOwnCommand(ctx, a.ID, store.OwnCommandUnknown, now), store.ErrNotFound) // not what the person saw
	w.must(st.ForgetOwnCommands(ctx, now.Add(time.Hour)))
	if c := read(a.ID); c.State != store.OwnCommandHeld || !reflect.DeepEqual(c.Content, sealedOf(2, 50)) {
		t.Fatalf("an undecided output is forgotten: %+v", c)
	}
	w.must(st.SendOwnCommand(ctx, a.ID, store.OwnCommandHeld, now))
	w.is(st.DeleteOwnCommand(ctx, a.ID, nil, now), store.ErrNotFound)
	undecided()

	// Two open requests, of two connections: only one of them runs.
	b, c := w.command(w.host, now.Add(time.Second)), w.command(w.host, now.Add(2*time.Second))
	c.GrantID = nil
	w.must(st.CreateOwnCommand(ctx, b))
	w.must(st.CreateOwnCommand(ctx, c))
	if !read(c.ID).GrantRevoked {
		t.Fatal("a request without its connection is open")
	}
	d := w.command(w.host, now.Add(3*time.Second))
	agent := w.grant(w.user, "second")
	d.GrantID = &agent.ID
	w.must(st.CreateOwnCommand(ctx, d))
	w.must(st.StartOwnCommand(ctx, b.ID, w.user, now))
	w.is(st.StartOwnCommand(ctx, d.ID, w.user, now), store.ErrCommandUndecided)
	w.must(st.FailOwnCommand(ctx, b.ID, "used", now))
	if c := read(b.ID); c.State != store.OwnCommandFailed || c.Failure != "used" || c.Undecided() {
		t.Fatalf("%+v", c)
	}
	w.must(st.StartOwnCommand(ctx, d.ID, w.user, now))
	w.must(st.LoseOwnCommand(ctx, d.ID, now))
	if c := read(d.ID); c.Stopped || !c.MayRun() {
		t.Fatalf("%+v", c)
	}
	w.must(st.StopOwnCommand(ctx, d.ID, now.Add(time.Second)))
	if c := read(d.ID); c.State != store.OwnCommandUnknown || !c.Stopped || c.MayRun() || !c.EndedAt.Equal(now) {
		t.Fatalf("%+v", c)
	}
	w.is(st.StopOwnCommand(ctx, d.ID, now), store.ErrNotFound)
	w.must(st.DeleteOwnCommand(ctx, d.ID, sealedOf(4, 40), now))
	if c := read(d.ID); c.State != store.OwnCommandDeleted || c.DecidedAt == nil || !reflect.DeepEqual(c.Content, sealedOf(4, 40)) {
		t.Fatalf("%+v", c)
	}
	e := w.command(w.host, now.Add(4*time.Second))
	w.must(st.CreateOwnCommand(ctx, e))
	w.must(st.StartOwnCommand(ctx, e.ID, w.user, now))
	w.must(st.HoldOwnCommand(ctx, e.ID, *sealedOf(5, 50), now))
	w.must(st.DeleteOwnCommand(ctx, e.ID, nil, now))
	if read(e.ID).Content != nil {
		t.Fatal("a deleted output is there")
	}
	g := w.command(w.host, now.Add(5*time.Second))
	w.must(st.CreateOwnCommand(ctx, g))
	w.must(st.DeclineOwnCommand(ctx, g.ID, w.user, now))
	w.is(st.StartOwnCommand(ctx, g.ID, w.user, now), store.ErrRequestUsed)

	// The host's list: what was approved, newest first, without its content.
	list, err := st.ListOwnCommands(ctx, w.host, 3)
	w.must(err)
	if len(list) != 3 || list[0].ID != e.ID || list[1].ID != d.ID || list[2].ID != b.ID || list[1].Content != nil {
		t.Fatalf("%+v", list)
	}
	w.must(st.ForgetOwnCommands(ctx, a.CreatedAt.Add(time.Millisecond)))
	if read(a.ID).Content != nil || read(d.ID).Content == nil || read(other.ID).Content != nil {
		t.Fatal("not only the old content is forgotten")
	}
}

func TestParityOwnCommands(t *testing.T) {
	runParity(t, func(p parity) { ownCommandScenario(newRelayWorld(p)) })
}

// TestOwnCommandsAsAPIRole runs the scenario through a deploybot_api login, so a
// missing grant fails here.
func TestOwnCommandsAsAPIRole(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, _ := openCopyTestDB(t, ctx)
	apiURL := os.Getenv("DEPLOYBOT_TEST_API_DATABASE_URL")
	if apiURL == "" {
		t.Fatal("DEPLOYBOT_TEST_API_DATABASE_URL is not set: give the deploybot_api login on the same test database")
	}
	api, err := Open(ctx, apiURL)
	if err != nil {
		t.Fatal("api login connect failed")
	}
	defer api.Close()
	w := newRelayWorld(parity{t: t, st: d, ctx: ctx, at: time.Now().UTC().Truncate(time.Second), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]})
	w.st = api
	ownCommandScenario(w)
}
