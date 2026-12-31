package db

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

// An agent takes back a link it made (api-v1 v1.148, migration 0090).

const (
	withdrawMigration = "0090_withdraw_requests.sql"
	withdrawDown      = "0090_withdraw_requests.down.sql"
)

// withdrawWorld holds one open request of every type, by its type.
type withdrawWorld struct {
	sqlWorld
	open map[string][]byte
}

func (w withdrawWorld) meta(ttl time.Duration) store.RequestMeta {
	return store.RequestMeta{UserID: w.user, ProjectID: w.project, Reason: "why", CreatedAt: w.at, ExpiresAt: w.at.Add(ttl)}
}

func newWithdrawWorld(p parity) withdrawWorld {
	w := withdrawWorld{sqlWorld: newSQLWorld(p), open: map[string][]byte{}}
	second := p.enroll(w.org, nil, w.user, "wd2").ID
	source := p.project(w.org, w.user, "wdsrc").ID
	add := func(kind string, create func(hash []byte) error) {
		w.t.Helper()
		_, hash, err := secret.NewToken()
		w.must(err)
		if err := create(hash); err != nil {
			w.t.Fatalf("%s: %v", kind, err)
		}
		w.open[kind] = hash
	}
	st, ctx := w.st, w.ctx
	no := false
	for _, set := range []struct {
		project uuid.UUID
		name    string
	}{{w.project, "app"}, {w.project, "dst"}, {source, "src"}} {
		_, _, err := st.PutEnvKey(ctx, set.project, set.name, store.EnvKeyPut{Key: "ID", Secret: &no, Plain: "x"}, w.user, w.at)
		w.must(err)
	}
	add("value", func(h []byte) error {
		return st.CreateValueRequest(ctx, h, store.ValueRequest{RequestMeta: w.meta(store.RequestTTL), Set: "app", Key: "K"})
	})
	add("file", func(h []byte) error {
		return st.CreateFileRequest(ctx, h, store.FileRequest{RequestMeta: w.meta(store.RequestTTL), Name: "a.txt"})
	})
	add("connect", func(h []byte) error {
		return st.CreateConnectRequest(ctx, h, store.ConnectRequest{RequestMeta: w.meta(store.RequestTTL)})
	})
	add("copy", func(h []byte) error {
		return st.CreateCopyRequest(ctx, h, copyRow(w.user, source, "src", w.project, "dst", w.at, "ID>NEW"))
	})
	add("database", func(h []byte) error {
		return st.CreateDatabaseRequest(ctx, h, store.DatabaseRequest{RequestMeta: w.meta(store.DatabaseRequestTTL), Kind: store.DatabaseRequestSetup, Name: "asked", Settings: w.db.DatabaseSettings})
	})
	add("restore", func(h []byte) error {
		return st.CreateDatabaseRequest(ctx, h, store.DatabaseRequest{RequestMeta: w.meta(store.DatabaseRequestTTL), Kind: store.DatabaseRequestRestore, Name: "main", Restore: &store.DatabaseRestore{RunID: uuid.New()}})
	})
	add("move", func(h []byte) error {
		return st.CreateDatabaseRequest(ctx, h, store.DatabaseRequest{RequestMeta: w.meta(store.DatabaseRequestTTL), Kind: store.DatabaseRequestMove, Name: "moved", Move: &store.DatabaseMoveAsk{SourceID: w.db.ID, Mode: store.MoveRehearsal}})
	})
	add("volume_copy", func(h []byte) error {
		return st.CreateVolumeCopyRequest(ctx, h, store.VolumeCopyRequest{RequestMeta: w.meta(24 * time.Hour),
			VolumeCopyAsk: store.VolumeCopyAsk{Entry: "web", Volume: "data", ToVolume: "data2", FromHostID: w.host, ToHostID: second, Mode: store.VolumeCopyFinal}})
	})
	add("setup", func(h []byte) error {
		return st.CreateSetupRequest(ctx, h, setupRow(w.user, w.org, "wd-"+p.tag, nil, w.at))
	})
	add("removal", func(h []byte) error {
		return st.CreateRemovalRequest(ctx, h, removalRow(w.user, w.org, w.at, uuid.New()))
	})
	machine, _ := p.openEnroll("192.0.2.90", "wd", w.at)
	add("host_approval", func(h []byte) error {
		_, err := st.CreateHostApproval(ctx, h, approvalRow(w.user, w.org, nil, w.at, machine))
		return err
	})
	p.protect(w.project, true)
	add("unlock", func(h []byte) error {
		return st.CreateUnlockRequest(ctx, h, store.UnlockRequest{RequestMeta: w.meta(store.UnlockRequestTTL), GrantID: w.agent.ID})
	})
	w.open["sql_access"] = w.request(store.SQLRequestAccess, "", w.agent.ID, w.at)
	w.open["sql_change"] = w.request(store.SQLRequestChange, "DELETE FROM t", w.agent.ID, w.at)
	relay := relayWorld{backupWorld: w.backupWorld, second: second, agent: w.agent}
	_, err := st.PutRelay(ctx, relay.relay(w.host, second))
	w.must(err)
	sess := relay.session(w.host, w.at)
	w.must(st.CreateHostSession(ctx, sess))
	w.open["host_session"] = sess.Hash
	command := relay.command(w.host, w.at)
	w.must(st.CreateOwnCommand(ctx, command))
	w.open["host_command"] = command.Hash
	return w
}

