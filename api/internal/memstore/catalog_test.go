package memstore

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/internal/testuser"
)

func TestCatalogDefaultsAndIdempotency(t *testing.T) {
	ctx := context.Background()
	m := New()
	at := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	owner := catalogUser(t, m, "owner")
	home := catalogProject(t, m, owner.ID, "Home", "home", at)
	spec, hash, display := catalogSpec(t, "pnpm run dev")
	entry, err := m.CreateCatalogEntry(ctx, home.ID, store.CatalogWrite{
		Name: "web", Spec: spec, SpecHash: hash, CommandDisplay: display, Actor: owner.ID, At: at,
	})
	if err != nil {
		t.Fatal(err)
	}
	grants, err := m.ListCatalogGrants(ctx, entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(grants) != 2 || grants[0].Subject != "role:admin" || grants[1].Subject != "role:viewer" || len(grants[1].Actions) != 1 || grants[1].Actions[0] != "logs" {
		t.Fatalf("grants %#v", grants)
	}
	body := []byte(`{"code":"ok","msg":"ok","payload":null}`)
	var sum [32]byte
	sum[0] = 7
	rec := store.IdempotencyRecord{RequestHash: sum[:], Status: 202, Body: body, CreatedAt: at}
	if err := m.PutIdempotency(ctx, owner.ID, "k", rec); err != nil {
		t.Fatal(err)
	}
	if err := m.PutIdempotency(ctx, owner.ID, "k", rec); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("duplicate %v", err)
	}
	got, err := m.GetIdempotency(ctx, owner.ID, "k", at.Add(23*time.Hour))
	if err != nil || string(got.Body) != string(body) {
		t.Fatalf("replay %+v %v", got, err)
	}
	next := []byte(`{"code":"ok","msg":"ok","payload":{"unit":"u"}}`)
	if err := m.ReplaceIdempotencyResponse(ctx, owner.ID, "k", 200, next); err != nil {
		t.Fatal(err)
	}
	got, err = m.GetIdempotency(ctx, owner.ID, "k", at.Add(23*time.Hour))
	if err != nil || got.Status != 200 || string(got.Body) != string(next) {
		t.Fatalf("replaced %+v %v", got, err)
	}
	if _, err := m.GetIdempotency(ctx, owner.ID, "k", at.Add(store.IdempotencyTTL)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expiry %v", err)
	}
}

func TestClaimIdempotency(t *testing.T) {
	ctx := context.Background()
	m := New()
	at := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	owner := catalogUser(t, m, "claim-owner")
	other := catalogUser(t, m, "claim-other")
	var hash, different [32]byte
	hash[0] = 1
	different[0] = 2
	rec, claimed, err := m.ClaimIdempotency(ctx, owner.ID, "k", hash[:], at)
	if err != nil || !claimed || !rec.Pending {
		t.Fatalf("claim %+v %v %v", rec, claimed, err)
	}
	if _, _, err := m.ClaimIdempotency(ctx, owner.ID, "k", hash[:], at); !errors.Is(err, store.ErrPending) {
		t.Fatalf("in progress %v", err)
	}
	if _, _, err := m.ClaimIdempotency(ctx, owner.ID, "k", different[:], at); !errors.Is(err, store.ErrPending) {
		t.Fatalf("in progress other hash %v", err)
	}
	body := []byte(`{"code":"error","msg":"start_failed","payload":null}`)
	if err := m.ReplaceIdempotencyResponse(ctx, owner.ID, "k", 500, body); err != nil {
		t.Fatal(err)
	}
	got, claimed, err := m.ClaimIdempotency(ctx, owner.ID, "k", hash[:], at.Add(6*time.Minute))
	if err != nil || claimed || got.Pending || got.Status != 500 || string(got.Body) != string(body) {
		t.Fatalf("replay after confirmation ttl %+v %v %v", got, claimed, err)
	}
	if _, _, err := m.ClaimIdempotency(ctx, owner.ID, "k", different[:], at); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("different request %v", err)
	}
	if _, claimed, err := m.ClaimIdempotency(ctx, other.ID, "k", different[:], at); err != nil || !claimed {
		t.Fatalf("other user %v %v", claimed, err)
	}
}

