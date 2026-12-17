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

// TestOwnerRenamedAsAPIRole runs the same checks, and the fallback cases,
// as deploybot_api, so a missing grant on the insert or the audit fails here.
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
	ownerFallbackChecks(parity{t: t, st: api, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]})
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

// TestParityOwnerFallbackCases: the v1.73 spec cases for the row that
// holds the fallback name (DD n51h): a row of the reporting project whose
// ownership ended is reused only for the same container, ownership that
// ends and comes back keeps the row, and an org-level row at the fallback
// name follows the v1.69 rule.
func TestParityOwnerFallbackCases(t *testing.T) {
	runParity(t, ownerFallbackChecks)
}

func ownerFallbackChecks(p parity) {
	owner := p.user("of")
	org := p.org(owner.ID)
	a := p.project(org, owner.ID, "ofa"+p.tag)
	b := p.project(org, owner.ID, "ofb"+p.tag)
	img, err := catalog.BuildImage("serve", []byte(`{"kind":"service","image":"serve"}`), nil, nil)
	if err != nil {
		p.t.Fatal(err)
	}
	str := func(s string) *string { return &s }
	hostFor := func(name string) store.Host {
		p.t.Helper()
		h := p.enroll(org, nil, owner.ID, name)
		for _, pr := range []store.Project{a, b} {
			if _, _, err := p.st.PutHostAccess(p.ctx, h.ID, pr.ID, "deploy", owner.ID, p.at); err != nil {
				p.t.Fatal(err)
			}
		}
		return h
	}
	for _, pr := range []store.Project{a, b} {
		if _, err := p.st.CreateCatalogEntry(p.ctx, pr.ID, store.CatalogWrite{Name: "serve", Kind: "image", ImageRaw: json.RawMessage(catalog.SpecJSON(img)),
			SpecHash: strings.Repeat("a", 64), CommandDisplay: "serve", Actor: owner.ID, At: p.at}); err != nil {
			p.t.Fatal(err)
		}
	}
	report := func(h store.Host, at time.Time, items ...store.Discovered) {
		p.t.Helper()
		if err := p.st.UpsertDiscovered(p.ctx, h.ID, items, at, true, true); err != nil {
			p.t.Fatal(err)
		}
	}
	aServe := store.Discovered{Name: "serve", Kind: "container", ContainerName: str(a.Slug + "-serve"),
		Owner: &store.DiscoveredOwner{Kind: "image", Project: a.Slug, Entry: "serve"}}
	bServe := store.Discovered{Name: "serve-2", Kind: "container", ContainerName: str(b.Slug + "-serve"),
		Owner: &store.DiscoveredOwner{Kind: "image", Project: b.Slug, Entry: "serve"}}
	fallback := b.Slug + "-serve"

	// Ownership ends, then comes back: the same row is owned again.
	h1 := hostFor("of1")
	report(h1, p.at, aServe, bServe)
	first := p.service(h1.ID, fallback)
	report(h1, p.at.Add(time.Minute), aServe, store.Discovered{Name: fallback, Kind: "container", ContainerName: str(b.Slug + "-serve")})
	if got := p.service(h1.ID, fallback); got.ID != first.ID || got.Source != "discovered" || got.ProjectID == nil || *got.ProjectID != b.ID || got.CatalogEntry != nil {
		p.t.Fatalf("ownership ended: %+v", got)
	}
	report(h1, p.at.Add(2*time.Minute), aServe, bServe)
	if got := p.service(h1.ID, fallback); got.ID != first.ID || got.Source != "owned" || got.CatalogEntry == nil || *got.CatalogEntry != "serve" {
		p.t.Fatalf("re-owned: %+v", got)
	}

	// An org-level row of another container at the fallback name: v1.69
	// renames it out of the way and B's entry takes the name.
	h2 := hostFor("of2")
	report(h2, p.at, aServe, store.Discovered{Name: fallback, Kind: "container", ContainerName: str("other")})
	other := p.service(h2.ID, fallback)
	if other.ProjectID != nil {
		p.t.Fatalf("hand-run row %+v", other)
	}
	report(h2, p.at.Add(time.Minute), aServe, bServe)
	if got := p.service(h2.ID, fallback); got.ID == other.ID || got.ProjectID == nil || *got.ProjectID != b.ID || got.CatalogEntry == nil || *got.CatalogEntry != "serve" {
		p.t.Fatalf("org-level row of another container: %+v", got)
	}

	// A row of B whose ownership ended but that is another container keeps
	// its name; B's entry takes the next one.
	h3 := hostFor("of3")
	report(h3, p.at, aServe, bServe)
	mine := p.service(h3.ID, fallback)
	// B's row now names another container and its ownership ends.
	report(h3, p.at.Add(time.Minute), aServe, store.Discovered{Name: fallback, Kind: "container", ContainerName: str("other")})
	report(h3, p.at.Add(2*time.Minute), aServe, bServe)
	if got := p.service(h3.ID, fallback); got.ID != mine.ID || got.Source != "discovered" || got.CatalogEntry != nil {
		p.t.Fatalf("B's row of another container was taken over: %+v", got)
	}
	if got := p.service(h3.ID, fallback+"-2"); got.ProjectID == nil || *got.ProjectID != b.ID || got.Source != "owned" || got.CatalogEntry == nil || *got.CatalogEntry != "serve" {
		p.t.Fatalf("B's entry row %+v", got)
	}

	// An org-level row of the same container at the fallback name is a
	// conflict, as v1.69: B's entry gets no row.
	h4 := hostFor("of4")
	report(h4, p.at, aServe, store.Discovered{Name: fallback, Kind: "container", ContainerName: str(b.Slug + "-serve")})
	same := p.service(h4.ID, fallback)
	report(h4, p.at.Add(time.Minute), aServe, bServe)
	if got := p.service(h4.ID, fallback); got.ID != same.ID || got.ProjectID != nil || got.Source != "discovered" {
		p.t.Fatalf("org-level row of the same container: %+v", got)
	}
	items, err := p.st.ListServices(p.ctx, h4.ID, nil, p.at)
	if err != nil {
		p.t.Fatal(err)
	}
	for _, s := range items {
		if s.ProjectID != nil && *s.ProjectID == b.ID {
			p.t.Fatalf("B got a row beside the conflict: %+v", s)
		}
	}
}
