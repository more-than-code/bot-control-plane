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

// Host approval requests (api-v1 v1.104, migration 0064), on a test database.

const (
	hostApprovalMigration = "0064_host_approval_requests.sql"
	hostApprovalDown      = "0064_host_approval_requests.down.sql"
)

// hostApprovalUpdateCols are the columns deploybot_api may update.
var hostApprovalUpdateCols = []string{"done_at", "grant_level", "grant_project_id", "grants", "items", "state"}

func TestHostApprovalMigrationText(t *testing.T) {
	if !numberedSQL(hostApprovalMigration) || numberedSQL(hostApprovalDown) {
		t.Fatal("0064 numbering")
	}
	body, err := migrations.FS.ReadFile(hostApprovalMigration)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	for _, line := range strings.Split(text, "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	// The table, two indexes, the revoke and two grants.
	if stmts := splitSQL(text); len(stmts) != 6 {
		t.Fatalf("0064 splits into %d statements, want 6", len(stmts))
	}
	down, err := migrations.FS.ReadFile(hostApprovalDown)
	if err != nil {
		t.Fatal(err)
	}
	downText := string(down)
	if !strings.Contains(downText, "DELETE FROM app.schema_migrations WHERE name = '"+hostApprovalMigration+"'") ||
		!strings.Contains(downText, "DROP TABLE IF EXISTS app.host_approval_requests;") ||
		!strings.Contains(downText, "\nBEGIN;") || !strings.HasSuffix(strings.TrimSpace(downText), "COMMIT;") {
		t.Fatal("down script")
	}
}

// TestHostApprovalMigration runs 0064 up, down, and up again on a test database.
func TestHostApprovalMigration(t *testing.T) {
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
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	assertTablePrivs(t, d, ctx, "host_approval_requests", true, true, false, true, hostApprovalUpdateCols)

	at := time.Now().UTC().Truncate(time.Second)
	tag := strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	owner := catalogUser(t, d, ctx, "ha-mig-"+tag, at)
	home := catalogProject(t, d, ctx, owner.ID, "HAMig", "hamig"+tag, at)
	p := parity{t: t, st: d, ctx: ctx, at: at, tag: tag}
	r, _ := p.openEnroll("192.0.2.64", "ha-mig", at)
	_, hash, _ := secret.NewToken()
	if _, err := d.CreateHostApproval(ctx, hash, approvalRow(owner.ID, home.OrgID, nil, at, r)); err != nil {
		t.Fatal(err)
	}
	// The CHECKs refuse a stored expired state, a pending row with done_at and
	// half a grant.
	for name, set := range map[string]string{
		"stored expired":  `state = 'expired'`,
		"pending done_at": `done_at = now()`,
		"half a grant":    `grant_level = 'deploy'`,
		"unknown level":   `grant_level = 'root', grant_project_id = '` + home.ID.String() + `'`,
	} {
		if _, err := d.pool.Exec(ctx, `UPDATE app.host_approval_requests SET `+set+` WHERE id_hash = $1`, hash); !checkViolation(err) {
			t.Fatalf("%s: %v", name, err)
		}
	}

	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	// Migrate puts 0064 back also when a check below fails.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		_ = Migrate(ctx, url)
	})
	dropHostApprovalSchema(t, ctx, conn)
	var table *string
	if err := d.pool.QueryRow(ctx, `SELECT to_regclass('app.host_approval_requests')::text`).Scan(&table); err != nil || table != nil {
		t.Fatalf("after down: %v %v", table, err)
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("migrate again: %v", err)
	}
	assertTablePrivs(t, d, ctx, "host_approval_requests", true, true, false, true, hostApprovalUpdateCols)
}

