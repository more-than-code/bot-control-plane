package db

import (
	"context"
	"errors"
	"os"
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

// Setup requests (api-v1 v1.76, migration 0046).

const setupMigration = "0046_setup_requests.sql"

// setupProjectsMigration adds projects (v1.100) and setupHostsMigration hosts
// (v1.105). The 0046 down drops the table with them, so taking 0046 down
// forgets all three.
const (
	setupProjectsMigration = "0061_setup_request_projects.sql"
	setupHostsMigration    = "0065_setup_request_hosts.sql"
)

const forgetSetupSQL = `DELETE FROM app.schema_migrations WHERE name IN ('` + withdrawMigration + `', '` + setupMigration + `', '` + setupProjectsMigration + `', '` + setupHostsMigration + `')`

// setupUpdateCols are the columns deploybot_api may update.
var setupUpdateCols = []string{"done_at", "expires_at", "hosts", "project_id", "projects", "state", "steps"}

func TestSetupRequestsMigrationText(t *testing.T) {
	if !numberedSQL(setupMigration) || numberedSQL("0046_setup_requests.down.sql") {
		t.Fatal("0046 numbering")
	}
	body, err := migrations.FS.ReadFile(setupMigration)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	for _, want := range []string{
		"CREATE TABLE app.setup_requests",
		"REFERENCES app.users (id) ON DELETE CASCADE",
		"REFERENCES app.orgs (id) ON DELETE CASCADE",
		"REFERENCES app.projects (id) ON DELETE SET NULL",
		"REFERENCES app.hosts (id) ON DELETE CASCADE",
		"CHECK (state IN ('pending', 'approved', 'declined'))",
		"GRANT SELECT, INSERT, DELETE ON TABLE app.setup_requests TO deploybot_api",
		"GRANT UPDATE (project_id, steps, state, done_at, expires_at) ON TABLE app.setup_requests TO deploybot_api",
		"CREATE INDEX setup_requests_open_idx",
		"CREATE INDEX setup_requests_expires_idx",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("0046 missing %s", want)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	// The table, two indexes, the revoke and two grants.
	if stmts := splitSQL(text); len(stmts) != 6 {
		t.Fatalf("0046 splits into %d statements, want 6", len(stmts))
	}
	down, err := migrations.FS.ReadFile("0046_setup_requests.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	downText := string(down)
	if !strings.Contains(downText, "DELETE FROM app.schema_migrations WHERE name = '"+setupMigration+"'") ||
		!strings.Contains(downText, "DROP TABLE IF EXISTS app.setup_requests;") ||
		!strings.Contains(downText, "\nBEGIN;") || !strings.HasSuffix(strings.TrimSpace(downText), "COMMIT;") {
		t.Fatal("down script")
	}
}

// TestSetupRequestsMigration runs 0046 up, down, and up again on a test database.
func TestSetupRequestsMigration(t *testing.T) {
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	t.Cleanup(func() { restoreSetupRequests(url) })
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
	assertSetupTable(t, d, ctx, true)
	assertTablePrivs(t, d, ctx, "setup_requests", true, true, false, true, setupUpdateCols)

	// The CHECKs refuse a stored expired state and a pending row with done_at.
	at := time.Now().UTC().Truncate(time.Second)
	tag := strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	owner := catalogUser(t, d, ctx, "sr-mig-"+tag, at)
	home := catalogProject(t, d, ctx, owner.ID, "SRMig", "srmig"+tag, at)
	_, hash, _ := secret.NewToken()
	if err := d.CreateSetupRequest(ctx, hash, setupRow(owner.ID, home.OrgID, "srnew"+tag, nil, at)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `UPDATE app.setup_requests SET state = 'expired' WHERE id_hash = $1`, hash); !checkViolation(err) {
		t.Fatalf("stored expired %v", err)
	}
	if _, err := d.pool.Exec(ctx, `UPDATE app.setup_requests SET done_at = now() WHERE id_hash = $1`, hash); !checkViolation(err) {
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
	down, err := migrations.FS.ReadFile("0046_setup_requests.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	dropAssistantRequests(t, ctx, conn) // 0094 changed the table
	for _, stmt := range splitSQL(string(down)) {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("down: %v", err)
		}
	}
	assertSetupTable(t, d, ctx, false)
	if _, err := conn.Exec(ctx, forgetSetupSQL); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("restore migrate: %v", err)
	}
	assertSetupTable(t, d, ctx, true)
	assertTablePrivs(t, d, ctx, "setup_requests", true, true, false, true, setupUpdateCols)
}

func assertSetupTable(t *testing.T, d *DB, ctx context.Context, applied bool) {
	t.Helper()
	var table *string
	if err := d.pool.QueryRow(ctx, `SELECT to_regclass('app.setup_requests')::text`).Scan(&table); err != nil {
		t.Fatal(err)
	}
	if applied != (table != nil) {
		t.Fatalf("0046 applied %v, table %v", applied, table)
	}
}

// restoreSetupRequests re-applies 0046 when a failed run left it rolled back.
func restoreSetupRequests(url string) {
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
	if err := d.pool.QueryRow(ctx, `SELECT to_regclass('app.setup_requests')::text`).Scan(&table); err != nil || table != nil {
		return
	}
	if _, err := d.pool.Exec(ctx, forgetSetupSQL); err != nil {
		return
	}
	_ = Migrate(ctx, url)
}

// setupRow is a pending request for a new project slug in org.
func setupRow(user, org uuid.UUID, slug string, host *uuid.UUID, at time.Time) store.SetupRequest {
	return store.SetupRequest{
		RequestMeta: store.RequestMeta{UserID: user, Reason: "why", CreatedAt: at, ExpiresAt: at.Add(store.SetupRequestTTL)},
		OrgID:       org, Projects: []store.SetupProject{{Name: slug, Slug: slug}}, HostID: host,
		Steps: []store.SetupStep{
			{Step: store.StepCreateProject, State: store.StepProposed},
			{Step: store.StepHostPolicy, State: store.StepProposed, Project: true, Images: []string{"ghcr.io/o/n"}},
		},
	}
}

// TestParitySetupRequests: create, replace per subject, the open limit,
// save, decline, the open-requests list and the dead org, in both stores.
func TestParitySetupRequests(t *testing.T) {
	runParity(t, func(p parity) {
		t := p.t
		owner, other := p.user("sro"), p.user("srx")
		org := p.org(owner.ID)
		host := p.enroll(org, nil, owner.ID, "sr-host")
		create := func(user uuid.UUID, slug string, hostID *uuid.UUID, at time.Time) ([]byte, error) {
			_, hash, _ := secret.NewToken()
			return hash, p.st.CreateSetupRequest(p.ctx, hash, setupRow(user, org, slug, hostID, at))
		}
		mustCreate := func(slug string, hostID *uuid.UUID) []byte {
			t.Helper()
			h, err := create(owner.ID, slug, hostID, p.at)
			if err != nil {
				t.Fatal(err)
			}
			return h
		}
		slug := "srn-" + p.tag
		h := mustCreate(slug, &host.ID)
		got, err := p.st.GetSetupRequest(p.ctx, h)
		if err != nil || got.UserID != owner.ID || got.OrgID != org || len(got.Projects) != 1 || got.Projects[0] != (store.SetupProject{Name: slug, Slug: slug}) ||
			got.HostID == nil || *got.HostID != host.ID || got.State != store.RequestPending || len(got.Steps) != 2 ||
			got.Steps[1].Images[0] != "ghcr.io/o/n" || !got.Steps[1].Project || !got.ExpiresAt.Equal(p.at.Add(store.SetupRequestTTL)) {
			t.Fatalf("get %#v %v", got, err)
		}
		if _, err := p.st.GetSetupRequest(p.ctx, secret.Hash("unknown")); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("unknown %v", err)
		}
		// Same subject replaces; another host or none is another subject.
		h2 := mustCreate(slug, &host.ID)
		if r, _ := p.st.GetSetupRequest(p.ctx, h); r.StateAt(p.at) != store.RequestExpired {
			t.Fatal("not replaced")
		}
		h3 := mustCreate(slug, nil)
		if r, _ := p.st.GetSetupRequest(p.ctx, h2); r.StateAt(p.at) != store.RequestPending {
			t.Fatal("replaced another subject")
		}

		// The open list carries the name and host, no project id yet.
		list, err := p.st.ListOpenRequests(p.ctx, owner.ID, p.at, 60)
		if err != nil {
			t.Fatal(err)
		}
		var hosts []string
		for _, r := range list {
			if r.Type == store.RequestTypeSetup {
				if r.ProjectID != uuid.Nil || r.ProjectName != slug {
					t.Fatalf("open %+v", r)
				}
				hosts = append(hosts, r.Subject)
			}
		}
		if len(hosts) != 2 || !strings.Contains(strings.Join(hosts, ","), "sr-host") {
			t.Fatalf("open hosts %v", hosts)
		}

		// Save: another user is not_found; a partial run stays pending; approved is final.
		proj := p.project(org, owner.ID, "srp")
		made := []store.SetupProject{{ID: proj.ID, Name: slug, Slug: slug}}
		steps := []store.SetupStep{{Step: store.StepCreateProject, State: store.StepDone}, {Step: store.StepHostPolicy, State: store.StepFailed, ErrorCode: "host_offline", Message: "offline"}}
		if err := p.st.SaveSetupRequest(p.ctx, h2, other.ID, made, steps, false, p.at); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("other save %v", err)
		}
		if err := p.st.SaveSetupRequest(p.ctx, h2, owner.ID, made, steps, false, p.at); err != nil {
			t.Fatal(err)
		}
		r, _ := p.st.GetSetupRequest(p.ctx, h2)
		if r.State != store.RequestPending || len(r.Projects) != 1 || r.Projects[0].ID != proj.ID || r.Steps[1].ErrorCode != "host_offline" || r.DoneAt != nil {
			t.Fatalf("partial %#v", r)
		}
		steps[1] = store.SetupStep{Step: store.StepHostPolicy, State: store.StepDone}
		if err := p.st.SaveSetupRequest(p.ctx, h2, owner.ID, made, steps, true, p.at.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		if r, _ := p.st.GetSetupRequest(p.ctx, h2); r.State != store.RequestApproved || r.DoneAt == nil || !r.DoneAt.Equal(p.at.Add(time.Minute)) {
			t.Fatalf("approved %#v", r)
		}
		if err := p.st.SaveSetupRequest(p.ctx, h2, owner.ID, made, steps, true, p.at); !errors.Is(err, store.ErrRequestUsed) {
			t.Fatalf("save approved %v", err)
		}
		if err := p.st.DeclineSetupRequest(p.ctx, h2, owner.ID, p.at); !errors.Is(err, store.ErrRequestUsed) {
			t.Fatalf("decline approved %v", err)
		}

		// Decline: only the owner, only while pending and unexpired.
		if err := p.st.DeclineSetupRequest(p.ctx, h3, other.ID, p.at); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("other decline %v", err)
		}
		if err := p.st.DeclineSetupRequest(p.ctx, h3, owner.ID, p.at.Add(store.SetupRequestTTL)); !errors.Is(err, store.ErrRequestExpired) {
			t.Fatalf("expired decline %v", err)
		}
		if err := p.st.DeclineSetupRequest(p.ctx, h3, owner.ID, p.at); err != nil {
			t.Fatal(err)
		}
		if r, _ := p.st.GetSetupRequest(p.ctx, h3); r.State != store.RequestDeclined || r.DoneAt == nil {
			t.Fatalf("declined %#v", r)
		}

		// The open limit counts every pending request of the user.
		for i := 0; i < store.MaxOpenRequests; i++ {
			mustCreate("srl-"+p.tag+"-"+string(rune('a'+i)), nil)
		}
		if _, err := create(owner.ID, "srl-"+p.tag+"-over", nil, p.at); !errors.Is(err, store.ErrTooManySetupRequests) {
			t.Fatalf("over the limit %v", err)
		}
		// Rows RequestKeep past expiry are pruned by the next create.
		later := p.at.Add(store.SetupRequestTTL + store.RequestKeep + time.Hour)
		if _, err := create(owner.ID, "srl-"+p.tag+"-late", nil, later); err != nil {
			t.Fatal(err)
		}
		if _, err := p.st.GetSetupRequest(p.ctx, h); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("not pruned %v", err)
		}
	})
}

