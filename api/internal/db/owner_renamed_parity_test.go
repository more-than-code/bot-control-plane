package db

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// TestParityOwnerRenamed: two projects deploy an entry with the same name to
// one host. The first keeps the name; the second's owned row is stored as
// <slug>-<entry> with catalog_entry the entry name, so its copies and routes
// are found (api-v1 v1.73, DD gwga).
func TestParityOwnerRenamed(t *testing.T) {
	runParity(t, ownerRenamedChecks)
}

// TestOwnerRenamedAsAPIRole runs the same checks as deploybot_api, so a
// missing grant on the insert or the audit fails here.
func TestOwnerRenamedAsAPIRole(t *testing.T) {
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
	ownerRenamedChecks(parity{t: t, st: api, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]})
}

func ownerRenamedChecks(p parity) {
	owner := p.user("or")
	org := p.org(owner.ID)
	a := p.project(org, owner.ID, "ora"+p.tag)
	b := p.project(org, owner.ID, "orb"+p.tag)
	host := p.enroll(org, nil, owner.ID, "or")
	img, err := catalog.BuildImage("serve", []byte(`{"kind":"service","image":"serve"}`), nil, nil)
	if err != nil {
		p.t.Fatal(err)
	}
	for _, pr := range []store.Project{a, b} {
		if _, _, err := p.st.PutHostAccess(p.ctx, host.ID, pr.ID, "deploy", owner.ID, p.at); err != nil {
			p.t.Fatal(err)
		}
		for _, name := range []string{"serve", "web"} {
			if _, err := p.st.CreateCatalogEntry(p.ctx, pr.ID, store.CatalogWrite{Name: name, Kind: "image", ImageRaw: json.RawMessage(catalog.SpecJSON(img)),
				SpecHash: strings.Repeat("a", 64), CommandDisplay: "serve", Actor: owner.ID, At: p.at}); err != nil {
				p.t.Fatal(err)
			}
		}
	}
	str := func(s string) *string { return &s }
	report := func(at time.Time, items ...store.Discovered) {
		p.t.Helper()
		if err := p.st.UpsertDiscovered(p.ctx, host.ID, items, at, true, true); err != nil {
			p.t.Fatal(err)
		}
	}
	owned := func(pr store.Project, name, entry string) store.Discovered {
		return store.Discovered{Name: name, Kind: "container", ContainerName: str(pr.Slug + "-" + entry),
			Owner: &store.DiscoveredOwner{Kind: "image", Project: pr.Slug, Entry: entry}}
	}
	// A deploys first and owns "serve" and "web".
	report(p.at, owned(a, "serve", "serve"), owned(a, "web", "web"))
	aServe := p.service(host.ID, "serve")
	// B deploys the same names. A hand-run container already holds B's
	// first choice for "web", so B's web gets the next one.
	hand := b.Slug + "-web"
	items := []store.Discovered{
		owned(a, "serve", "serve"), owned(a, "web", "web"),
		owned(b, "serve-2", "serve"), owned(b, "web-2", "web"),
		{Name: hand, Kind: "container", ContainerName: str("hand")},
	}
	report(p.at, items...)
	report(p.at.Add(time.Minute), items...)

	if got := p.service(host.ID, "serve"); got.ID != aServe.ID || got.ProjectID == nil || *got.ProjectID != a.ID || got.GoneAt != nil {
		p.t.Fatalf("A's row %+v", got)
	}
	bServe := p.service(host.ID, b.Slug+"-serve")
	if bServe.Source != "owned" || bServe.ProjectID == nil || *bServe.ProjectID != b.ID || bServe.CatalogEntry == nil || *bServe.CatalogEntry != "serve" || bServe.GoneAt != nil {
		p.t.Fatalf("B's serve row %+v", bServe)
	}
	if !bServe.LastSeenAt.Equal(p.at.Add(time.Minute)) {
		p.t.Fatalf("B's serve row not updated by the second report: %v", bServe.LastSeenAt)
	}
	bWeb := p.service(host.ID, b.Slug+"-web-2")
	if bWeb.ProjectID == nil || *bWeb.ProjectID != b.ID || bWeb.CatalogEntry == nil || *bWeb.CatalogEntry != "web" {
		p.t.Fatalf("B's web row %+v", bWeb)
	}
	if h := p.service(host.ID, hand); h.ProjectID != nil || h.Source != "discovered" {
		p.t.Fatalf("hand-run row %+v", h)
	}
	hosts, err := p.st.EntryHosts(p.ctx, b.ID)
	if err != nil {
		p.t.Fatal(err)
	}
	if len(hosts["serve"]) != 1 || hosts["serve"][0] != host.ID || len(hosts["web"]) != 1 {
		p.t.Fatalf("B's entry hosts %v", hosts)
	}

	rows, _, err := p.st.ListOrgAudit(p.ctx, org, 100, nil)
	if err != nil {
		p.t.Fatal(err)
	}
	renamed, conflicts := map[string]bool{}, 0
	for _, r := range rows {
		switch r.Action {
		case "service.owner_renamed":
			var d struct {
				Name, StoredAs, Project, Entry, Held string
			}
			var raw map[string]string
			_ = json.Unmarshal(r.Detail, &raw)
			d.Name, d.StoredAs, d.Project, d.Entry, d.Held = raw["name"], raw["stored_as"], raw["project"], raw["entry"], raw["held_by_project"]
			if r.Decision != "allowed" || r.ServiceID == nil || d.Project != b.Slug || d.Held != a.ID.String() || d.Name != d.Entry || renamed[d.StoredAs] {
				p.t.Fatalf("renamed audit %+v %s", r, r.Detail)
			}
			renamed[d.StoredAs] = true
			if (d.StoredAs == bServe.Name && *r.ServiceID != bServe.ID) || (d.StoredAs == bWeb.Name && *r.ServiceID != bWeb.ID) {
				p.t.Fatalf("renamed audit service %+v", r)
			}
		case "service.owner_conflict":
			conflicts++
		}
	}
	if len(renamed) != 2 || !renamed[bServe.Name] || !renamed[bWeb.Name] || conflicts != 0 {
		p.t.Fatalf("renamed %v conflicts %d", renamed, conflicts)
	}

	// The hand-run container goes away, freeing B's first choice. B's web
	// keeps its row and name: a lower candidate is not preferred over the
	// project's live row for the entry (DD re3c).
	report(p.at.Add(2*time.Minute), items[:4]...)
	if got := p.service(host.ID, b.Slug+"-web-2"); got.ID != bWeb.ID || got.GoneAt != nil || !got.LastSeenAt.Equal(p.at.Add(2*time.Minute)) {
		p.t.Fatalf("B's web row moved: %+v", got)
	}
	if got := p.service(host.ID, hand); got.Source != "discovered" || got.ProjectID != nil || got.GoneAt == nil {
		p.t.Fatalf("freed name %+v", got)
	}
}
