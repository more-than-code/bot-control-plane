package db

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

// What a host is made of (api-v1 v1.110, migration 0067).

const (
	specsMigration = "0067_host_specs.sql"
	specsDown      = "0067_host_specs.down.sql"
)

func testSpecs() store.HostSpecs {
	machine, cpus, memory := "Google Compute Engine", 2, int64(2072449024)
	provider, region := "gcp", "australia-southeast1"
	return store.HostSpecs{Machine: &machine, CPUs: &cpus, MemoryBytes: &memory, Provider: &provider, Region: &region}
}

func TestSpecsMigrationText(t *testing.T) {
	if !numberedSQL(specsMigration) || numberedSQL(specsDown) {
		t.Fatal("0067 numbering")
	}
	body, err := migrations.FS.ReadFile(specsMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	if stmts := splitSQL(string(body)); len(stmts) != 2 {
		t.Fatalf("0067 splits into %d statements, want 2", len(stmts))
	}
	down, err := migrations.FS.ReadFile(specsDown)
	if err != nil || !strings.Contains(string(down), "DELETE FROM app.schema_migrations WHERE name = '"+specsMigration+"'") {
		t.Fatalf("down script %v", err)
	}
}

// TestSpecsMigration runs 0067 up, down, and up again on a test database.
func TestSpecsMigration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, url := openCopyTestDB(t, ctx)
	column := func() (n int) {
		t.Helper()
		if err := d.pool.QueryRow(ctx, `
SELECT count(*)::int FROM information_schema.columns
WHERE table_schema = 'app' AND table_name = 'hosts' AND column_name = 'specs'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	restore := func(ctx context.Context) error {
		if _, err := d.pool.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = $1`, specsMigration); err != nil {
			return err
		}
		return Migrate(ctx, url)
	}
	if column() != 1 {
		t.Fatal("0067 not applied")
	}
	down, err := migrations.FS.ReadFile(specsDown)
	if err != nil {
		t.Fatal(err)
	}
	restored := false
	t.Cleanup(func() {
		if restored {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if err := restore(ctx); err != nil {
			t.Error(err)
		}
	})
	if _, err := d.pool.Exec(ctx, "SET ROLE deploybot_owner;\n"+string(down)+"\nRESET ROLE;"); err != nil {
		t.Fatalf("down: %v", err)
	}
	if column() != 0 {
		t.Fatal("down left the column")
	}
	if err := restore(ctx); err != nil {
		t.Fatalf("up again: %v", err)
	}
	restored = true
	if column() != 1 {
		t.Fatal("up again left no column")
	}
}

func TestParityHostSpecs(t *testing.T) {
	runParity(t, func(p parity) {
		t := p.t
		owner := p.user("hs")
		org := p.org(owner.ID)
		project := p.project(org, owner.ID, "hs-"+p.tag)
		host := p.enroll(org, &store.TokenGrant{ProjectID: project.ID, Level: "deploy"}, owner.ID, "specs-"+p.tag)
		if got, err := p.st.GetHost(p.ctx, host.ID); err != nil || got.Specs != nil {
			t.Fatalf("before a report: %#v %v", got.Specs, err)
		}
		if err := p.st.SetHostSpecs(p.ctx, host.ID, testSpecs()); err != nil {
			t.Fatal(err)
		}
		want, _ := json.Marshal(testSpecs())
		check := func(where string, got store.Host, err error) {
			t.Helper()
			if raw, _ := json.Marshal(got.Specs); err != nil || string(raw) != string(want) {
				t.Fatalf("%s: %s %v", where, raw, err)
			}
		}
		got, err := p.st.GetHost(p.ctx, host.ID)
		check("read", got, err)
		list, _, err := p.st.ListHosts(p.ctx, project.ID, 10, nil)
		if len(list) != 1 {
			t.Fatalf("list %d %v", len(list), err)
		}
		check("list", list[0], err)
		if err := p.st.SetHostSpecs(p.ctx, uuid.New(), testSpecs()); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("unknown host: %v", err)
		}
	})
}

// TestHostSpecsAsAPIRole writes and reads the column as deploybot_api.
func TestHostSpecsAsAPIRole(t *testing.T) {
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
	var role string
	if err := api.pool.QueryRow(ctx, `SELECT current_user`).Scan(&role); err != nil || role != "deploybot_api" {
		t.Fatalf("api login is %q (%v), want deploybot_api", role, err)
	}
	p := parity{t: t, st: d, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]}
	owner := p.user("hr")
	host := p.enroll(p.org(owner.ID), nil, owner.ID, "role-"+p.tag)
	if err := api.SetHostSpecs(ctx, host.ID, testSpecs()); err != nil {
		t.Fatalf("write as deploybot_api: %v", err)
	}
	if got, err := api.GetHost(ctx, host.ID); err != nil || got.Specs == nil || *got.Specs.CPUs != 2 {
		t.Fatalf("read as deploybot_api: %#v %v", got.Specs, err)
	}
}