// TestParitySetupRequestsSeveral: one request for several projects
// (api-v1 v1.100) keeps each project, is replaced by the same set of
// projects in any order, lists their names, and outlives a deleted project.
func TestParitySetupRequestsSeveral(t *testing.T) {
	runParity(t, func(p parity) {
		t := p.t
		owner := p.user("srs")
		org := p.org(owner.ID)
		slugA, slugB := "srs-a-"+p.tag, "srs-b-"+p.tag
		create := func(slugs ...string) []byte {
			t.Helper()
			row := setupRow(owner.ID, org, "x", nil, p.at)
			row.Projects = nil
			row.Steps = nil
			for i, slug := range slugs {
				row.Projects = append(row.Projects, store.SetupProject{Key: slug, Name: "Name " + slug, Slug: slug})
				row.Steps = append(row.Steps, store.SetupStep{Step: store.StepCreateProject, State: store.StepProposed, ProjectNo: i + 1})
			}
			_, hash, _ := secret.NewToken()
			if err := p.st.CreateSetupRequest(p.ctx, hash, row); err != nil {
				t.Fatal(err)
			}
			return hash
		}
		first := create(slugA, slugB)
		alone := create(slugA)
		second := create(slugB, slugA)
		if r, _ := p.st.GetSetupRequest(p.ctx, first); r.StateAt(p.at) != store.RequestExpired {
			t.Fatal("the same set of projects did not replace")
		}
		if r, _ := p.st.GetSetupRequest(p.ctx, alone); r.StateAt(p.at) != store.RequestPending {
			t.Fatal("another set was replaced")
		}
		got, err := p.st.GetSetupRequest(p.ctx, second)
		if err != nil || len(got.Projects) != 2 || got.Projects[0] != (store.SetupProject{Key: slugB, Name: "Name " + slugB, Slug: slugB}) ||
			got.StepID(got.Steps[1]) != store.StepCreateProject+":"+slugA {
			t.Fatalf("get %#v %v", got, err)
		}
		list, err := p.st.ListOpenRequests(p.ctx, owner.ID, p.at, 60)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, r := range list {
			if r.ProjectName == "Name "+slugB+", Name "+slugA && r.ProjectID == uuid.Nil {
				found = true
			}
		}
		if !found {
			t.Fatalf("open list %+v", list)
		}
		proj := p.project(org, owner.ID, "srsp")
		// Created, its slug can be numbered; the subject and the ids stay.
		got.Projects[0].ID, got.Projects[0].Slug = proj.ID, proj.Slug
		if err := p.st.SaveSetupRequest(p.ctx, second, owner.ID, got.Projects, got.Steps, false, p.at); err != nil {
			t.Fatal(err)
		}
		r, err := p.st.GetSetupRequest(p.ctx, second)
		if err != nil || r.Projects[0].ID != proj.ID || r.Projects[1].ID != uuid.Nil || r.Projects[0].Slug != proj.Slug ||
			r.StepID(r.Steps[0]) != store.StepCreateProject+":"+slugB {
			t.Fatalf("saved %#v %v", r, err)
		}
		create(slugA, slugB)
		if r, _ := p.st.GetSetupRequest(p.ctx, second); r.StateAt(p.at) != store.RequestExpired {
			t.Fatal("the same set of projects did not replace once one was created")
		}
		if err := p.st.DeleteProject(p.ctx, proj.ID, p.at); err != nil {
			t.Fatal(err)
		}
		if _, err := p.st.GetSetupRequest(p.ctx, second); err != nil {
			t.Fatalf("gone with one of its projects: %v", err)
		}
	})
}