// declines is the person's decline of each type.
func (w withdrawWorld) decline(kind string, hash []byte, at time.Time) error {
	st := w.st
	switch kind {
	case "value":
		return st.DeclineValueRequest(w.ctx, hash, w.user, at)
	case "file":
		return st.DeclineFileRequest(w.ctx, hash, w.user, at)
	case "connect":
		return st.DeclineConnectRequest(w.ctx, hash, w.user, at)
	case "copy":
		return st.DeclineCopyRequest(w.ctx, hash, w.user, at)
	case "database", "restore", "move":
		return st.DeclineDatabaseRequest(w.ctx, hash, w.user, at)
	case "volume_copy":
		return st.DeclineVolumeCopyRequest(w.ctx, hash, w.user, at)
	case "setup":
		return st.DeclineSetupRequest(w.ctx, hash, w.user, at)
	case "removal":
		return st.DeclineRemovalRequest(w.ctx, hash, w.user, at)
	case "host_approval":
		return st.DeclineHostApproval(w.ctx, hash, w.user, at)
	case "unlock":
		return st.DeclineUnlockRequest(w.ctx, hash, w.user, at)
	case "sql_access", "sql_change":
		return st.DeclineSQLRequest(w.ctx, hash, w.user, at)
	case "host_session":
		sess, err := st.GetHostSession(w.ctx, hash)
		w.must(err)
		return st.DeclineHostSession(w.ctx, sess.ID, w.user, at)
	case "host_command":
		c, err := st.GetOwnCommand(w.ctx, hash)
		w.must(err)
		return st.DeclineOwnCommand(w.ctx, c.ID, w.user, at)
	}
	w.t.Fatalf("no decline for %s", kind)
	return nil
}

func ptrIs(id *uuid.UUID, want uuid.UUID) bool { return id != nil && *id == want }

func withdrawScenario(w withdrawWorld) {
	t, now := w.t, w.at.Add(time.Second)
	if len(w.open) != 16 {
		t.Fatalf("%d types", len(w.open))
	}
	for kind, hash := range w.open {
		if _, err := w.st.WithdrawRequest(w.ctx, hash, uuid.New(), now); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("%s of another person: %v", kind, err)
		}
		got, err := w.st.WithdrawRequest(w.ctx, hash, w.user, now)
		if err != nil || got.Type != kind || got.State != store.RequestWithdrawn || !got.Withdrawn {
			t.Fatalf("%s: %+v %v", kind, got, err)
		}
		switch kind {
		case "setup", "removal", "host_approval":
			if !ptrIs(got.OrgID, w.org) || got.ProjectID != nil || got.HostID != nil {
				t.Fatalf("%s is about %+v", kind, got)
			}
		case "host_session", "host_command":
			if !ptrIs(got.OrgID, w.org) || !ptrIs(got.HostID, w.host) || got.ProjectID != nil {
				t.Fatalf("%s is about %+v", kind, got)
			}
		default:
			if !ptrIs(got.ProjectID, w.project) || got.OrgID != nil || got.HostID != nil {
				t.Fatalf("%s is about %+v", kind, got)
			}
		}
		got, err = w.st.WithdrawRequest(w.ctx, hash, w.user, now)
		if err != nil || got.State != store.RequestWithdrawn || got.Withdrawn {
			t.Fatalf("%s again: %+v %v", kind, got, err)
		}
		if err := w.decline(kind, hash, now); !errors.Is(err, store.ErrRequestWithdrawn) {
			t.Fatalf("%s declined after it: %v", kind, err)
		}
	}
	open, err := w.st.ListOpenRequests(w.ctx, w.user, now, 60)
	if err != nil || len(open) != 0 {
		t.Fatalf("open %+v %v", open, err)
	}
	if list, err := w.st.ListHostSessions(w.ctx, w.host, 10); err != nil || len(list) != 0 {
		t.Fatalf("host sessions %+v %v", list, err)
	}
	if _, err := w.st.ApproveUnlockRequest(w.ctx, w.open["unlock"], w.user, now); !errors.Is(err, store.ErrRequestWithdrawn) {
		t.Fatalf("unlock approved after it: %v", err)
	}
	if _, err := w.st.WithdrawRequest(w.ctx, []byte("nothing"), w.user, now); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}

