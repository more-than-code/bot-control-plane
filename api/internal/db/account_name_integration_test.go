package db

import (
	"time"

	"github.com/google/uuid"
	service "github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/account"
)

// accountNameScenario is what the account of someone who signed up with
// GitHub is called (api-v1 v1.131, docs/spec-account-name.md): the store must
// keep the sign-up's one time for the person and the identity.
func accountNameScenario(p parity) {
	t := p.t
	now := p.at
	svc, err := service.New(service.Options{Store: p.st, Audit: audit.Writer{Store: p.st}, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	in := func(provider, subject, label, email string) store.User {
		t.Helper()
		u, err := svc.SignInWithIdentity(p.ctx, account.Identity{Provider: provider, Subject: subject + p.tag, Label: label, Email: email, EmailVerified: true, Name: label})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	nameOf := func(u store.User) (service.Name, uuid.UUID) {
		t.Helper()
		idents, err := p.st.ListIdentities(p.ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		orgs, err := p.st.ListUserOrgs(p.ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		n := service.NameOf(u, idents, orgs)
		if n == nil || len(orgs) != 1 {
			t.Fatalf("name %v of %d orgs", n, len(orgs))
		}
		return *n, orgs[0].ID
	}
	want := func(u store.User, name string, gitHub bool) uuid.UUID {
		t.Helper()
		n, id := nameOf(u)
		if n.Name != name || n.GitHub != gitHub {
			t.Fatalf("account %+v, want %s %v", n, name, gitHub)
		}
		return id
	}

	login := "Ann-" + p.tag
	ann := in("github", "7", login, p.email("ann"))
	id := want(ann, "ann-"+p.tag, true)
	// Somebody else with that name on GitHub keeps the address.
	want(in("github", "8", login, p.email("bo")), p.email("bo"), true)
	// A later GitHub sign-in doesn't rename a Google account.
	cy := in("google", "9", "cy", p.email("cy"))
	want(cy, p.email("cy"), false)
	now = now.Add(time.Hour)
	users := p.st.Accounts(store.AccountHooks{Now: func() time.Time { return now }})
	if res, err := users.LinkIdentity(p.ctx, account.Join{Provider: "github", Subject: "9" + p.tag, Label: "cy-" + p.tag, UserID: cy.ID.String(), AllowProven: true}); err != nil || res != account.IdentityLinked {
		t.Fatalf("link: %v %v", res, err)
	}
	want(in("github", "9", "cy-"+p.tag, p.email("cy")), p.email("cy"), false)
	// A later login on GitHub changes nothing.
	want(in("github", "7", "other-"+p.tag, p.email("ann")), "ann-"+p.tag, true)
	if _, again := nameOf(ann); again != id {
		t.Fatal("another account")
	}
}