// TestParitySetupRequestsSeveralHosts: one request for several hosts (api-v1
// v1.105) keeps each host and its step ids, is replaced by the same set of
// hosts in any order, and lists their names.
func TestParitySetupRequestsSeveralHosts(t *testing.T) {
	runParity(t, func(p parity) {
		t := p.t
		owner := p.user("srh")
		org := p.org(owner.ID)
		slug := "srh-" + p.tag
		var hosts []store.SetupHost
		for _, name := range []string{"arm-1", "arm-2", "arm-3"} {
			h := p.enroll(org, nil, owner.ID, name)
			hosts = append(hosts, store.SetupHost{ID: h.ID, Name: h.Name})
		}
		create := func(on ...store.SetupHost) []byte {
			t.Helper()
			row := setupRow(owner.ID, org, slug, nil, p.at)
			row.Steps = row.Steps[:1]
			if len(on) == 1 {
				row.HostID = &on[0].ID
			} else {
				row.Hosts = on
			}
			for _, h := range row.Hosts {
				id := h.ID
				row.Steps = append(row.Steps, store.SetupStep{Step: store.StepHostAccess, State: store.StepProposed, HostID: &id, Level: "deploy"})
			}
			_, hash, _ := secret.NewToken()
			if err := p.st.CreateSetupRequest(p.ctx, hash, row); err != nil {
				t.Fatal(err)
			}
			return hash
		}
		state := func(h []byte) string {
			t.Helper()
			r, err := p.st.GetSetupRequest(p.ctx, h)
			if err != nil {
				t.Fatal(err)
			}
			return r.StateAt(p.at)
		}
		first := create(hosts...)
		two := create(hosts[0], hosts[1])
		one := create(hosts[0])
		none := create()
		second := create(hosts[2], hosts[0], hosts[1])
		if state(first) != store.RequestExpired {
			t.Fatal("the same set of hosts did not replace")
		}
		for name, h := range map[string][]byte{"two": two, "one": one, "none": none, "second": second} {
			if state(h) != store.RequestPending {
				t.Fatalf("%s was replaced", name)
			}
		}
		got, err := p.st.GetSetupRequest(p.ctx, second)
		if err != nil || got.HostID != nil || !slices.Equal(got.Hosts, []store.SetupHost{hosts[2], hosts[0], hosts[1]}) ||
			got.StepID(got.Steps[1]) != store.StepHostAccess+"@"+hosts[2].ID.String() || *got.StepHost(got.Steps[3]) != hosts[1].ID {
			t.Fatalf("get %#v %v", got, err)
		}
		if r, _ := p.st.GetSetupRequest(p.ctx, one); len(r.Hosts) != 0 || r.StepHost(store.SetupStep{Step: store.StepHostPolicy}) == nil {
			t.Fatalf("one host %#v", r)
		}
		// Save keeps the hosts.
		got.Steps[1].State = store.StepFailed
		if err := p.st.SaveSetupRequest(p.ctx, second, owner.ID, got.Projects, got.Steps, false, p.at); err != nil {
			t.Fatal(err)
		}
		if r, _ := p.st.GetSetupRequest(p.ctx, second); len(r.Hosts) != 3 || r.Steps[1].State != store.StepFailed || r.Steps[1].HostID == nil {
			t.Fatalf("saved %#v", r)
		}
		list, err := p.st.ListOpenRequests(p.ctx, owner.ID, p.at, 60)
		if err != nil {
			t.Fatal(err)
		}
		var subjects []string
		for _, r := range list {
			subjects = append(subjects, r.Subject)
		}
		slices.Sort(subjects)
		if want := []string{"", hosts[0].Name, hosts[0].Name + ", " + hosts[1].Name, hosts[2].Name + ", " + hosts[0].Name + ", " + hosts[1].Name}; !slices.Equal(subjects, want) {
			t.Fatalf("subjects %q", subjects)
		}
	})
}