// withdrawClosedScenario: a declined and an expired request answer with
// their state, and an answered one is not taken back.
func withdrawClosedScenario(w withdrawWorld) {
	t, now := w.t, w.at.Add(time.Second)
	approved := map[string]func(hash []byte) error{
		"unlock":     func(h []byte) error { _, err := w.st.ApproveUnlockRequest(w.ctx, h, w.user, now); return err },
		"sql_access": func(h []byte) error { _, err := w.st.ApproveSQLAccess(w.ctx, h, w.user, now); return err },
		"removal":    func(h []byte) error { return w.st.ApproveRemovalRequest(w.ctx, h, w.user, []store.RemovalItem{}, now) },
		"host_session": func(h []byte) error {
			sess, err := w.st.GetHostSession(w.ctx, h)
			w.must(err)
			return w.st.StartHostSession(w.ctx, sess.ID, w.user, now)
		},
		"host_command": func(h []byte) error {
			c, err := w.st.GetOwnCommand(w.ctx, h)
			w.must(err)
			return w.st.StartOwnCommand(w.ctx, c.ID, w.user, now)
		},
	}
	for kind, hash := range w.open {
		got, err := w.st.WithdrawRequest(w.ctx, hash, w.user, w.at.Add(48*time.Hour))
		if err != nil || got.State != store.RequestExpired || got.Withdrawn {
			t.Fatalf("%s expired: %+v %v", kind, got, err)
		}
		if approve := approved[kind]; approve != nil {
			w.must(approve(hash))
			got, err = w.st.WithdrawRequest(w.ctx, hash, w.user, now)
			if !errors.Is(err, store.ErrRequestUsed) || got.Type != kind || got.State == "" || got.State == store.RequestWithdrawn {
				t.Fatalf("%s approved: %+v %v", kind, got, err)
			}
			continue
		}
		w.must(w.decline(kind, hash, now))
		got, err = w.st.WithdrawRequest(w.ctx, hash, w.user, now)
		if err != nil || got.State != store.RequestDeclined || got.Withdrawn {
			t.Fatalf("%s declined: %+v %v", kind, got, err)
		}
	}
}

// withdrawRaceScenario approves and takes back one request at the same time:
// one of the two counts, and the other is told so.
func withdrawRaceScenario(w withdrawWorld) {
	for i := range 20 {
		hash, err := w.unlock(w.user, w.project, w.agent.ID, w.at.Add(time.Duration(i)*time.Second))
		w.must(err)
		now := w.at.Add(time.Duration(i) * time.Second)
		var wg sync.WaitGroup
		var approveErr, withdrawErr error
		wg.Add(2)
		go func() { defer wg.Done(); _, approveErr = w.st.ApproveUnlockRequest(w.ctx, hash, w.user, now) }()
		go func() { defer wg.Done(); _, withdrawErr = w.st.WithdrawRequest(w.ctx, hash, w.user, now) }()
		wg.Wait()
		approved := approveErr == nil && errors.Is(withdrawErr, store.ErrRequestUsed)
		withdrawn := withdrawErr == nil && errors.Is(approveErr, store.ErrRequestWithdrawn)
		if approved == withdrawn {
			w.t.Fatalf("approve %v, withdraw %v", approveErr, withdrawErr)
		}
	}
}

var withdrawScenarios = map[string]func(withdrawWorld){"every type": withdrawScenario, "closed": withdrawClosedScenario, "race": withdrawRaceScenario}

func TestParityWithdrawRequest(t *testing.T) {
	for name, scenario := range withdrawScenarios {
		t.Run(name, func(t *testing.T) { runParity(t, func(p parity) { scenario(newWithdrawWorld(p)) }) })
	}
}

