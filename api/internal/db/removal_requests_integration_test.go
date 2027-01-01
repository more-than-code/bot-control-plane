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
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

// Removal requests (api-v1 v1.101, migration 0062).

const removalMigration = "0062_removal_requests.sql"

// removalUpdateCols are the columns deploybot_api may update.
var removalUpdateCols = []string{"done_at", "expires_at", "items", "state"}

func TestRemovalRequestsMigrationText(t *testing.T) {
	if !numberedSQL(removalMigration) || numberedSQL("0062_removal_requests.down.sql") {
		t.Fatal("0062 numbering")
	}
	body, err := migrations.FS.ReadFile(removalMigration)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	for _, want := range []string{
		"CREATE TABLE app.removal_requests",
		"REFERENCES app.users (id) ON DELETE CASCADE",
		"REFERENCES app.orgs (id) ON DELETE CASCADE",
		"CHECK (state IN ('pending', 'approved', 'declined'))",
		"GRANT SELECT, INSERT, DELETE ON TABLE app.removal_requests TO deploybot_api",
		"GRANT UPDATE (items, state, done_at, expires_at) ON TABLE app.removal_requests TO deploybot_api",
		"CREATE INDEX removal_requests_open_idx",
		"CREATE INDEX removal_requests_expires_idx",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("0062 missing %s", want)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	// The table, two indexes, the revoke and two grants.
	if stmts := splitSQL(text); len(stmts) != 6 {
		t.Fatalf("0062 splits into %d statements, want 6", len(stmts))
	}
	down, err := migrations.FS.ReadFile("0062_removal_requests.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	downText := string(down)
	if !strings.Contains(downText, "DELETE FROM app.schema_migrations WHERE name = '"+removalMigration+"'") ||
		!strings.Contains(downText, "DROP TABLE IF EXISTS app.removal_requests;") ||
		!strings.Contains(downText, "\nBEGIN;") || !strings.HasSuffix(strings.TrimSpace(downText), "COMMIT;") {
		t.Fatal("down script")
	}
}

// TestRemovalRequestsMigration runs 0062 up, down, and up again on a test database.
func TestRemovalRequestsMigration(t *testing.T) {
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	t.Cleanup(func() { restoreRemovalRequests(url) })
	d, err := Open(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer d.Close()
	if !onTestDatabase(ctx, d) {
		t.Fatal("refusing a database that is not deploybot_test or deploybot_test_*")
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	assertRemovalTable(t, d, ctx, true)
	assertTablePrivs(t, d, ctx, "removal_requests", true, true, false, true, removalUpdateCols)

	// The CHECKs refuse a stored expired state and a pending row with done_at.
	at := time.Now().UTC().Truncate(time.Second)
	tag := strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	owner := catalogUser(t, d, ctx, "rr-mig-"+tag, at)
	home := catalogProject(t, d, ctx, owner.ID, "RRMig", "rrmig"+tag, at)
	_, hash, _ := secret.NewToken()
	if err := d.CreateRemovalRequest(ctx, hash, removalRow(owner.ID, home.OrgID, at, uuid.New())); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `UPDATE app.removal_requests SET state = 'expired' WHERE id_hash = $1`, hash); !checkViolation(err) {
		t.Fatalf("stored expired %v", err)
	}
	if _, err := d.pool.Exec(ctx, `UPDATE app.removal_requests SET done_at = now() WHERE id_hash = $1`, hash); !checkViolation(err) {
		t.Fatalf("pending done_at %v", err)
	}

	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	down, err := migrations.FS.ReadFile("0062_removal_requests.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	dropAssistantRequests(t, ctx, conn) // 0094 changed the table
	for _, stmt := range splitSQL(string(down)) {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("down: %v", err)
		}
	}
	assertRemovalTable(t, d, ctx, false)
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name IN ('`+withdrawMigration+`', '`+removalMigration+`')`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("restore migrate: %v", err)
	}
	assertRemovalTable(t, d, ctx, true)
	assertTablePrivs(t, d, ctx, "removal_requests", true, true, false, true, removalUpdateCols)
}

func assertRemovalTable(t *testing.T, d *DB, ctx context.Context, applied bool) {
	t.Helper()
	var table *string
	if err := d.pool.QueryRow(ctx, `SELECT to_regclass('app.removal_requests')::text`).Scan(&table); err != nil {
		t.Fatal(err)
	}
	if applied != (table != nil) {
		t.Fatalf("0062 applied %v, table %v", applied, table)
	}
}

// restoreRemovalRequests re-applies 0062 when a failed run left it rolled back.
func restoreRemovalRequests(url string) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, err := Open(ctx, url)
	if err != nil {
		return
	}
	defer d.Close()
	if !onTestDatabase(ctx, d) {
		return
	}
	var table *string
	if err := d.pool.QueryRow(ctx, `SELECT to_regclass('app.removal_requests')::text`).Scan(&table); err != nil || table != nil {
		return
	}
	if _, err := d.pool.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name IN ('`+withdrawMigration+`', '`+removalMigration+`')`); err != nil {
		return
	}
	_ = Migrate(ctx, url)
}

// removalRow is a pending request for hosts.
func removalRow(user, org uuid.UUID, at time.Time, hosts ...uuid.UUID) store.RemovalRequest {
	r := store.RemovalRequest{
		RequestMeta: store.RequestMeta{UserID: user, Reason: "why", CreatedAt: at, ExpiresAt: at.Add(store.RemovalRequestTTL)},
		OrgID:       org,
	}
	for i, id := range hosts {
		r.Items = append(r.Items, store.RemovalItem{Kind: store.RemovalHost, ID: id, Name: "rr-" + string(rune('a'+i)), State: store.RemovalProposed})
	}
	return r
}

// TestParityRemovalRequests: create, replace per org, the open limit,
// approve, decline, prune and the open-requests list, in both stores.
func TestParityRemovalRequests(t *testing.T) {
	runParity(t, func(p parity) {
		t := p.t
		owner, other := p.user("rro"), p.user("rrx")
		org := p.org(owner.ID)
		newOrg := func(slug string) uuid.UUID {
			t.Helper()
			// A new owner each time: one person owns only so many.
			o, err := p.st.CreateOrg(p.ctx, p.user(slug).ID, slug, slug+"-"+p.tag, "", p.at)
			if err != nil {
				t.Fatal(err)
			}
			return o.ID
		}
		create := func(user, org uuid.UUID, at time.Time) ([]byte, error) {
			_, hash, _ := secret.NewToken()
			return hash, p.st.CreateRemovalRequest(p.ctx, hash, removalRow(user, org, at, uuid.New(), uuid.New()))
		}
		mustCreate := func(org uuid.UUID) []byte {
			t.Helper()
			h, err := create(owner.ID, org, p.at)
			if err != nil {
				t.Fatal(err)
			}
			return h
		}
		h := mustCreate(org)
		got, err := p.st.GetRemovalRequest(p.ctx, h)
		if err != nil || got.UserID != owner.ID || got.OrgID != org || got.Reason != "why" || got.State != store.RequestPending || got.DoneAt != nil ||
			len(got.Items) != 2 || got.Items[1].Name != "rr-b" || !got.ExpiresAt.Equal(p.at.Add(store.RemovalRequestTTL)) {
			t.Fatalf("get %#v %v", got, err)
		}
		if _, err := p.st.GetRemovalRequest(p.ctx, secret.Hash("unknown")); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("unknown %v", err)
		}
		// The same org replaces; another org is another subject.
		second := newOrg("rr2")
		h2 := mustCreate(org)
		h3 := mustCreate(second)
		if r, _ := p.st.GetRemovalRequest(p.ctx, h); r.StateAt(p.at) != store.RequestExpired {
			t.Fatal("not replaced")
		}
		if r, _ := p.st.GetRemovalRequest(p.ctx, h2); r.StateAt(p.at) != store.RequestPending {
			t.Fatal("replaced another org's request")
		}
		list, err := p.st.ListOpenRequests(p.ctx, owner.ID, p.at, 60)
		if err != nil {
			t.Fatal(err)
		}
		open := 0
		for _, r := range list {
			if r.Type == store.RequestTypeRemoval {
				open++
				if r.ProjectID != uuid.Nil || r.ProjectName == "" || r.Subject != "rr-a, rr-b" {
					t.Fatalf("open %+v", r)
				}
			}
		}
		if open != 2 {
			t.Fatalf("open %d", open)
		}

		// Approve: only the requester, once, also just after the expiry.
		items := got.Items
		items[0].State = store.RemovalDone
		items[1].State, items[1].ErrorCode, items[1].Message = store.RemovalRefused, "online", "rr-b is online"
		late := p.at.Add(store.RemovalRequestTTL + time.Second)
		if err := p.st.ApproveRemovalRequest(p.ctx, h2, other.ID, items, p.at); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("other approve %v", err)
		}
		if err := p.st.ApproveRemovalRequest(p.ctx, h2, owner.ID, items, late); err != nil {
			t.Fatal(err)
		}
		if r, _ := p.st.GetRemovalRequest(p.ctx, h2); r.State != store.RequestApproved || r.DoneAt == nil || !r.DoneAt.Equal(late) ||
			r.Items[0].State != store.RemovalDone || r.Items[1].ErrorCode != "online" {
			t.Fatalf("approved %#v", r)
		}
		if err := p.st.ApproveRemovalRequest(p.ctx, h2, owner.ID, items, p.at); !errors.Is(err, store.ErrRequestUsed) {
			t.Fatalf("approve twice %v", err)
		}
		if err := p.st.DeclineRemovalRequest(p.ctx, h2, owner.ID, p.at); !errors.Is(err, store.ErrRequestUsed) {
			t.Fatalf("decline approved %v", err)
		}

		// Decline: only the requester, only while pending and unexpired.
		if err := p.st.DeclineRemovalRequest(p.ctx, h3, other.ID, p.at); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("other decline %v", err)
		}
		if err := p.st.DeclineRemovalRequest(p.ctx, h3, owner.ID, late); !errors.Is(err, store.ErrRequestExpired) {
			t.Fatalf("expired decline %v", err)
		}
		if err := p.st.DeclineRemovalRequest(p.ctx, h3, owner.ID, p.at); err != nil {
			t.Fatal(err)
		}
		if r, _ := p.st.GetRemovalRequest(p.ctx, h3); r.State != store.RequestDeclined || r.DoneAt == nil {
			t.Fatalf("declined %#v", r)
		}

		// The open limit counts the requests of every org.
		for i := range store.MaxOpenRequests {
			mustCreate(newOrg("rrl" + string(rune('a'+i))))
		}
		if _, err := create(owner.ID, org, p.at); !errors.Is(err, store.ErrTooManyRemovalRequests) {
			t.Fatalf("over the limit %v", err)
		}
		// Rows RequestKeep past expiry are pruned by the next create.
		if _, err := create(owner.ID, org, p.at.Add(store.RemovalRequestTTL+store.RequestKeep+time.Hour)); err != nil {
			t.Fatal(err)
		}
		if _, err := p.st.GetRemovalRequest(p.ctx, h); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("not pruned %v", err)
		}
	})
}

