package db

import (
	"bytes"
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

// api-v1 v1.79 (DD f76v, migration 0050): a delete plan may carry
// {"remove_containers": true}, a remove_leftover plan names one host, and
// EntryContainerHosts finds the hosts that still report an entry's container.

const removeContainersMigration = "0050_catalog_remove_containers.sql"

// removeContainersChecks runs the store cases on st. ownerSt enrolls the
// host and writes the catalog entry (the API role cannot create users).
func removeContainersChecks(t *testing.T, ctx context.Context, st, ownerSt store.Store, owner uuid.UUID, project store.Project, host store.Host, at time.Time) {
	t.Helper()
	if _, err := ownerSt.CreateCatalogEntry(ctx, project.ID, dbImageWrite(t, "web", `{"kind":"service","image":"nginx"}`, owner, at)); err != nil {
		t.Fatal(err)
	}
	container := project.Slug + "-web"
	report := func(owned bool) {
		t.Helper()
		item := store.Discovered{Name: container, Kind: "container", ContainerName: &container}
		if owned {
			item.Owner = &store.DiscoveredOwner{Kind: "image", Project: project.Slug, Entry: "web"}
		}
		if err := st.UpsertDiscovered(ctx, host.ID, []store.Discovered{item}, at, true, true); err != nil {
			t.Fatal(err)
		}
	}
	hostsOf := func(name string) []uuid.UUID {
		t.Helper()
		hosts, err := st.EntryContainerHosts(ctx, project.ID, "web", name)
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]uuid.UUID, len(hosts))
		for i, h := range hosts {
			ids[i] = h.ID
		}
		return ids
	}
	if got := hostsOf(""); len(got) != 0 {
		t.Fatalf("no report yet %v", got)
	}
	report(true)
	if got := hostsOf(""); len(got) != 1 || got[0] != host.ID {
		t.Fatalf("owned %v", got)
	}
	if _, err := ownerSt.DeleteCatalogEntry(ctx, project.ID, "web"); err != nil {
		t.Fatal(err)
	}
	// Until the next report the owned row still names the entry.
	if got := hostsOf(container); len(got) != 1 {
		t.Fatalf("owned after delete %v", got)
	}
	report(false)
	if got := hostsOf(""); len(got) != 0 {
		t.Fatalf("owned only, after the discovered report %v", got)
	}
	if got := hostsOf(container); len(got) != 1 || got[0] != host.ID {
		t.Fatalf("discovered %v", got)
	}
	if got := hostsOf("other-web"); len(got) != 0 {
		t.Fatalf("other name %v", got)
	}

	put := func(c store.CatalogWriteConfirmation) []byte {
		t.Helper()
		_, hash, err := secret.NewToken()
		if err != nil {
			t.Fatal(err)
		}
		c.UserID, c.ProjectID = owner, project.ID
		c.RequestHash, c.IdempotencyKey = bytes.Repeat([]byte{5}, 32), "rc-"+uuid.NewString()[:8]
		c.CreatedAt, c.ExpiresAt = at, at.Add(5*time.Minute)
		if err := st.PutCatalogWriteConfirmation(ctx, hash, c); err != nil {
			t.Fatalf("put %s: %v", c.Action, err)
		}
		return hash
	}
	hostID := host.ID
	leftover := put(store.CatalogWriteConfirmation{Action: "remove_leftover", EntryName: "web", HostID: &hostID})
	got, err := st.GetCatalogWriteConfirmation(ctx, leftover)
	if err != nil || got.HostID == nil || *got.HostID != host.ID || got.Body != nil || got.BaseSpecHash != "" {
		t.Fatalf("leftover plan %+v %v", got, err)
	}
	deleting := put(store.CatalogWriteConfirmation{Action: "delete", EntryName: "api", BaseSpecHash: strings.Repeat("a", 64), Body: []byte(`{"remove_containers": true}`)})
	got, err = st.GetCatalogWriteConfirmation(ctx, deleting)
	if err != nil || got.HostID != nil || !store.SameJSON(got.Body, []byte(`{"remove_containers":true}`)) {
		t.Fatalf("delete plan %+v %v", got, err)
	}
	if err := st.MarkCatalogWriteConfirmationUsed(ctx, deleting, owner, at); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("mark a delete plan %v", err)
	}
	if err := st.MarkCatalogWriteConfirmationUsed(ctx, leftover, uuid.New(), at); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("mark another user's plan %v", err)
	}
	if err := st.MarkCatalogWriteConfirmationUsed(ctx, leftover, owner, at.Add(10*time.Minute)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("mark an expired plan %v", err)
	}
	if err := st.MarkCatalogWriteConfirmationUsed(ctx, leftover, owner, at); err != nil {
		t.Fatalf("mark %v", err)
	}
	if err := st.MarkCatalogWriteConfirmationUsed(ctx, leftover, owner, at); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("mark twice %v", err)
	}
	if got, _ := st.GetCatalogWriteConfirmation(ctx, leftover); got.UsedAt == nil {
		t.Fatal("used_at not set")
	}
}

