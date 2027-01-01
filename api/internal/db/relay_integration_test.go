package db

import (
	"context"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

// SSH relays and host sessions (api-v1 v1.135, migration 0083).

const (
	relayMigration     = "0083_ssh_relay.sql"
	relayMigrationDown = "0083_ssh_relay.down.sql"

	relayOwnersMigration     = "0093_relay_owners.sql"
	relayOwnersMigrationDown = "0093_relay_owners.down.sql"

	relayLeftMigration     = "0095_relay_left_hosts.sql"
	relayLeftMigrationDown = "0095_relay_left_hosts.down.sql"
)

func dropRelaySchema(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	down, err := migrations.FS.ReadFile(relayMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	leftDown, err := migrations.FS.ReadFile(relayLeftMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{string(leftDown), string(down), `DELETE FROM app.schema_migrations WHERE name IN ('` + withdrawMigration + `', '` + relayOwnersMigration + `', '` + relayLeftMigration + `', '` + relayMigration + `')`} {
		if _, err := conn.PgConn().Exec(ctx, sql).ReadAll(); err != nil {
			t.Fatalf("0083 down: %v", err)
		}
	}
}

// TestRelayMigration runs 0083 up, down and up again on a test database.
func TestRelayMigration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	body, err := migrations.FS.ReadFile(relayMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	if !numberedSQL(relayMigration) || numberedSQL(relayMigrationDown) {
		t.Fatal("0083 numbering")
	}
	d, url := openCopyTestDB(t, ctx)
	t.Cleanup(func() {
		if err := Migrate(context.Background(), url); err != nil {
			t.Errorf("restore 0083: %v", err)
		}
	})
	tables := func() (n int) {
		t.Helper()
		if err := d.pool.QueryRow(ctx, `
SELECT count(*) FROM information_schema.tables WHERE table_schema = 'app' AND table_name IN ('relays', 'relay_hosts', 'host_sessions', 'host_session_commands')`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	assertUp := func() {
		t.Helper()
		if tables() != 4 {
			t.Fatal("0083 is not up")
		}
		assertTablePrivs(t, d, ctx, "relays", true, true, false, true, []string{"google_project", "server_id", "service_account", "key_version", "ca_key", "address", "updated_at", "last_seen_at", "proven_at", "set_by"})
		assertTablePrivs(t, d, ctx, "relay_hosts", true, true, false, true, []string{"address", "port", "host_key", "last_login_at", "off_at", "off_by"})
		// Who asked, for what and how long, and the keys, are written once.
		assertTablePrivs(t, d, ctx, "host_sessions", true, true, false, false, []string{"state", "failure", "passkey", "expires_at", "answered_at", "opened_at", "ends_at", "ended_at", "ended_by", "end_reason"})
		assertTablePrivs(t, d, ctx, "host_session_commands", true, true, false, false, []string{"command", "state", "exit_code", "stdout", "stdout_tail", "stdout_cut", "stderr", "stderr_tail", "stderr_cut", "changed_at", "finished_at"})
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
	dropRelaySchema(t, ctx, conn)
	if tables() != 0 {
		t.Fatal("0083 after down")
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	assertUp()
}

type relayWorld struct {
	backupWorld
	second uuid.UUID // another host of the organization
	agent  store.OAuthGrant
}

func newRelayWorld(p parity) relayWorld {
	w := newBackupWorld(p)
	return relayWorld{backupWorld: w, second: p.enroll(w.org, nil, w.user, "relay2").ID, agent: p.grant(w.user, "relay")}
}

func (w relayWorld) is(err, want error) {
	w.t.Helper()
	if !errors.Is(err, want) {
		w.t.Fatalf("err = %v, want %v", err, want)
	}
}

func (w relayWorld) relay(hosts ...uuid.UUID) store.Relay {
	r := store.Relay{ID: uuid.New(), OrgID: w.org, GoogleProject: "p", ServerID: "1-" + w.tag, ServiceAccount: "s@p.iam", KeyVersion: "projects/p/k/1", CAKey: "ssh-ed25519 A", Address: "192.0.2.1", UpdatedAt: w.at}
	for _, id := range hosts {
		r.Hosts = append(r.Hosts, store.RelayHost{HostID: id, Address: "192.0.2.9", Port: 22, HostKey: "ssh-ed25519 H"})
	}
	return r
}

func (w relayWorld) session(host uuid.UUID, at time.Time) store.HostSession {
	_, hash, _ := secret.NewToken()
	_, key, _ := secret.NewToken()
	return store.HostSession{ID: uuid.New(), Hash: hash, OrgID: w.org, HostID: host, UserID: &w.user, Via: "mcp", GrantID: &w.agent.ID, KeyHash: key,
		Reason: "fix", Minutes: 30, CreatedAt: at, ExpiresAt: at.Add(time.Hour)}
}

func (w relayWorld) read(id uuid.UUID) store.HostSession {
	w.t.Helper()
	s, err := w.st.HostSessionByID(w.ctx, id)
	w.must(err)
	return s
}

func relayScenario(w relayWorld) {
	ctx, st := w.ctx, w.st
	_, err := st.GetRelay(ctx, w.org)
	w.is(err, store.ErrNotFound)
	w.is(st.DeleteRelay(ctx, w.org, w.at), store.ErrNotFound)
	w.is(st.TurnOffRelayHost(ctx, w.host, w.user, w.at), store.ErrNotFound)
	first, err := st.PutRelay(ctx, w.relay(w.host, w.second))
	w.must(err)
	if len(first.Hosts) != 2 || first.Hosts[0].HostName == "" || !first.CreatedAt.Equal(w.at) || first.LastSeenAt != nil {
		w.t.Fatalf("relay %+v", first)
	}
	w.must(st.SetRelaySeen(ctx, first.ID, w.at.Add(time.Second)))
	w.must(st.TurnOffRelayHost(ctx, w.host, w.user, w.at.Add(time.Second)))
	w.must(st.TurnOffRelayHost(ctx, w.host, w.user, w.at.Add(time.Minute)))

	// A new setup keeps what is off, the id and the times.
	next := w.relay(w.host)
	next.Address, next.UpdatedAt = "192.0.2.2", w.at.Add(time.Hour)
	next.Hosts[0].Port = 2222
	got, err := st.PutRelay(ctx, next)
	w.must(err)
	h, ok := got.Host(w.host)
	if got.ID != first.ID || got.Address != "192.0.2.2" || !got.CreatedAt.Equal(w.at) || !got.UpdatedAt.Equal(next.UpdatedAt) || got.LastSeenAt == nil || len(got.Hosts) != 1 ||
		!ok || h.Port != 2222 || h.OffAt == nil || !h.OffAt.Equal(w.at.Add(time.Minute)) || h.OffBy == nil || *h.OffBy != w.user {
		w.t.Fatalf("second setup %+v", got)
	}
	byServer, err := st.RelaysByServer(ctx, "1-"+w.tag)
	w.must(err)
	alone := got
	alone.Hosts = nil
	if len(byServer) != 1 || len(byServer[0].Hosts) != 0 {
		w.t.Fatalf("by server %+v", byServer)
	}
	if byServer[0].Hosts = nil; !reflect.DeepEqual(byServer[0], alone) {
		w.t.Fatalf("by server %+v, want %+v", byServer, got)
	}
	next.Hosts[0].TurnOn = true
	if got, err = st.PutRelay(ctx, next); err != nil || got.Hosts[0].OffAt != nil || got.Hosts[0].OffBy != nil || got.Hosts[0].TurnOn {
		w.t.Fatalf("turned on %+v %v", got, err)
	}

	// A host is turned on only as it was when the person was asked.
	off := func(at time.Time) *time.Time {
		w.t.Helper()
		w.must(st.TurnOffRelayHost(ctx, w.host, w.user, at))
		r, err := st.GetRelay(ctx, w.org)
		w.must(err)
		return r.Hosts[0].OffAt
	}
	w.must(st.TurnOnRelayHost(ctx, first.ID, w.host, nil)) // only the relay had it off
	asked := off(w.at)
	w.is(st.TurnOnRelayHost(ctx, first.ID, w.host, nil), store.ErrConflict)
	again := off(w.at) // in the same moment
	if !again.After(*asked) {
		w.t.Fatalf("a second Turn off left no mark: %v, %v", asked, again)
	}
	w.is(st.TurnOnRelayHost(ctx, first.ID, w.host, asked), store.ErrConflict)
	w.is(st.TurnOnRelayHost(ctx, uuid.New(), w.host, again), store.ErrConflict)
	w.is(st.TurnOnRelayHost(ctx, first.ID, w.second, nil), store.ErrConflict)
	if got, err = st.GetRelay(ctx, w.org); err != nil || got.Hosts[0].OffAt == nil {
		w.t.Fatalf("a refused turn-on counted: %+v %v", got, err)
	}
	w.must(st.TurnOnRelayHost(ctx, first.ID, w.host, again))
	if got, err = st.GetRelay(ctx, w.org); err != nil || got.Hosts[0].OffAt != nil || got.Hosts[0].OffBy != nil {
		w.t.Fatalf("still off: %+v %v", got, err)
	}

	// A host of another organization, and another relay's server.
	other := w.user2()
	_, err = st.PutRelay(ctx, w.relay(other.host))
	w.is(err, store.ErrNotFound)
	if got, _ := st.GetRelay(ctx, w.org); len(got.Hosts) != 1 || got.Hosts[0].HostID != w.host {
		w.t.Fatalf("a refused setup changed the relay: %+v", got)
	}
	theirs := w.relay(other.host)
	theirs.OrgID = other.org
	dropped, err := st.ProveRelay(ctx, first.ID, "1-"+w.tag, w.at)
	w.must(err)
	if len(dropped) != 0 {
		w.t.Fatalf("dropped %+v", dropped)
	}
	_, err = st.PutRelay(ctx, theirs)
	w.is(err, store.ErrConflict)
	theirs.ServerID = "2-" + w.tag
	_, err = st.PutRelay(ctx, theirs)
	w.must(err)
	w.must(st.DeleteRelay(ctx, w.org, w.at))
	if left, err := st.RelaysByServer(ctx, "1-"+w.tag); err != nil || len(left) != 0 {
		w.t.Fatalf("by server %+v %v", left, err)
	}
	if got, err := st.GetRelay(ctx, other.org); err != nil || len(got.Hosts) != 1 {
		w.t.Fatalf("the other relay %+v %v", got, err)
	}
}

// user2 is another person with an organization and a host of their own.
func (w relayWorld) user2() backupWorld {
	u := w.parity.user("relayb")
	org := w.parity.org(u.ID)
	return backupWorld{parity: w.parity, org: org, user: u.ID, host: w.enroll(org, nil, u.ID, "relayb").ID}
}

// relayOwnersScenario: a draft holds a server back from nobody, and who set a
// relay up stays known.
func relayOwnersScenario(w relayWorld) {
	ctx, st, server := w.ctx, w.st, "1-"+w.tag
	other := w.user2()
	mine := w.relay(w.host)
	mine.SetBy = &w.user
	a, err := st.PutRelay(ctx, mine)
	w.must(err)
	draft := w.relay(other.host)
	draft.OrgID, draft.SetBy = other.org, &other.user
	b, err := st.PutRelay(ctx, draft)
	w.must(err)
	if a.ProvenAt != nil || b.ProvenAt != nil || a.SetBy == nil || *a.SetBy != w.user || a.SetByEmail == "" {
		w.t.Fatalf("drafts %+v, %+v", a, b)
	}
	if both, err := st.RelaysByServer(ctx, server); err != nil || len(both) != 2 {
		w.t.Fatalf("by server %+v %v", both, err)
	}

	_, err = st.ProveRelay(ctx, b.ID, "9-"+w.tag, w.at)
	w.is(err, store.ErrNotFound) // it has another server by now
	dropped, err := st.ProveRelay(ctx, b.ID, server, w.at)
	w.must(err)
	if len(dropped) != 1 || dropped[0].ID != a.ID || dropped[0].OrgID != w.org {
		w.t.Fatalf("dropped %+v", dropped)
	}
	_, err = st.GetRelay(ctx, w.org)
	w.is(err, store.ErrNotFound)
	_, err = st.PutRelay(ctx, mine)
	w.is(err, store.ErrConflict)
	again, err := st.ProveRelay(ctx, b.ID, server, w.at.Add(time.Hour)) // a later connection
	w.must(err)
	if b, err = st.GetRelay(ctx, other.org); err != nil || len(again) != 0 || b.ProvenAt == nil || !b.ProvenAt.Equal(w.at) || b.LastSeenAt == nil || !b.LastSeenAt.Equal(w.at.Add(time.Hour)) {
		w.t.Fatalf("proven %+v %v, dropped %+v", b, err, again)
	}

	// The same project keeps who set it up, another one does not, and another
	// server is a draft again.
	draft.SetBy, draft.Address = &w.user, "192.0.2.77"
	if b, err = st.PutRelay(ctx, draft); err != nil || *b.SetBy != other.user || b.ProvenAt == nil {
		w.t.Fatalf("%+v %v", b, err)
	}
	draft.GoogleProject, draft.ServerID = "q", "2-"+w.tag
	if b, err = st.PutRelay(ctx, draft); err != nil || *b.SetBy != w.user || b.ProvenAt != nil {
		w.t.Fatalf("%+v %v", b, err)
	}
	_, err = st.PutRelay(ctx, mine) // the first server is free again
	w.must(err)

	left, err := st.ListLeftRelays(ctx, other.user)
	w.must(err)
	if len(left) != 1 || left[0].RelayID != b.ID || left[0].OrgID != other.org || left[0].OrgName == "" || left[0].SetBy == nil || *left[0].SetBy != w.user || left[0].Email == "" {
		w.t.Fatalf("left %+v", left)
	}
	if left, err = st.ListLeftRelays(ctx, w.user); err != nil || len(left) != 0 {
		w.t.Fatalf("left %+v %v", left, err)
	}
}

// left is the organization's left hosts as host id and time.
func (w relayWorld) left(org uuid.UUID) []store.LeftHost {
	w.t.Helper()
	got, err := w.st.ListLeftHosts(w.ctx, org)
	w.must(err)
	for i := range got {
		if got[i].Name == "" {
			w.t.Fatalf("no name: %+v", got[i])
		}
		got[i].Name, got[i].LeftAt = "", got[i].LeftAt.UTC()
	}
	return got
}

func (w relayWorld) wantLeft(org uuid.UUID, want ...store.LeftHost) {
	w.t.Helper()
	got := w.left(org)
	if len(got) != len(want) || len(want) > 0 && !reflect.DeepEqual(got, want) {
		w.t.Fatalf("left hosts %+v, want %+v", got, want)
	}
}

// leftHostsScenario: a host that stops being the relay's is listed until a
// person says that the removal block has run there.
func leftHostsScenario(w relayWorld) {
	ctx, st := w.ctx, w.st
	hour := func(n int) time.Time { return w.at.Add(time.Duration(n)*time.Hour + 123456*time.Microsecond).UTC() }
	put := func(r store.Relay, n int) store.Relay {
		w.t.Helper()
		r.UpdatedAt = hour(n)
		out, err := st.PutRelay(ctx, r)
		w.must(err)
		return out
	}
	a, b := store.LeftHost{HostID: w.host}, store.LeftHost{HostID: w.second}
	w.wantLeft(w.org)
	put(w.relay(w.host, w.second), 0)
	w.wantLeft(w.org)

	put(w.relay(w.host), 1) // one is taken out
	b.LeftAt = hour(1)
	w.wantLeft(w.org, b)
	// A refused save changes nothing.
	other := w.user2()
	refused := w.relay(w.second, other.host)
	refused.UpdatedAt = hour(2)
	_, err := st.PutRelay(ctx, refused)
	w.is(err, store.ErrNotFound)
	w.wantLeft(w.org, b)

	// Another relay in its place, with the host that had left.
	next := w.relay(w.second)
	next.ServerID, next.CAKey, next.GoogleProject = "3-"+w.tag, "ssh-ed25519 B", "q"
	put(next, 3)
	a.LeftAt = hour(3)
	w.wantLeft(w.org, a)
	w.must(st.DeleteRelay(ctx, w.org, hour(4)))
	old := b
	b.LeftAt = hour(4)
	w.wantLeft(w.org, a, b)

	// Done takes off only what was shown, and only the organization's own.
	gone, err := st.ForgetLeftHosts(ctx, other.org, []store.LeftHost{a, b})
	w.must(err)
	if len(gone) != 0 {
		w.t.Fatalf("another organization cleared %v", gone)
	}
	gone, err = st.ForgetLeftHosts(ctx, w.org, []store.LeftHost{a, old, {HostID: uuid.New(), LeftAt: hour(4)}})
	w.must(err)
	if !slices.Equal(gone, []uuid.UUID{w.host}) {
		w.t.Fatalf("cleared %v", gone)
	}
	w.wantLeft(w.org, b)

	// A draft that gives way leaves its hosts, and those of the relay that
	// takes the server do not move.
	draft := put(w.relay(w.host), 5)
	theirs := w.relay(other.host)
	theirs.OrgID = other.org
	theirs = put(theirs, 5)
	dropped, err := st.ProveRelay(ctx, theirs.ID, theirs.ServerID, hour(6))
	w.must(err)
	if len(dropped) != 1 || dropped[0].ID != draft.ID {
		w.t.Fatalf("dropped %+v", dropped)
	}
	a.LeftAt = hour(6)
	w.wantLeft(w.org, b, a)
	w.wantLeft(other.org)
}

func hostSessionScenario(w relayWorld) {
	ctx, st, at := w.ctx, w.st, w.at
	_, err := st.PutRelay(ctx, w.relay(w.host, w.second))
	w.must(err)
	a, b, c := w.session(w.host, at), w.session(w.host, at.Add(time.Second)), w.session(w.second, at.Add(2*time.Second))
	for _, s := range []store.HostSession{a, b, c} {
		w.must(st.CreateHostSession(ctx, s))
	}
	now := at.Add(time.Minute)
	if got := w.read(a.ID); got.StateAt(now) != store.RequestExpired {
		w.t.Fatalf("a replaced request is %s", got.StateAt(now))
	}
	got, err := st.GetHostSession(ctx, b.Hash)
	w.must(err)
	if got.ID != b.ID || got.StateAt(now) != store.RequestPending || got.HostName == "" || got.ClientName == "" || got.ConnectedAt == nil || got.GrantRevoked ||
		got.UserEmail == "" || got.Reason != "fix" || got.Minutes != 30 || !reflect.DeepEqual(got.KeyHash, b.KeyHash) {
		w.t.Fatalf("request %+v", got)
	}
	if got.StateAt(b.ExpiresAt) != store.RequestExpired {
		w.t.Fatal("a request does not expire")
	}
	w.is(st.StartHostSession(ctx, a.ID, w.user, now), store.ErrRequestExpired)
	w.is(st.StartHostSession(ctx, b.ID, uuid.New(), now), store.ErrNotFound)
	w.is(st.HostSessionOpened(ctx, b.ID, "f", now, now), store.ErrNotFound)
	w.is(st.EndHostSession(ctx, b.ID, nil, "asked", now), store.ErrNotFound)
	w.must(st.StartHostSession(ctx, b.ID, w.user, now))
	w.is(st.StartHostSession(ctx, b.ID, w.user, now), store.ErrRequestUsed)
	w.is(st.DeclineHostSession(ctx, b.ID, w.user, now), store.ErrRequestUsed)
	w.is(st.StartHostSession(ctx, c.ID, w.user, now), store.ErrConflict)
	_, err = st.AddHostCommand(ctx, b.ID, "id", 60, 300, now)
	w.is(err, store.ErrState)
	w.must(st.HostSessionOpened(ctx, b.ID, "SHA256:x", now, now.Add(30*time.Minute)))
	w.is(st.FailHostSession(ctx, b.ID, "unreachable"), store.ErrNotFound)
	if relay, err := st.GetRelay(ctx, w.org); err != nil || relay.Hosts == nil {
		w.t.Fatal(err)
	} else if h, _ := relay.Host(w.host); h.LastLoginAt == nil || !h.LastLoginAt.Equal(now) {
		w.t.Fatalf("last login %+v", h)
	}
	active, err := st.ListActiveHostSessions(ctx)
	w.must(err)
	found := false
	for _, s := range active {
		found = found || s.ID == b.ID && s.State == store.HostSessionOpen && s.Passkey == "SHA256:x" && s.EndsAt.Equal(now.Add(30*time.Minute))
	}
	if !found {
		w.t.Fatalf("active %+v", active)
	}

	// One command at a time.
	n, err := st.AddHostCommand(ctx, b.ID, "id", 60, 300, now)
	w.must(err)
	_, err = st.AddHostCommand(ctx, b.ID, "ls", 60, 300, now)
	w.is(err, store.ErrConflict)
	w.must(st.SetHostCommandOutput(ctx, b.ID, n, store.HostOutput{Head: "roo"}, store.HostOutput{}, now))
	exit, end := 3, now.Add(time.Second)
	done := store.HostCommand{Number: n, State: store.HostCommandDone, Exit: &exit, Stdout: store.HostOutput{Head: "root", Tail: "end", Cut: 7}, Stderr: store.HostOutput{Head: "e"}, FinishedAt: &end}
	w.must(st.FinishHostCommand(ctx, b.ID, done))
	w.is(st.FinishHostCommand(ctx, b.ID, done), store.ErrNotFound)
	w.is(st.SetHostCommandOutput(ctx, b.ID, n, store.HostOutput{}, store.HostOutput{}, now), store.ErrNotFound)
	if n, err = st.AddHostCommand(ctx, b.ID, "sleep 9", 60, 300, end); err != nil || n != 2 {
		w.t.Fatal(n, err)
	}
	w.must(st.EndHostSession(ctx, b.ID, &w.user, "asked", end))
	w.is(st.EndHostSession(ctx, b.ID, nil, "time", end), store.ErrNotFound)
	list, more, err := st.ListHostCommands(ctx, b.ID, time.Time{}, 1)
	w.must(err)
	if more || len(list) != 2 || list[0].State != store.HostCommandDone || *list[0].Exit != 3 || list[0].Stdout != done.Stdout || list[0].Stderr != done.Stderr || list[0].Command != "id" ||
		list[1].State != store.HostCommandUnknown || list[1].Exit != nil || list[1].FinishedAt == nil {
		w.t.Fatalf("commands %+v", list)
	}
	if got, _, err := st.ListHostCommands(ctx, b.ID, end.Add(time.Microsecond), 1); err != nil || len(got) != 0 {
		w.t.Fatalf("changed later %+v %v", got, err)
	}
	if got, _, err := st.ListHostCommands(ctx, b.ID, end, 1); err != nil || len(got) != 2 {
		w.t.Fatalf("changed since %+v %v", got, err)
	}
	if s := w.read(b.ID); s.State != store.HostSessionEnded || s.EndReason != "asked" || s.EndedBy == nil || *s.EndedBy != w.user {
		w.t.Fatalf("ended %+v", s)
	}
	_, err = st.AddHostCommand(ctx, b.ID, "id", 60, 300, end)
	w.is(err, store.ErrState)

	// The next one may start, and fail.
	w.must(st.StartHostSession(ctx, c.ID, w.user, now))
	w.must(st.FailHostSession(ctx, c.ID, "host_key_mismatch"))
	if s := w.read(c.ID); s.State != store.HostSessionFailed || s.Failure != "host_key_mismatch" {
		w.t.Fatalf("failed %+v", s)
	}
	d := w.session(w.host, at.Add(3*time.Second))
	w.must(st.CreateHostSession(ctx, d))
	w.must(st.DeclineHostSession(ctx, d.ID, w.user, now))
	if got, err := st.ListHostSessions(ctx, w.host, 5); err != nil || len(got) != 1 || got[0].ID != b.ID {
		w.t.Fatalf("list %+v %v", got, err)
	}

	// One command alone, and a long log in parts by the size of its texts.
	for number, want := range map[int]string{0: "sleep 9", 1: "id", 2: "sleep 9"} {
		if got, err := st.GetHostCommand(ctx, b.ID, number); err != nil || got.Command != want {
			w.t.Fatalf("command %d: %+v %v", number, got, err)
		}
	}
	_, err = st.GetHostCommand(ctx, b.ID, 3)
	w.is(err, store.ErrNotFound)
	_, err = st.GetHostCommand(ctx, d.ID, 0)
	w.is(err, store.ErrNotFound)
	long := w.session(w.host, at.Add(3500*time.Millisecond))
	w.must(st.CreateHostSession(ctx, long))
	w.must(st.StartHostSession(ctx, long.ID, w.user, now))
	w.must(st.HostSessionOpened(ctx, long.ID, "SHA256:x", now, now.Add(30*time.Minute)))
	for i := 1; i <= 4; i++ { // 10 bytes each: the texts count in bytes, not in letters
		at := now.Add(time.Duration(i) * time.Second)
		n, err := st.AddHostCommand(ctx, long.ID, "id", 60, 300, at)
		w.must(err)
		w.must(st.FinishHostCommand(ctx, long.ID, store.HostCommand{Number: n, State: store.HostCommandDone, Exit: &exit,
			Stdout: store.HostOutput{Head: "é", Tail: "ab"}, Stderr: store.HostOutput{Head: "é", Tail: "ab"}, FinishedAt: &at}))
	}
	for _, c := range []struct {
		since time.Time
		max   int
		want  []int
		more  bool
	}{
		{time.Time{}, 40, []int{1, 2, 3, 4}, false},
		{time.Time{}, 39, []int{1, 2, 3}, true},
		{time.Time{}, 1, []int{1, 2}, true},
		{now.Add(2 * time.Second), 1, []int{2, 3}, true},
		{now.Add(3 * time.Second), 1, []int{3, 4}, false},
	} {
		got, more, err := st.ListHostCommands(ctx, long.ID, c.since, c.max)
		w.must(err)
		numbers := []int{}
		for _, one := range got {
			numbers = append(numbers, one.Number)
		}
		if more != c.more || !slices.Equal(numbers, c.want) {
			w.t.Fatalf("since %v, %d bytes: %v %v", c.since, c.max, numbers, more)
		}
	}
	w.must(st.EndHostSession(ctx, long.ID, nil, "time", end))

	// The texts go after a while, the rest stays.
	w.must(st.ForgetHostCommands(ctx, end))
	list, _, err = st.ListHostCommands(ctx, b.ID, time.Time{}, 1)
	w.must(err)
	if list[0].Command != "" || list[0].Stdout != (store.HostOutput{Cut: 7}) || list[0].Stderr != (store.HostOutput{}) || *list[0].Exit != 3 || list[1].Command != "sleep 9" {
		w.t.Fatalf("after forget %+v", list)
	}

	// A request falls with the agent's connection.
	e := w.session(w.host, at.Add(4*time.Second))
	w.must(st.CreateHostSession(ctx, e))
	w.must(st.RevokeUserGrant(ctx, w.user, w.agent.ID, now))
	if s := w.read(e.ID); !s.GrantRevoked || s.StateAt(now) != store.RequestExpired {
		w.t.Fatalf("after the connection went: %+v", s)
	}
	w.is(st.StartHostSession(ctx, e.ID, w.user, now), store.ErrRequestExpired)
}

// terminalScenario is a session that the person asked for in the console, and
// the console session it depends on.
func terminalScenario(w relayWorld) {
	ctx, st, at := w.ctx, w.st, w.at
	_, err := st.PutRelay(ctx, w.relay(w.host))
	w.must(err)
	in := w.session(w.host, at)
	in.Via, in.GrantID = "console", nil
	w.must(st.CreateHostSession(ctx, in))
	if got := w.read(in.ID); !got.Terminal() || got.Kind() != "terminal" || got.StateAt(at) != store.RequestPending || got.GrantID != nil || got.ClientName != "" {
		w.t.Fatalf("terminal %+v", got)
	}
	w.must(st.StartHostSession(ctx, in.ID, w.user, at))
	w.must(st.EndHostSession(ctx, in.ID, nil, "away", at))

	_, hash, err := secret.NewToken()
	w.must(err)
	sess, err := st.CreateSession(ctx, w.user, hash, store.KindConsole, at.Add(time.Hour), at)
	w.must(err)
	lives := func(at time.Time, want bool) {
		w.t.Helper()
		got, err := st.SessionLives(ctx, sess.ID, at)
		w.must(err)
		if got != want {
			w.t.Fatalf("the session lives: %v, want %v", got, want)
		}
	}
	lives(at, true)
	lives(at.Add(time.Hour), false)
	w.must(st.DeleteSession(ctx, sess.ID))
	lives(at, false)
}

func TestParityTerminal(t *testing.T) {
	runParity(t, func(p parity) { terminalScenario(newRelayWorld(p)) })
}

func TestParityRelay(t *testing.T) {
	runParity(t, func(p parity) { relayScenario(newRelayWorld(p)) })
	runParity(t, func(p parity) { relayOwnersScenario(newRelayWorld(p)) })
	runParity(t, func(p parity) { leftHostsScenario(newRelayWorld(p)) })
}

func TestParityHostSessions(t *testing.T) {
	runParity(t, func(p parity) { hostSessionScenario(newRelayWorld(p)) })
}

// TestRelayAsAPIRole runs the scenarios through a deploybot_api login, so a
// missing grant fails here.
func TestRelayAsAPIRole(t *testing.T) {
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
	for _, scenario := range []func(relayWorld){relayScenario, relayOwnersScenario, leftHostsScenario, hostSessionScenario, terminalScenario} {
		w := newRelayWorld(parity{t: t, st: d, ctx: ctx, at: time.Now().UTC().Truncate(time.Second), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]})
		w.st = api
		scenario(w)
	}
}

// TestRelayOwnersMigration runs 0093 down and up again over a relay that was
// there before.
func TestRelayOwnersMigration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	body, err := migrations.FS.ReadFile(relayOwnersMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	if !numberedSQL(relayOwnersMigration) || numberedSQL(relayOwnersMigrationDown) {
		t.Fatal("0093 numbering")
	}
	down, err := migrations.FS.ReadFile(relayOwnersMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	d, url := openCopyTestDB(t, ctx)
	t.Cleanup(func() {
		if err := Migrate(context.Background(), url); err != nil {
			t.Errorf("restore 0093: %v", err)
		}
	})
	w := newRelayWorld(parity{t: t, st: d, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]})
	other := w.user2()
	mine, theirs := w.relay(w.host), w.relay(other.host)
	theirs.OrgID = other.org
	_, err = d.PutRelay(ctx, mine)
	w.must(err)
	_, err = d.PutRelay(ctx, theirs)
	w.must(err)

	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(down)).ReadAll(); err == nil {
		t.Fatal("down with two relays of one server")
	}
	if _, err := conn.Exec(ctx, `ROLLBACK`); err != nil {
		t.Fatal(err)
	}
	w.must(d.DeleteRelay(ctx, other.org, w.at))
	for _, sql := range []string{string(down), `DELETE FROM app.schema_migrations WHERE name = '` + relayOwnersMigration + `'`} {
		if _, err := conn.PgConn().Exec(ctx, sql).ReadAll(); err != nil {
			t.Fatalf("0093 down: %v", err)
		}
	}
	w.must(Migrate(ctx, url))
	got, err := d.GetRelay(ctx, w.org)
	w.must(err)
	if got.ProvenAt == nil || !got.ProvenAt.Equal(got.CreatedAt) || got.SetBy == nil || *got.SetBy != w.user {
		t.Fatalf("after 0093 %+v", got)
	}
}

// TestRelayLeftMigration runs 0095 up, down and up again, and a host that is
// gone from Deploybot, or its organization, with a row.
func TestRelayLeftMigration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	body, err := migrations.FS.ReadFile(relayLeftMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	if !numberedSQL(relayLeftMigration) || numberedSQL(relayLeftMigrationDown) {
		t.Fatal("0095 numbering")
	}
	down, err := migrations.FS.ReadFile(relayLeftMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	d, url := openCopyTestDB(t, ctx)
	t.Cleanup(func() {
		if err := Migrate(context.Background(), url); err != nil {
			t.Errorf("restore 0095: %v", err)
		}
	})
	assertTablePrivs(t, d, ctx, "relay_left_hosts", true, true, false, true, []string{"left_at"})

	w := newRelayWorld(parity{t: t, st: d, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]})
	_, err = d.PutRelay(ctx, w.relay(w.host, w.second))
	w.must(err)
	w.must(d.DeleteRelay(ctx, w.org, w.at))
	if _, err := d.pool.Exec(ctx, `UPDATE app.hosts SET revoked_at = $2, archived_at = $2 WHERE id = $1::uuid`, w.host.String(), w.at); err != nil {
		t.Fatal(err)
	}
	if got := w.left(w.org); len(got) != 2 {
		t.Fatalf("a removed host is not listed: %+v", got)
	}

	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{string(down), `DELETE FROM app.schema_migrations WHERE name = '` + relayLeftMigration + `'`} {
		if _, err := conn.PgConn().Exec(ctx, sql).ReadAll(); err != nil {
			t.Fatalf("0095 down: %v", err)
		}
	}
	w.must(Migrate(ctx, url))
	w.wantLeft(w.org)
}