// TestParityRemoveHost: a live host is revoked and archived in one step, a
// revoked one only archived, an archived one left alone, and a host with a
// live database in backups is refused with nothing written.
func TestParityRemoveHost(t *testing.T) {
	runParity(t, func(p parity) {
		t := p.t
		owner := p.user("rh")
		org := p.org(owner.ID)
		p.freeSharedNames(org)
		p.clearArchived(org)
		live, revoked, db := p.enroll(org, nil, owner.ID, "rh-live"), p.enroll(org, nil, owner.ID, "rh-revoked"), p.enroll(org, nil, owner.ID, "rh-db")
		remove := func(id uuid.UUID, at time.Time) [2]bool {
			t.Helper()
			r, a, err := p.st.RemoveHost(p.ctx, id, at)
			if err != nil {
				t.Fatal(err)
			}
			return [2]bool{r, a}
		}
		at := p.at.Add(time.Minute)
		if got := remove(live.ID, at); got != [2]bool{true, true} {
			t.Fatalf("live %v", got)
		}
		h, err := p.st.GetHost(p.ctx, live.ID)
		if err != nil || h.RevokedAt == nil || h.ArchivedAt == nil || !h.RevokedAt.Equal(at) || !h.ArchivedAt.Equal(at) {
			t.Fatalf("live after %+v %v", h, err)
		}
		if got := remove(live.ID, at.Add(time.Hour)); got != [2]bool{} {
			t.Fatalf("archived %v", got)
		}
		if h, _ = p.st.GetHost(p.ctx, live.ID); !h.ArchivedAt.Equal(at) {
			t.Fatal("second removal moved the time")
		}
		if err := p.st.RevokeHost(p.ctx, revoked.ID, p.at); err != nil {
			t.Fatal(err)
		}
		if got := remove(revoked.ID, at); got != [2]bool{false, true} {
			t.Fatalf("revoked %v", got)
		}
		if h, _ = p.st.GetHost(p.ctx, revoked.ID); !h.RevokedAt.Equal(p.at) || !h.ArchivedAt.Equal(at) {
			t.Fatalf("revoked after %+v", h)
		}
		if _, _, err := p.st.RemoveHost(p.ctx, uuid.New(), at); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("unknown %v", err)
		}

		proj := p.project(org, owner.ID, "rhp")
		w := backupWorld{project: proj.ID, host: db.ID, user: owner.ID}
		if _, _, err := p.st.PutDatabase(p.ctx, w.database("main", p.at)); err != nil {
			t.Fatal(err)
		}
		with, err := p.st.HostsWithDatabases(p.ctx, []uuid.UUID{db.ID, live.ID})
		if err != nil || !with[db.ID] || with[live.ID] {
			t.Fatalf("hosts with databases %v %v", with, err)
		}
		if _, _, err := p.st.RemoveHost(p.ctx, db.ID, at); !errors.Is(err, store.ErrHostHasDatabase) {
			t.Fatalf("host with a database %v", err)
		}
		if h, _ = p.st.GetHost(p.ctx, db.ID); h.RevokedAt != nil || h.ArchivedAt != nil {
			t.Fatalf("refused but written %+v", h)
		}
		// Out of backups, the database no longer holds the host.
		if err := p.st.RemoveDatabase(p.ctx, proj.ID, "main", owner.ID, p.at); err != nil {
			t.Fatal(err)
		}
		if got := remove(db.ID, at); got != [2]bool{true, true} {
			t.Fatalf("after the database %v", got)
		}
	})
}

