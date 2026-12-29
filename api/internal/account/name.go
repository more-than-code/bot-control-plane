package account

import (
	"context"
	"errors"
	"slices"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/handle"
)

// What a person's own account is called (api-v1 v1.131,
// docs/spec-account-name.md): what they first signed up with.

const gitHub = "github"

// Name is the name of an account, for its own person only. GitHub says that
// they signed up with GitHub, so the name is or can be a username.
type Name struct {
	Name   string `json:"name"`
	GitHub bool   `json:"github"`
}

// NameOf is the name of u's account among orgs, nil when they have none.
func NameOf(u store.User, idents []store.Identity, orgs []store.Org) *Name {
	own := ownAccount(u, orgs)
	if own == nil {
		return nil
	}
	n := Name{Name: u.Email, GitHub: signedUpWithGitHub(u, idents)}
	if n.GitHub && own.Handle != nil {
		n.Name = *own.Handle
	}
	return &n
}

// signedUpWithGitHub: an account and the identity that made it are written
// with one time, and an identity added later has its own.
func signedUpWithGitHub(u store.User, idents []store.Identity) bool {
	return slices.ContainsFunc(idents, func(i store.Identity) bool {
		return i.Provider == gitHub && i.CreatedAt.Equal(u.CreatedAt)
	})
}

func ownAccount(u store.User, orgs []store.Org) *store.Org {
	for i := range orgs {
		if orgs[i].PersonalOf != nil && *orgs[i].PersonalOf == u.ID {
			return &orgs[i]
		}
	}
	return nil
}

// takeUsername gives the account of someone who signed up with GitHub its
// username, when it has none. login is what GitHub just said they are called,
// never one stored before: a login given up on GitHub can pass to someone
// else. A name they can't have leaves the account without one, and no failure
// stops the sign-in: the next one tries again.
func (s *Service) takeUsername(ctx context.Context, u store.User, login string) {
	if err := s.tryUsername(ctx, u, login); err != nil {
		s.log.Warn("account: username not given", "err", err)
	}
}

func (s *Service) tryUsername(ctx context.Context, u store.User, login string) error {
	idents, err := s.st.ListIdentities(ctx, u.ID)
	if err != nil || !signedUpWithGitHub(u, idents) {
		return err
	}
	orgs, err := s.st.ListUserOrgs(ctx, u.ID)
	if err != nil {
		return err
	}
	own := ownAccount(u, orgs)
	if own == nil || own.Handle != nil {
		return nil
	}
	names, err := handle.New(handle.Config{Store: s.st.OrgHandles(), SkipGitHub: true})
	if err != nil {
		return err
	}
	name, err := names.Rename(ctx, handle.Ask{PersonID: u.ID.String(), OrgID: own.ID.String(), Name: login, GitHubLogin: login})
	if errors.Is(err, handle.ErrInvalid) || errors.Is(err, handle.ErrUnavailable) {
		return nil
	}
	if err != nil {
		return err
	}
	// The server chose it, not the person.
	s.aud.Record(context.WithoutCancel(ctx), store.AuditRow{
		Via: audit.ViaSystem, OrgID: &own.ID, Action: audit.ActionOrgHandle,
		Decision: audit.DecisionAllowed, Detail: map[string]any{"from": nil, "to": name},
	})
	return nil
}