func TestParityRemoveContainers(t *testing.T) {
	runParity(t, func(p parity) {
		owner := p.user("rc")
		org := p.org(owner.ID)
		project := p.project(org, owner.ID, "rc")
		host := p.enroll(org, &store.TokenGrant{ProjectID: project.ID, Level: "deploy"}, owner.ID, "rc")
		removeContainersChecks(p.t, p.ctx, p.st, p.st, owner.ID, project, host, p.at)
		// A revoked host is left out: nothing can reach it.
		if err := p.st.RevokeHost(p.ctx, host.ID, p.at); err != nil {
			p.t.Fatal(err)
		}
		if hosts, err := p.st.EntryContainerHosts(p.ctx, project.ID, "web", project.Slug+"-web"); err != nil || len(hosts) != 0 {
			p.t.Fatalf("revoked host listed %v %v", hosts, err)
		}
	})
}

// TestRemoveContainersAsAPIRole runs the v1.79 store code as deploybot_api.
func TestRemoveContainersAsAPIRole(t *testing.T) {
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
		t.Fatalf("api login is %q (%v), want deploybot_api", role, err)
	}
	p := parity{t: t, st: d, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]}
	owner := p.user("rcapi")
	org := p.org(owner.ID)
	project := p.project(org, owner.ID, "rcapi")
	host := p.enroll(org, &store.TokenGrant{ProjectID: project.ID, Level: "deploy"}, owner.ID, "rcapi")
	removeContainersChecks(t, ctx, api, d, owner.ID, project, host, p.at)
}