// TestSetupHostsMigration runs 0065 down and up again: the down removes only
// requests for several hosts.
func TestSetupHostsMigration(t *testing.T) {
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, err := Open(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer d.Close()
	if !onTestDatabase(ctx, d) {
		t.Fatal("refusing a database that is not deploybot_test or deploybot_test_*")
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		_ = Migrate(ctx, url)
	})
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	up, err := migrations.FS.ReadFile(setupHostsMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(up), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	// The column with its check, and the grant.
	if stmts := splitSQL(string(up)); len(stmts) != 2 {
		t.Fatalf("0065 splits into %d statements, want 2", len(stmts))
	}
	at := time.Now().UTC().Truncate(time.Second)
	tag := uuid.NewString()[:8]
	owner := catalogUser(t, d, ctx, "sr-0065-"+tag, at)
	home := catalogProject(t, d, ctx, owner.ID, "SR65", "sr65"+tag, at)
	_, one, _ := secret.NewToken()
	_, several, _ := secret.NewToken()
	if err := d.CreateSetupRequest(ctx, one, setupRow(owner.ID, home.OrgID, "sr65a"+tag, nil, at)); err != nil {
		t.Fatal(err)
	}
	row := setupRow(owner.ID, home.OrgID, "sr65b"+tag, nil, at)
	row.Hosts = []store.SetupHost{{ID: uuid.New(), Name: "a"}, {ID: uuid.New(), Name: "b"}}
	if err := d.CreateSetupRequest(ctx, several, row); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `UPDATE app.setup_requests SET hosts = '{}' WHERE id_hash = $1`, one); !checkViolation(err) {
		t.Fatalf("hosts not an array: %v", err)
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	down, err := migrations.FS.ReadFile("0065_setup_request_hosts.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(down)).ReadAll(); err != nil {
		t.Fatalf("down: %v", err)
	}
	var left int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM app.setup_requests WHERE id_hash = $1 OR id_hash = $2`, one, several).Scan(&left); err != nil || left != 1 {
		t.Fatalf("%d of the two requests left after down, want 1: %v", left, err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+setupHostsMigration+`'`); err != nil {
		t.Fatal(err)
	}
	// Newer migrations stay applied, as on a server that already has 0066.
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("up again: %v", err)
	}
	if got, err := d.GetSetupRequest(ctx, one); err != nil || len(got.Hosts) != 0 {
		t.Fatalf("after up %#v %v", got, err)
	}
	assertTablePrivs(t, d, ctx, "setup_requests", true, true, false, true, setupUpdateCols)
}

