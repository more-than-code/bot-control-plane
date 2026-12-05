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

// TestParityOwnerTakeover: an owned report takes its name from an org-level
// discovered row of a different container or unit; the old row is renamed,
// marked gone and kept at org level. A row of the same container (what
// reassign=org leaves) stays a conflict (api-v1 v1.69).
func TestParityOwnerTakeover(t *testing.T) {
	runParity(t, ownerTakeoverChecks)
}

// TestOwnerTakeoverAsAPIRole runs the same checks as deploybot_api, so a
// missing grant on the rename or the audit fails here.
func TestOwnerTakeoverAsAPIRole(t *testing.T) {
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
	ownerTakeoverChecks(parity{t: t, st: api, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]})
}

func ownerTakeoverChecks(p parity) {
	owner := p.user("ot")
	org := p.org(owner.ID)
	pr := p.project(org, owner.ID, "ot"+p.tag)
	host := p.enroll(org, nil, owner.ID, "ot")
	if _, _, err := p.st.PutHostAccess(p.ctx, host.ID, pr.ID, "deploy", owner.ID, p.at); err != nil {
		p.t.Fatal(err)
	}
	img, err := catalog.BuildImage("adminer", []byte(`{"kind":"service","image":"adminer"}`), nil, nil)
	if err != nil {
		p.t.Fatal(err)
	}
	for _, name := range []string{"adminer", "same", "unit"} {
		if _, err := p.st.CreateCatalogEntry(p.ctx, pr.ID, store.CatalogWrite{Name: name, Kind: "image", ImageRaw: json.RawMessage(catalog.SpecJSON(img)),
			SpecHash: strings.Repeat("a", 64), CommandDisplay: "adminer", Actor: owner.ID, At: p.at}); err != nil {
			p.t.Fatal(err)
		}
	}
	str := func(s string) *string { return &s }
	report := func(items ...store.Discovered) {
		p.t.Helper()
		if err := p.st.UpsertDiscovered(p.ctx, host.ID, items, p.at, true, true); err != nil {
			p.t.Fatal(err)
		}
	}
	owned := func(entry string) store.Discovered {
		return store.Discovered{Name: entry, Kind: "container", ContainerName: str(pr.Slug + "-" + entry),
			Owner: &store.DiscoveredOwner{Kind: "image", Project: pr.Slug, Entry: entry}}
	}
	// Hand-run containers first: org-level rows "adminer" and "same"
	// (the latter already named like the owned container), and a unit row.
	report(
		store.Discovered{Name: "adminer", Kind: "container", ContainerName: str("adminer")},
		store.Discovered{Name: "same", Kind: "container", ContainerName: str(pr.Slug + "-same")},
		store.Discovered{Name: "unit", Kind: "systemd", SystemdUnit: str("unit.service"), SystemdScope: str("system")},
	)
	old := p.service(host.ID, "adminer")
	// The deploy: the agent reports the owned container under the entry's
	// name and the hand-run one as adminer-2.
	report(owned("adminer"), store.Discovered{Name: "adminer-2", Kind: "container", ContainerName: str("adminer")}, owned("same"), owned("unit"))

	got := p.service(host.ID, "adminer")
	if got.Source != "owned" || got.ProjectID == nil || *got.ProjectID != pr.ID || got.CatalogEntry == nil || *got.CatalogEntry != "adminer" || got.ID == old.ID {
		p.t.Fatalf("owned row %+v", got)
	}
	renamed := p.service(host.ID, "adminer-3")
	if renamed.ID != old.ID || renamed.ProjectID != nil || renamed.Source != "discovered" || renamed.GoneAt == nil {
		p.t.Fatalf("renamed row %+v", renamed)
	}
	if hand := p.service(host.ID, "adminer-2"); hand.ProjectID != nil || hand.GoneAt != nil {
		p.t.Fatalf("hand-run row %+v", hand)
	}
	// A systemd row is a different workload from a container too.
	if u := p.service(host.ID, "unit"); u.Source != "owned" {
		p.t.Fatalf("unit row %+v", u)
	}
	// Same container: still org-level, a conflict as before.
	if same := p.service(host.ID, "same"); same.ProjectID != nil || same.Source != "discovered" {
		p.t.Fatalf("same-container row claimed %+v", same)
	}
	rows, _, err := p.st.ListOrgAudit(p.ctx, org, 100, nil)
	if err != nil {
		p.t.Fatal(err)
	}
	takeovers, conflicts := 0, 0
	for _, a := range rows {
		switch a.Action {
		case "service.owner_takeover":
			takeovers++
			var d struct {
				Name      string `json:"name"`
				RenamedTo string `json:"renamed_to"`
			}
			_ = json.Unmarshal(a.Detail, &d)
			if a.Decision != "allowed" || a.ServiceID == nil {
				p.t.Fatalf("takeover audit %+v", a)
			}
			if *a.ServiceID == old.ID && (d.Name != "adminer" || d.RenamedTo != "adminer-3") {
				p.t.Fatalf("takeover detail %s", a.Detail)
			}
		case "service.owner_conflict":
			conflicts++
		}
	}
	if takeovers != 2 || conflicts != 1 {
		p.t.Fatalf("takeovers %d conflicts %d", takeovers, conflicts)
	}
}