// api-v1 v1.42 item 2: a released key runs as new, for either hash; a
// missing key is not an error. Parity with the Postgres check in assertCatalog.
func TestReleaseIdempotency(t *testing.T) {
	ctx := context.Background()
	m := New()
	at := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	owner := catalogUser(t, m, "release-owner")
	other := catalogUser(t, m, "release-other")
	var hash, different [32]byte
	hash[0] = 1
	different[0] = 2
	if _, claimed, err := m.ClaimIdempotency(ctx, owner.ID, "k", hash[:], at); err != nil || !claimed {
		t.Fatalf("claim %v %v", claimed, err)
	}
	if _, claimed, err := m.ClaimIdempotency(ctx, other.ID, "k", hash[:], at); err != nil || !claimed {
		t.Fatalf("other claim %v %v", claimed, err)
	}
	if err := m.ReplaceIdempotencyResponse(ctx, owner.ID, "k", 202, []byte(`{"code":"ok"}`)); err != nil {
		t.Fatal(err)
	}
	if err := m.ReleaseIdempotency(ctx, owner.ID, "k"); err != nil {
		t.Fatal(err)
	}
	if _, claimed, err := m.ClaimIdempotency(ctx, owner.ID, "k", different[:], at); err != nil || !claimed {
		t.Fatalf("claim after release %v %v", claimed, err)
	}
	if err := m.ReleaseIdempotency(ctx, owner.ID, "k"); err != nil {
		t.Fatalf("release pending %v", err)
	}
	if err := m.ReleaseIdempotency(ctx, owner.ID, "k"); err != nil {
		t.Fatalf("release missing %v", err)
	}
	if _, err := m.GetIdempotency(ctx, other.ID, "k", at); err != nil {
		t.Fatalf("other user's key released %v", err)
	}
}