// TestSetupProjectsMigration runs 0061 down and up again: the down removes
// only requests for several projects.
func TestSetupProjectsMigration(t *testing.T) {
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, err := Open(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer d.Close()
	if !onTestDatabase(ctx, d) {
		t.Fatal("refusing a database that is not deploybot_test or deploybot_test_*")
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		_ = Migrate(ctx, url)
	})
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	up, err := migrations.FS.ReadFile(setupProjectsMigration)
	if err != nil {
		t.Fatal(err)
	}
	// The column and the grant.
	if stmts := splitSQL(string(up)); len(stmts) != 2 {
		t.Fatalf("0061 splits into %d statements, want 2", len(stmts))
	}
	at := time.Now().UTC().Truncate(time.Second)
	tag := uuid.NewString()[:8]
	owner := catalogUser(t, d, ctx, "sr-0061-"+tag, at)
	home := catalogProject(t, d, ctx, owner.ID, "SR61", "sr61"+tag, at)
	_, one, _ := secret.NewToken()
	_, several, _ := secret.NewToken()
	if err := d.CreateSetupRequest(ctx, one, setupRow(owner.ID, home.OrgID, "sr61a"+tag, nil, at)); err != nil {
		t.Fatal(err)
	}
	row := setupRow(owner.ID, home.OrgID, "sr61b"+tag, nil, at)
	row.Projects = append(row.Projects, store.SetupProject{Name: "C", Slug: "sr61c" + tag})
	if err := d.CreateSetupRequest(ctx, several, row); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `UPDATE app.setup_requests SET projects = '{}' WHERE id_hash = $1`, one); !checkViolation(err) {
		t.Fatalf("projects not an array: %v", err)
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	down, err := migrations.FS.ReadFile("0061_setup_request_projects.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(down)).ReadAll(); err != nil {
		t.Fatalf("down: %v", err)
	}
	var left int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM app.setup_requests WHERE id_hash = $1 OR id_hash = $2`, one, several).Scan(&left); err != nil || left != 1 {
		t.Fatalf("%d of the two requests left after down, want 1: %v", left, err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+setupProjectsMigration+`'`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("up again: %v", err)
	}
	if got, err := d.GetSetupRequest(ctx, one); err != nil || len(got.Projects) != 1 || got.Projects[0].Slug != "sr61a"+tag {
		t.Fatalf("one project after up %#v %v", got, err)
	}
	assertTablePrivs(t, d, ctx, "setup_requests", true, true, false, true, setupUpdateCols)
}