// TestRemoveHostWaitsForDatabase: a database being added holds the host's
// row, so a removal at the same moment waits and then sees it.
func TestRemoveHostWaitsForDatabase(t *testing.T) {
	runParity(t, func(p parity) {
		d, ok := p.st.(*DB)
		if !ok {
			return
		}
		t := p.t
		owner := p.user("rw")
		org := p.org(owner.ID)
		host := p.enroll(org, nil, owner.ID, "rw-host")
		w := backupWorld{project: p.project(org, owner.ID, "rwp").ID, host: host.ID, user: owner.ID}
		ctx, cancel := context.WithTimeout(p.ctx, 20*time.Second)
		defer cancel()
		tx, err := d.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, _, err := putDatabaseTx(ctx, tx, w.database("main", p.at)); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			_, _, err := d.RemoveHost(ctx, host.ID, p.at)
			done <- err
		}()
		select {
		case err := <-done:
			t.Fatalf("did not wait: %v", err)
		case <-time.After(300 * time.Millisecond):
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-done; !errors.Is(err, store.ErrHostHasDatabase) {
			t.Fatalf("removal %v", err)
		}
	})
}

// TestRemovalRequestsAsAPIRole runs create, replace, approve, decline, prune
// and the removal itself
// through a deploybot_api login, the way the server connects, so a missing
// grant fails here.
func TestRemovalRequestsAsAPIRole(t *testing.T) {
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip()
	}
	apiURL := os.Getenv("DEPLOYBOT_TEST_API_DATABASE_URL")
	if apiURL == "" {
		t.Fatal("DEPLOYBOT_TEST_API_DATABASE_URL is not set: give the deploybot_api login on the same test database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, err := Open(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	t.Cleanup(d.Close) // after the cleanups that use it
	if !onTestDatabase(ctx, d) {
		t.Fatal("refusing a database that is not deploybot_test or deploybot_test_*")
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	api, err := Open(ctx, apiURL)
	if err != nil {
		t.Fatal("api login connect failed")
	}
	t.Cleanup(api.Close)
	var role string
	if err := api.pool.QueryRow(ctx, `SELECT current_user`).Scan(&role); err != nil || role != "deploybot_api" {
		t.Fatalf("api login is %s %v", role, err)
	}
	at := time.Now().UTC().Truncate(time.Second)
	tag := strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	owner := catalogUser(t, d, ctx, "rr-api-"+tag, at)
	home := catalogProject(t, d, ctx, owner.ID, "RRApi", "rrapi"+tag, at)
	create := func(when time.Time) []byte {
		t.Helper()
		_, hash, _ := secret.NewToken()
		if err := api.CreateRemovalRequest(ctx, hash, removalRow(owner.ID, home.OrgID, when, uuid.New())); err != nil {
			t.Fatalf("create as deploybot_api: %v", err)
		}
		return hash
	}
	old := create(at.Add(-store.RemovalRequestTTL - store.RequestKeep - time.Hour))
	first := create(at)  // prunes old
	second := create(at) // replaces first: UPDATE expires_at
	if _, err := api.GetRemovalRequest(ctx, old); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("old not pruned: %v", err)
	}
	if got, _ := api.GetRemovalRequest(ctx, first); got.StateAt(at) != store.RequestExpired {
		t.Fatalf("first not replaced: %s", got.StateAt(at))
	}
	if _, err := api.ListOpenRequests(ctx, owner.ID, at, 60); err != nil {
		t.Fatalf("open list as deploybot_api: %v", err)
	}
	if err := api.ApproveRemovalRequest(ctx, second, owner.ID, []store.RemovalItem{}, at); err != nil {
		t.Fatalf("approve as deploybot_api: %v", err)
	}
	third := create(at.Add(time.Second))
	if err := api.DeclineRemovalRequest(ctx, third, owner.ID, at.Add(time.Second)); err != nil {
		t.Fatalf("decline as deploybot_api: %v", err)
	}
	p := parity{t: t, st: d, ctx: ctx, at: at, tag: tag}
	p.clearArchived(home.OrgID)
	host := p.enroll(home.OrgID, nil, owner.ID, "rr-api-host")
	if _, err := api.HostsWithDatabases(ctx, []uuid.UUID{host.ID}); err != nil {
		t.Fatalf("hosts with databases as deploybot_api: %v", err)
	}
	if revoked, archived, err := api.RemoveHost(ctx, host.ID, at); err != nil || !revoked || !archived {
		t.Fatalf("remove as deploybot_api: %v %v %v", revoked, archived, err)
	}
}

// dropRemovalSchema runs the 0062 down script on conn (already
// deploybot_owner) and forgets 0062, so Migrate applies it again. Tests that
// take an older migration down, whose tables 0062 references, call it first.
func dropRemovalSchema(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	dropAssistantRequests(t, ctx, conn) // 0094 changed the table
	body, err := migrations.FS.ReadFile("0062_removal_requests.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0062 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name IN ('`+withdrawMigration+`', '`+removalMigration+`')`); err != nil {
		t.Fatal(err)
	}
}