// dropHostApprovalSchema runs the 0064 down script on conn (already
// deploybot_owner) and forgets 0064, so Migrate applies it again. Tests that
// take an older migration down, whose tables 0064 references, call it first.
func dropHostApprovalSchema(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	dropGrantsSchema(t, ctx, conn)
	dropAssistantRequests(t, ctx, conn) // 0094 changed the table
	body, err := migrations.FS.ReadFile(hostApprovalDown)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0064 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name IN ('`+withdrawMigration+`', '`+hostApprovalMigration+`')`); err != nil {
		t.Fatal(err)
	}
}

// approvalRow is a request for machines, as the API builds it.
func approvalRow(user, org uuid.UUID, grants []store.TokenGrant, at time.Time, machines ...store.EnrollRequest) store.HostApprovalRequest {
	r := store.HostApprovalRequest{
		RequestMeta: store.RequestMeta{UserID: user, Reason: "why", CreatedAt: at},
		OrgID:       org, Grants: grants, ClientName: "Claude", ClientHost: "claude.ai",
	}
	for _, m := range machines {
		r.Items = append(r.Items, store.HostApprovalItem{Code: m.UserCode, EnrollID: m.ID, State: store.HostApprovalWaiting})
	}
	return r
}

func approvalItems(r store.HostApprovalRequest) string {
	parts := []string{}
	for _, it := range r.Items {
		s := it.State
		if it.ErrorCode != "" {
			s += ":" + it.ErrorCode
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, " ")
}

// TestParityHostApprovals: create, the wait, one open request per org,
// approve with refused and skipped machines, decline, the lookup by machine,
// the open list and the sweep, in both stores.
func TestParityHostApprovals(t *testing.T) {
	runParity(t, func(p parity) {
		t := p.t
		owner, other := p.user("hao"), p.user("hax")
		org := p.org(owner.ID)
		pr, foreign := p.project(org, owner.ID, "ha-"+p.tag), p.project(p.org(other.ID), other.ID, "hax-"+p.tag)
		deploy := []store.TokenGrant{{ProjectID: pr.ID, Level: "deploy"}}
		addr := "192.0.2.77"
		create := func(user, org uuid.UUID, grants []store.TokenGrant, at time.Time, machines ...store.EnrollRequest) ([]byte, store.HostApprovalRequest, error) {
			_, hash, _ := secret.NewToken()
			r, err := p.st.CreateHostApproval(p.ctx, hash, approvalRow(user, org, grants, at, machines...))
			return hash, r, err
		}
		enrollOf := func(m store.EnrollRequest) store.EnrollRequest {
			t.Helper()
			r, err := p.st.EnrollRequestByID(p.ctx, m.ID)
			if err != nil {
				t.Fatal(err)
			}
			return r
		}

		a, _ := p.openEnroll(addr, "a", p.at.Add(-10*time.Minute))
		b, _ := p.openEnroll(addr, "b", p.at)
		c, _ := p.openEnroll(addr, "c", p.at)
		d, _ := p.openEnroll(addr, "d", p.at)
		e, _ := p.openEnroll(addr, "e", p.at)
		hash, made, err := create(owner.ID, org, deploy, p.at, a, b, c, d, e)
		if err != nil || made.State != store.RequestPending || !made.ExpiresAt.Equal(p.at.Add(store.HostApprovalWait)) {
			t.Fatalf("create %+v %v", made, err)
		}
		if x := enrollOf(a).ExpiresAt; !x.Equal(a.CreatedAt.Add(store.HostApprovalWait)) {
			t.Fatalf("a waits until %v", x)
		}
		got, err := p.st.GetHostApproval(p.ctx, hash)
		if err != nil || got.UserID != owner.ID || got.OrgID != org || got.ProjectID != uuid.Nil || !slices.Equal(got.Grants, deploy) ||
			got.Reason != "why" || got.ClientName != "Claude" || got.ClientHost != "claude.ai" || got.DoneAt != nil ||
			!got.ExpiresAt.Equal(made.ExpiresAt) || !got.CreatedAt.Equal(p.at) || !slices.Equal(got.Items, made.Items) {
			t.Fatalf("get %+v %v", got, err)
		}
		if _, err := p.st.GetHostApproval(p.ctx, []byte(strings.Repeat("x", 32))); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("unknown %v", err)
		}
		// One per org; another org of another user lists the same machines and
		// moves no expiry.
		if _, _, err := create(owner.ID, org, nil, p.at, a); !errors.Is(err, store.ErrHostApprovalOpen) {
			t.Fatalf("second %v", err)
		}
		later := p.at.Add(20 * time.Minute)
		if _, _, err := create(other.ID, foreign.OrgID, nil, later, a); err != nil {
			t.Fatal(err)
		}
		if x := enrollOf(a).ExpiresAt; !x.Equal(a.CreatedAt.Add(store.HostApprovalWait)) {
			t.Fatalf("renewed to %v", x)
		}
		open, err := p.st.ListOpenRequests(p.ctx, owner.ID, p.at, 60)
		if err != nil || len(open) != 1 || open[0].Type != store.RequestTypeHostApproval || open[0].Subject != "5" || open[0].ProjectID != uuid.Nil {
			t.Fatalf("open list %+v %v", open, err)
		}

		// Approve: b unticked, c denied and d taken since; e past its time.
		if err := p.st.DenyEnrollRequest(p.ctx, c.UserCode, other.ID, later); err != nil {
			t.Fatal(err)
		}
		if _, err := p.st.ApproveEnrollRequest(p.ctx, d.UserCode, store.EnrollApproval{OrgID: foreign.OrgID, By: other.ID}, later); err != nil {
			t.Fatal(err)
		}
		codes := []string{a.UserCode, c.UserCode, d.UserCode, e.UserCode}
		if _, err := p.st.ApproveHostApproval(p.ctx, hash, other.ID, codes, nil, later); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("someone else %v", err)
		}
		if _, err := p.st.ApproveHostApproval(p.ctx, hash, owner.ID, codes, append(slices.Clone(deploy), store.TokenGrant{ProjectID: foreign.ID, Level: "deploy"}), later); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("foreign grant %v", err)
		}
		if r := enrollOf(a); r.Status != store.EnrollPending {
			t.Fatalf("a refused approve decided %+v", r)
		}
		pr2 := p.project(org, owner.ID, "hb-"+p.tag)
		both := []store.TokenGrant{{ProjectID: pr.ID, Level: "metrics"}, {ProjectID: pr2.ID, Level: "deploy"}}
		done, err := p.st.ApproveHostApproval(p.ctx, hash, owner.ID, codes, both, later)
		if err != nil || approvalItems(done) != "approved skipped refused:denied refused:approved_elsewhere approved" || done.State != store.RequestApproved || done.DoneAt == nil {
			t.Fatalf("approve %s %+v %v", approvalItems(done), done, err)
		}
		if got, err := p.st.GetHostApproval(p.ctx, hash); err != nil || !slices.Equal(got.Items, done.Items) || !slices.Equal(got.Grants, both) || got.State != store.RequestApproved || !got.DoneAt.Equal(later) {
			t.Fatalf("stored %+v %v", got, err)
		}
		if r := enrollOf(a); r.Status != store.EnrollApproved || r.OrgID == nil || *r.OrgID != org || !slices.Equal(r.Grants, both) || r.DecidedBy == nil || *r.DecidedBy != owner.ID {
			t.Fatalf("approved %+v", r)
		}
		if r := enrollOf(b); r.Status != store.EnrollPending {
			t.Fatalf("skipped %+v", r)
		}
		if _, err := p.st.ApproveHostApproval(p.ctx, hash, owner.ID, []string{b.UserCode}, nil, later); !errors.Is(err, store.ErrRequestUsed) {
			t.Fatalf("second approve %v", err)
		}
		if of, err := p.st.HostApprovalOf(p.ctx, a.ID); err != nil || !slices.Equal(of, hash) {
			t.Fatalf("request of a: %x %v", of, err)
		}
		for _, m := range []store.EnrollRequest{b, d} {
			if _, err := p.st.HostApprovalOf(p.ctx, m.ID); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("not approved by it %v", err)
			}
		}

		// A machine that moved since the lookup refuses the create as a whole.
		if _, _, err := create(owner.ID, org, nil, later, b, a); !errors.Is(err, store.ErrState) {
			t.Fatalf("moved %v", err)
		}
		if x := enrollOf(b).ExpiresAt; !x.Equal(b.CreatedAt.Add(store.HostApprovalWait)) {
			t.Fatalf("b %v", x)
		}
		// Decline decides no machine, and frees the slot.
		second, _, err := create(owner.ID, org, nil, later, b)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.st.DeclineHostApproval(p.ctx, second, other.ID, later); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("decline by another %v", err)
		}
		if err := p.st.DeclineHostApproval(p.ctx, second, owner.ID, later); err != nil {
			t.Fatal(err)
		}
		if err := p.st.DeclineHostApproval(p.ctx, second, owner.ID, later); !errors.Is(err, store.ErrRequestUsed) {
			t.Fatalf("decline twice %v", err)
		}
		if r := enrollOf(b); r.Status != store.EnrollPending {
			t.Fatalf("declined %+v", r)
		}
		third, r3, err := create(owner.ID, org, nil, later, b)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.st.ApproveHostApproval(p.ctx, third, owner.ID, []string{b.UserCode}, nil, r3.ExpiresAt); !errors.Is(err, store.ErrRequestExpired) {
			t.Fatalf("expired %v", err)
		}

		// The limit of open requests, one per org.
		for i := range store.MaxOpenRequests + 1 {
			slug := "ha" + string(rune('a'+i)) + "-" + p.tag
			// A new owner each time: one person owns only so many.
			o, err := p.st.CreateOrg(p.ctx, p.user(slug).ID, slug, slug, "", p.at)
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = create(owner.ID, o.ID, nil, later, b)
			if i < store.MaxOpenRequests-1 && err != nil || i >= store.MaxOpenRequests-1 && !errors.Is(err, store.ErrTooManyHostApprovals) {
				t.Fatalf("open %d: %v", i, err)
			}
		}
		// The sweep drops what ended or expired before the cutoff.
		if err := p.st.DeleteOldHostApprovals(p.ctx, later.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, err := p.st.GetHostApproval(p.ctx, hash); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("not swept %v", err)
		}
		if _, err := p.st.GetHostApproval(p.ctx, third); err != nil {
			t.Fatalf("swept early %v", err)
		}
	})
}

// TestHostApprovalConcurrentApprove: two approvals of one request at the same
// moment, one wins.
func TestHostApprovalConcurrentApprove(t *testing.T) {
	runParity(t, func(p parity) {
		owner := p.user("hac")
		org := p.org(owner.ID)
		a, _ := p.openEnroll("192.0.2.78", "a", p.at)
		_, hash, _ := secret.NewToken()
		if _, err := p.st.CreateHostApproval(p.ctx, hash, approvalRow(owner.ID, org, nil, p.at, a)); err != nil {
			p.t.Fatal(err)
		}
		errs := make(chan error, 4)
		for range cap(errs) {
			go func() {
				_, err := p.st.ApproveHostApproval(p.ctx, hash, owner.ID, []string{a.UserCode}, nil, p.at)
				errs <- err
			}()
		}
		won := 0
		for range cap(errs) {
			if err := <-errs; err == nil {
				won++
			} else if !errors.Is(err, store.ErrRequestUsed) {
				p.t.Fatal(err)
			}
		}
		if won != 1 {
			p.t.Fatalf("%d approvals won", won)
		}
	})
}

// TestHostApprovalRequestsAsAPIRole runs every store method through a
// deploybot_api login, the way the server connects, so a missing grant fails
// here.
func TestHostApprovalRequestsAsAPIRole(t *testing.T) {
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
	t.Cleanup(d.Close)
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
	owner := catalogUser(t, d, ctx, "ha-api-"+tag, at)
	home := catalogProject(t, d, ctx, owner.ID, "HAApi", "haapi"+tag, at)
	p := parity{t: t, st: api, ctx: ctx, at: at, tag: tag}
	a, _ := p.openEnroll("192.0.2.79", "a", at)
	grant := []store.TokenGrant{{ProjectID: home.ID, Level: "deploy"}}
	create := func() []byte {
		t.Helper()
		_, hash, _ := secret.NewToken()
		if _, err := api.CreateHostApproval(ctx, hash, approvalRow(owner.ID, home.OrgID, grant, at, a)); err != nil {
			t.Fatalf("create as deploybot_api: %v", err)
		}
		return hash
	}
	if err := api.DeclineHostApproval(ctx, create(), owner.ID, at); err != nil {
		t.Fatalf("decline as deploybot_api: %v", err)
	}
	hash := create()
	if _, err := api.ListOpenRequests(ctx, owner.ID, at, 60); err != nil {
		t.Fatalf("open list as deploybot_api: %v", err)
	}
	if r, err := api.ApproveHostApproval(ctx, hash, owner.ID, []string{a.UserCode}, grant, at); err != nil || approvalItems(r) != "approved" {
		t.Fatalf("approve as deploybot_api: %v %+v", err, r)
	}
	if _, err := api.HostApprovalOf(ctx, a.ID); err != nil {
		t.Fatalf("request of a machine as deploybot_api: %v", err)
	}
	if err := api.DeleteOldHostApprovals(ctx, at.Add(-24*time.Hour)); err != nil {
		t.Fatalf("sweep as deploybot_api: %v", err)
	}
}