// TestSetupRequestsAsAPIRole runs create, replace, save, decline and prune
// through a deploybot_api login, the way the server connects, so a missing
// grant fails here.
func TestSetupRequestsAsAPIRole(t *testing.T) {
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
	defer d.Close()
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
	defer api.Close()
	var role string
	if err := api.pool.QueryRow(ctx, `SELECT current_user`).Scan(&role); err != nil || role != "deploybot_api" {
		t.Fatalf("api login is %s %v", role, err)
	}
	at := time.Now().UTC().Truncate(time.Second)
	tag := strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	owner := catalogUser(t, d, ctx, "sr-api-"+tag, at)
	home := catalogProject(t, d, ctx, owner.ID, "SRApi", "srapi"+tag, at)
	create := func(when time.Time) []byte {
		t.Helper()
		_, hash, _ := secret.NewToken()
		if err := api.CreateSetupRequest(ctx, hash, setupRow(owner.ID, home.OrgID, "srapi-new"+tag, nil, when)); err != nil {
			t.Fatalf("create as deploybot_api: %v", err)
		}
		return hash
	}
	old := create(at.Add(-store.SetupRequestTTL - store.RequestKeep - time.Hour))
	first := create(at)  // prunes old
	second := create(at) // replaces first: UPDATE expires_at
	if _, err := api.GetSetupRequest(ctx, old); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("old not pruned: %v", err)
	}
	if got, _ := api.GetSetupRequest(ctx, first); got.StateAt(at) != store.RequestExpired {
		t.Fatalf("first not replaced: %s", got.StateAt(at))
	}
	steps := []store.SetupStep{{Step: store.StepCreateProject, State: store.StepDone}}
	if err := api.SaveSetupRequest(ctx, second, owner.ID, []store.SetupProject{{ID: home.ID, Name: home.Name, Slug: home.Slug}}, steps, true, at); err != nil {
		t.Fatalf("save as deploybot_api: %v", err)
	}
	// Several projects: insert and update of the projects column (0061).
	_, several, _ := secret.NewToken()
	row := setupRow(owner.ID, home.OrgID, "srapi-a"+tag, nil, at)
	row.Projects = append(row.Projects, store.SetupProject{Name: "B", Slug: "srapi-b" + tag})
	if err := api.CreateSetupRequest(ctx, several, row); err != nil {
		t.Fatalf("create several as deploybot_api: %v", err)
	}
	row.Projects[0].ID = home.ID
	if err := api.SaveSetupRequest(ctx, several, owner.ID, row.Projects, steps, true, at); err != nil {
		t.Fatalf("save several as deploybot_api: %v", err)
	}
	// Several hosts: insert the hosts column (0065) and replace by the same set.
	onHosts := setupRow(owner.ID, home.OrgID, "srapi-h"+tag, nil, at)
	onHosts.Hosts = []store.SetupHost{{ID: uuid.New(), Name: "arm-1"}, {ID: uuid.New(), Name: "arm-2"}}
	for range 2 {
		_, hash, _ := secret.NewToken()
		if err := api.CreateSetupRequest(ctx, hash, onHosts); err != nil {
			t.Fatalf("create for several hosts as deploybot_api: %v", err)
		}
		if err := api.SaveSetupRequest(ctx, hash, owner.ID, onHosts.Projects, steps, false, at); err != nil {
			t.Fatalf("save for several hosts as deploybot_api: %v", err)
		}
	}
	if _, err := api.pool.Exec(ctx, `UPDATE app.setup_requests SET hosts = hosts WHERE user_id = $1`, owner.ID); err != nil {
		t.Fatalf("update hosts as deploybot_api: %v", err)
	}
	third := create(at.Add(time.Second))
	if err := api.DeclineSetupRequest(ctx, third, owner.ID, at.Add(time.Second)); err != nil {
		t.Fatalf("decline as deploybot_api: %v", err)
	}
	if _, err := api.ListOpenRequests(ctx, owner.ID, at, 60); err != nil {
		t.Fatalf("open list as deploybot_api: %v", err)
	}
}

// dropSetupSchema runs the 0046 down script on conn (already
// deploybot_owner) and forgets 0046, 0061 and 0065, so Migrate applies them again. Tests that
// take an older migration down, whose tables 0046 references, call it first.
func dropSetupSchema(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	dropAssistantRequests(t, ctx, conn) // 0094 changed the table
	body, err := migrations.FS.ReadFile("0046_setup_requests.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0046 down: %v", err)
	}
	if _, err := conn.Exec(ctx, forgetSetupSQL); err != nil {
		t.Fatal(err)
	}
}