func TestCatalogDeleteKeepsSiblingConfirmations(t *testing.T) {
	ctx := context.Background()
	m := New()
	at := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	owner := catalogUser(t, m, "owner2")
	home := catalogProject(t, m, owner.ID, "Home", "home2", at)
	host := catalogHost(t, m, home, owner.ID, "pi", at)
	spec, hash, display := catalogSpec(t, "pnpm run dev")
	first, err := m.CreateCatalogEntry(ctx, home.ID, store.CatalogWrite{Name: "one", Spec: spec, SpecHash: hash, CommandDisplay: display, Actor: owner.ID, At: at})
	if err != nil {
		t.Fatal(err)
	}
	second, err := m.CreateCatalogEntry(ctx, home.ID, store.CatalogWrite{Name: "two", Spec: spec, SpecHash: hash, CommandDisplay: display, Actor: owner.ID, At: at})
	if err != nil {
		t.Fatal(err)
	}
	var h1, h2 [32]byte
	h1[0] = 1
	h2[0] = 2
	put := func(hash []byte, entry store.CatalogEntry, key string) {
		t.Helper()
		err := m.PutConfirmation(ctx, hash, store.CatalogConfirmation{
			UserID: owner.ID, ProjectID: home.ID, EntryID: entry.ID, EntryName: entry.Name, HostID: host.ID,
			Action: "run", SpecHash: entry.SpecHash, IdempotencyKey: key, RequestHash: hash,
			CreatedAt: at, ExpiresAt: at.Add(time.Minute),
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	put(h1[:], first, "a")
	put(h2[:], second, "b")
	if _, err := m.DeleteCatalogEntry(ctx, home.ID, "one"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.GetConfirmation(ctx, h1[:]); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("deleted entry confirmation %v", err)
	}
	if _, err := m.GetConfirmation(ctx, h2[:]); err != nil {
		t.Fatalf("sibling confirmation %v", err)
	}
}

func TestOwnedIngestMemstore(t *testing.T) {
	ctx := context.Background()
	m := New()
	at := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	owner := catalogUser(t, m, "own")
	boxOwner := catalogUser(t, m, "box")
	box := catalogProject(t, m, boxOwner.ID, "Box", "box", at)
	// home is in the host's org (api-v1 v1.24 item 6), owned by another user.
	home, err := m.CreateProject(ctx, box.OrgID, owner.ID, "Home", "ownedproj", at)
	if err != nil {
		t.Fatal(err)
	}
	host := catalogHost(t, m, box, boxOwner.ID, "pi-box", at)
	reportAllowlist(t, m, host.ID)
	if _, _, err := m.PutHostAccess(ctx, host.ID, home.ID, "deploy", boxOwner.ID, at); err != nil {
		t.Fatal(err)
	}
	spec, hash, display := catalogSpec(t, "pnpm run dev")
	if _, err := m.CreateCatalogEntry(ctx, home.ID, store.CatalogWrite{
		Name: "webapp", Spec: spec, SpecHash: hash, CommandDisplay: display, Actor: owner.ID, At: at,
	}); err != nil {
		t.Fatal(err)
	}
	unit := "deploybot-missing-nope.service"
	scope := "system"
	if err := m.UpsertDiscovered(ctx, host.ID, []store.Discovered{{
		Name: "not-the-entry", Kind: "systemd", Ports: []int{3031},
		SystemdUnit: &unit, SystemdScope: &scope,
		Owner: &store.DiscoveredOwner{Kind: "program", Project: "ownedproj", Entry: "webapp"},
	}, {
		Name: "other", Kind: "systemd", Ports: []int{9},
		SystemdUnit: &unit, SystemdScope: &scope,
		Owner: &store.DiscoveredOwner{Kind: "program", Project: "missing", Entry: "nope"},
	}}, at, true, true); err != nil {
		t.Fatal(err)
	}
	items, err := m.ListServices(ctx, host.ID, nil, at)
	if err != nil {
		t.Fatal(err)
	}
	owned := findService(t, items, "webapp")
	if owned.Source != "owned" || owned.ProjectID == nil || *owned.ProjectID != home.ID || owned.CatalogEntry == nil || *owned.CatalogEntry != "webapp" {
		t.Fatalf("owned %+v", owned)
	}
	miss := findService(t, items, unit)
	if miss.Source != "discovered" || miss.ProjectID != nil || miss.CatalogEntry != nil {
		t.Fatalf("fallback %+v", miss)
	}
	absent := "deploybot-ownedproj-absent.service"
	if err := m.UpsertDiscovered(ctx, host.ID, []store.Discovered{{
		Name: "reported", Kind: "systemd", Ports: []int{4},
		SystemdUnit: &absent, SystemdScope: &scope,
		Owner: &store.DiscoveredOwner{Kind: "program", Project: "ownedproj", Entry: "no-such"},
	}}, at, true, true); err != nil {
		t.Fatal(err)
	}
	items, err = m.ListServices(ctx, host.ID, nil, at)
	if err != nil {
		t.Fatal(err)
	}
	wrong := findService(t, items, absent)
	if wrong.Source != "discovered" || wrong.ProjectID != nil || wrong.CatalogEntry != nil {
		t.Fatalf("wrong entry %+v", wrong)
	}
	huge := strings.Repeat("b", 80)
	if err := m.UpsertDiscovered(ctx, host.ID, []store.Discovered{{
		Name: "shortname", Kind: "systemd", Ports: []int{5},
		SystemdUnit: &huge, SystemdScope: &scope,
		Owner: &store.DiscoveredOwner{Kind: "program", Project: "missing", Entry: "nope"},
	}}, at, true, true); err != nil {
		t.Fatal(err)
	}
	items, err = m.ListServices(ctx, host.ID, nil, at)
	if err != nil {
		t.Fatal(err)
	}
	kept := findService(t, items, "shortname")
	if kept.Source != "discovered" || kept.Name != "shortname" {
		t.Fatalf("huge unit %+v", kept)
	}
	// metrics access, or a project of another org, does not own a service.
	if _, _, err := m.PutHostAccess(ctx, host.ID, home.ID, "metrics", boxOwner.ID, at); err != nil {
		t.Fatal(err)
	}
	stranger := catalogProject(t, m, owner.ID, "Stranger", "strangerproj", at)
	if _, err := m.CreateCatalogEntry(ctx, stranger.ID, store.CatalogWrite{
		Name: "webapp", Spec: spec, SpecHash: hash, CommandDisplay: display, Actor: owner.ID, At: at,
	}); err != nil {
		t.Fatal(err)
	}
	if err := m.UpsertDiscovered(ctx, host.ID, []store.Discovered{{
		Name: "webapp", Kind: "systemd", Ports: []int{3031}, SystemdUnit: &unit, SystemdScope: &scope,
		Owner: &store.DiscoveredOwner{Kind: "program", Project: "ownedproj", Entry: "webapp"},
	}, {
		Name: "x", Kind: "systemd", Ports: []int{6}, SystemdUnit: &absent, SystemdScope: &scope,
		Owner: &store.DiscoveredOwner{Kind: "program", Project: "strangerproj", Entry: "webapp"},
	}}, at, true, true); err != nil {
		t.Fatal(err)
	}
	items, err = m.ListServices(ctx, host.ID, nil, at)
	if err != nil {
		t.Fatal(err)
	}
	for _, svc := range items {
		if svc.GoneAt == nil && svc.ProjectID != nil {
			t.Fatalf("metrics or cross-org owner kept a project: %+v", svc)
		}
	}
}

func catalogUser(t *testing.T, m *Mem, subject string) store.User {
	t.Helper()
	user, err := testuser.Google(context.Background(), m, store.GoogleSignIn{
		Subject: subject, Email: subject + "@example.com", Name: subject, At: time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return user
}

func catalogProject(t *testing.T, m *Mem, owner uuid.UUID, name, slug string, at time.Time) store.Project {
	t.Helper()
	project, err := m.CreateProject(context.Background(), m.PersonalOrg(owner), owner, name, slug, at)
	if err != nil {
		t.Fatal(err)
	}
	return project
}

func catalogHost(t *testing.T, m *Mem, project store.Project, owner uuid.UUID, name string, at time.Time) store.Host {
	t.Helper()
	_, hash, err := secret.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.CreateJoinToken(context.Background(), project.OrgID, hash, nil, &store.TokenGrant{ProjectID: project.ID, Level: "deploy"}, owner, at.Add(time.Hour), at); err != nil {
		t.Fatal(err)
	}
	_, credHash, err := secret.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	host, err := m.ConsumeJoinToken(context.Background(), hash, store.EnrollInput{
		Name: name, NodeType: "pi", OS: "linux", Arch: "arm64", AlwaysOn: true, AgentVersion: "0.1.0",
	}, uuid.New(), credHash, at)
	if err != nil {
		t.Fatal(err)
	}
	return host
}

func catalogSpec(t *testing.T, command string) (store.ProgramSpec, string, string) {
	t.Helper()
	p, err := catalog.BuildProgram(catalog.ProgramInput{Command: command, Dir: "/home/joe/app", RunAs: "joe"})
	if err != nil {
		t.Fatal(err)
	}
	return store.ProgramSpec{
		Dir: p.Dir, Exec: p.Exec, Args: append([]string{}, p.Args...), Shell: p.Shell,
		RunAs: p.RunAs, Env: p.Env, Port: p.Port, Restart: p.Restart,
	}, catalog.SpecHash(p), p.Display
}

func findService(t *testing.T, items []store.Service, name string) store.Service {
	t.Helper()
	for _, item := range items {
		if item.Name == name {
			return item
		}
	}
	t.Fatalf("missing %s", name)
	return store.Service{}
}