// TestRemoveContainersMigration: 0050 accepts the new plan shapes only;
// its down script deletes them and restores the 0043 checks; up again
// accepts them.
func TestRemoveContainersMigration(t *testing.T) {
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip()
	}
	lockMigrations(t)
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
	t.Cleanup(func() { restoreRemoveContainers(url) })
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	p := parity{t: t, st: d, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]}
	owner := p.user("rcmig")
	org := p.org(owner.ID)
	proj := p.project(org, owner.ID, "rcmig")
	host := p.enroll(org, &store.TokenGrant{ProjectID: proj.ID, Level: "deploy"}, owner.ID, "rcmig")
	base := strings.Repeat("a", 64)
	plan := func(action, base, body string, hostID *uuid.UUID) error {
		_, hash, err := secret.NewToken()
		if err != nil {
			t.Fatal(err)
		}
		var raw []byte
		if body != "" {
			raw = []byte(body)
		}
		return d.PutCatalogWriteConfirmation(ctx, hash, store.CatalogWriteConfirmation{
			UserID: owner.ID, ProjectID: proj.ID, Action: action, EntryName: "web", BaseSpecHash: base,
			Body: raw, RequestHash: bytes.Repeat([]byte{2}, 32), IdempotencyKey: "mig-" + uuid.NewString()[:8],
			CreatedAt: p.at, ExpiresAt: p.at.Add(5 * time.Minute), HostID: hostID,
		})
	}
	hostID := host.ID
	for _, ok := range []struct {
		action, base, body string
		host               *uuid.UUID
	}{
		{"delete", base, "", nil},
		{"delete", base, `{"remove_containers":true}`, nil},
		{"remove_leftover", "", "", &hostID},
	} {
		if err := plan(ok.action, ok.base, ok.body, ok.host); err != nil {
			t.Fatalf("%s %s: %v", ok.action, ok.body, err)
		}
	}
	for _, bad := range []struct {
		action, base, body string
		host               *uuid.UUID
	}{
		{"delete", base, `{"remove_containers":false}`, nil},
		{"delete", base, `{"source":"web"}`, nil},
		{"delete", base, "", &hostID},
		{"create", "", `{"kind":"service"}`, &hostID},
		{"remove_leftover", "", "", nil},
		{"remove_leftover", base, "", &hostID},
		{"remove_leftover", "", `{"remove_containers":true}`, &hostID},
	} {
		if err := plan(bad.action, bad.base, bad.body, bad.host); !checkViolation(err) {
			t.Fatalf("%s base=%t body=%s host=%t: %v", bad.action, bad.base != "", bad.body, bad.host != nil, err)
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
	down, err := migrations.FS.ReadFile("0050_catalog_remove_containers.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(down), "DELETE FROM app.schema_migrations WHERE name = '"+removeContainersMigration+"'") {
		t.Fatal("down script does not document the schema_migrations delete")
	}
	dropRemoveContainers(t, ctx, conn)
	var n int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM app.catalog_write_confirmations WHERE project_id = $1::uuid`, proj.ID.String()).Scan(&n); err != nil || n != 1 {
		t.Fatalf("down kept %d plans (want the plain delete only) %v", n, err)
	}
	var cols int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema = 'app' AND table_name = 'catalog_write_confirmations' AND column_name = 'host_id'`).Scan(&cols); err != nil || cols != 0 {
		t.Fatalf("host_id column after down %d %v", cols, err)
	}
	if _, err := d.pool.Exec(ctx, `
INSERT INTO app.catalog_write_confirmations (token_hash, user_id, project_id, action, entry_name, base_spec_hash, body, request_hash, idempotency_key, created_at, expires_at)
VALUES ($1, $2::uuid, $3::uuid, 'delete', 'web', $4, '{"remove_containers": true}'::jsonb, $5, 'mig-down', $6, $7)
`, bytes.Repeat([]byte{9}, 32), owner.ID.String(), proj.ID.String(), base, bytes.Repeat([]byte{2}, 32), p.at, p.at.Add(5*time.Minute)); !checkViolation(err) {
		t.Fatalf("delete with body after down %v", err)
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("up again: %v", err)
	}
	if err := plan("remove_leftover", "", "", &hostID); err != nil {
		t.Fatalf("leftover plan after up again: %v", err)
	}
}

// dropRemoveContainers runs the 0050 down script and forgets 0050, so the
// next Migrate applies it again. Tests that roll back 0043 or 0013 call it
// first (down and forget, newest first).
func dropRemoveContainers(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	body, err := migrations.FS.ReadFile("0050_catalog_remove_containers.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0050 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+removeContainersMigration+`'`); err != nil {
		t.Fatal(err)
	}
}

// restoreRemoveContainers re-applies 0050 when a failed run left it down.
func restoreRemoveContainers(url string) {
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
	var n int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema = 'app' AND table_name = 'catalog_write_confirmations' AND column_name = 'host_id'`).Scan(&n); err != nil || n == 1 {
		return
	}
	if _, err := d.pool.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+removeContainersMigration+`'`); err != nil {
		return
	}
	_ = Migrate(ctx, url)
}