// TestWithdrawAsAPIRole withdraws through a deploybot_api login, so a missing
// grant fails here.
func TestWithdrawAsAPIRole(t *testing.T) {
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
	for name, scenario := range withdrawScenarios {
		t.Run(name, func(t *testing.T) {
			w := newWithdrawWorld(parity{t: t, st: d, ctx: ctx, at: time.Now().UTC().Truncate(time.Second), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]})
			w.st = api
			scenario(w)
		})
	}
}

// TestWithdrawTables compares the list of WithdrawRequest with the schema: a
// table whose rows are found by a link's hash and wait for an answer belongs
// in it, so a new kind of link cannot be forgotten.
func TestWithdrawTables(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, _ := openCopyTestDB(t, ctx)
	rows, err := d.pool.Query(ctx, `
SELECT c.conrelid::regclass::text, pg_get_constraintdef(c.oid) LIKE '%''withdrawn''%'
FROM pg_constraint AS c
JOIN information_schema.columns AS col ON col.table_schema = 'app' AND 'app.' || col.table_name = c.conrelid::regclass::text AND col.column_name = 'id_hash'
WHERE c.contype = 'c' AND c.connamespace = 'app'::regnamespace AND c.conname LIKE '%_state_chk'
  AND pg_get_constraintdef(c.oid) LIKE '%''pending''%' AND pg_get_constraintdef(c.oid) LIKE '%''declined''%'
ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	var have []string
	var table string
	var ok bool
	if _, err := pgx.ForEachRow(rows, []any{&table, &ok}, func() error {
		have = append(have, strings.TrimPrefix(table, "app."))
		if !ok {
			t.Errorf("%s does not take the state withdrawn", table)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, w := range withdrawTables {
		want = append(want, w.table)
	}
	slices.Sort(have)
	slices.Sort(want)
	if !slices.Equal(have, want) {
		t.Fatalf("tables of requests\n%v\nin withdrawTables\n%v", have, want)
	}
}

// TestWithdrawMigration runs 0090 down and up again: a request that was
// taken back reads declined after the down script.
func TestWithdrawMigration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, url := openCopyTestDB(t, ctx)
	lockMigrations(t)
	body, err := migrations.FS.ReadFile(withdrawMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	if stmts := splitSQL(string(body)); len(stmts) != len(withdrawTables)-1 || !numberedSQL(withdrawMigration) || numberedSQL(withdrawDown) {
		t.Fatalf("0090 splits into %d statements, want %d", len(stmts), len(withdrawTables)-1)
	}
	w := newWithdrawWorld(parity{t: t, st: d, ctx: ctx, at: time.Now().UTC().Truncate(time.Second), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]})
	delete(w.open, "host_command") // its table takes the state from the start (0087)
	for kind, hash := range w.open {
		if _, err := d.WithdrawRequest(ctx, hash, w.user, w.at.Add(time.Second)); err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	t.Cleanup(func() {
		if err := Migrate(context.Background(), url); err != nil {
			t.Errorf("restore 0090: %v", err)
		}
	})
	down, err := migrations.FS.ReadFile(withdrawDown)
	if err != nil || !strings.Contains(string(down), "DELETE FROM app.schema_migrations WHERE name = '"+withdrawMigration+"'") {
		t.Fatalf("0090 down script: %v", err)
	}
	for _, sql := range []string{`SET ROLE deploybot_owner`, string(down), `DELETE FROM app.schema_migrations WHERE name = '` + withdrawMigration + `'`} {
		if _, err := conn.PgConn().Exec(ctx, sql).ReadAll(); err != nil {
			t.Fatalf("0090 down: %v", err)
		}
	}
	for kind, hash := range w.open {
		got, err := d.WithdrawRequest(ctx, hash, w.user, w.at.Add(time.Second))
		if err != nil || got.State != store.RequestDeclined {
			t.Fatalf("%s after down: %+v %v", kind, got, err)
		}
	}
	for _, table := range withdrawTables {
		if table.table == "host_commands" {
			continue
		}
		if _, err := d.pool.Exec(ctx, `UPDATE app.`+table.table+` SET state = 'withdrawn'`); err == nil {
			t.Fatalf("%s still takes withdrawn after down", table.table)
		}
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	for _, sql := range splitSQL(string(body)) { // it may run twice
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatalf("0090 again: %v", err)
		}
	}
}
