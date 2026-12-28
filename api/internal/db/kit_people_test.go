package db

import (
	"context"
	"encoding/hex"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	kitorg "github.com/more-than-code/product-kit/server/org"
	"github.com/more-than-code/product-kit/server/org/orgtest"
	"github.com/more-than-code/product-kit/server/project"
	"github.com/more-than-code/product-kit/server/project/projecttest"
)

// The kit's contracts for people on projects and for turning an account into
// an organization, on both stores (api-v1 v1.126). kitPeople puts the kit's
// interfaces on a store: ids are texts, and the kit's role "member", which
// Deploybot has not, is stored as viewer and remembered here. The kit's whole
// orgtest.Run cannot run on Deploybot, whose organizations have one owner
// each (handed over, never a second one) and whose routes, not the store,
// check who asks; the parity and route tests cover those rules.
type kitPeople struct {
	t     *testing.T
	st    store.Store // as the API uses it
	raw   func(kitRow) error
	users store.Store

	mu     sync.Mutex
	member map[[2]string]bool
}

// kitRow is a row written past the rules: exactly one of the kinds.
type kitRow struct {
	kind               string // org, outside or invite
	org, project, user uuid.UUID
	role               string
	hash               []byte
}

func kitID(v string) uuid.UUID {
	id, _ := uuid.Parse(v) // the kit asks for ids that do not exist
	return id
}

func (k *kitPeople) mark(projectID, personID, role string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.member[[2]string{projectID, personID}] = role == project.Member
}

func (k *kitPeople) stored(role string) string {
	if role == project.Member {
		return project.Viewer
	}
	return role
}

func kitErr(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return project.ErrNotFound
	}
	return err
}

func (k *kitPeople) Add(ctx context.Context, actorID, projectID, personID, role string) error {
	_, err := k.st.AddMember(ctx, kitID(projectID), kitID(personID), k.stored(role), kitID(actorID), time.Now().UTC())
	if err == nil {
		k.mark(projectID, personID, role)
	}
	return kitErr(err)
}

func (k *kitPeople) SetRole(ctx context.Context, actorID, projectID, personID, role string) error {
	_, err := k.st.UpdateMemberRole(ctx, kitID(projectID), kitID(personID), k.stored(role), kitID(actorID))
	if err == nil {
		k.mark(projectID, personID, role)
	}
	return kitErr(err)
}

func (k *kitPeople) Remove(ctx context.Context, actorID, projectID, personID string) error {
	return kitErr(k.st.RemoveMember(ctx, kitID(projectID), kitID(personID), kitID(actorID)))
}

func (k *kitPeople) SetVisibility(ctx context.Context, actorID, projectID, visibility string) error {
	_, err := k.st.SetProjectVisibility(ctx, kitID(projectID), visibility, kitID(actorID))
	return kitErr(err)
}

func (k *kitPeople) Join(ctx context.Context, personID, inviteID string) (string, error) {
	hash, err := hex.DecodeString(inviteID)
	if err != nil {
		hash = make([]byte, 32)
	}
	got, err := k.st.AcceptInvite(ctx, hash, kitID(personID), time.Now().UTC())
	if errors.Is(err, store.ErrNotFound) {
		return "", project.ErrInvite // as the route answers
	}
	if err != nil {
		return "", err
	}
	k.mark(got.ProjectID.String(), personID, got.Role)
	return got.ProjectID.String(), nil
}

func (k *kitPeople) access(ctx context.Context, personID, projectID string) (project.Access, error) {
	pa, err := k.st.ProjectAccess(ctx, kitID(projectID), kitID(personID))
	if errors.Is(err, store.ErrNotFound) {
		return project.Access{}, nil
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if pa.MemberRole != "" && k.member[[2]string{projectID, personID}] {
		pa.MemberRole = project.Member
	}
	return pa.Kit(), err
}

func (k *kitPeople) harness() projecttest.Harness {
	row := func(r kitRow) error { return k.raw(r) }
	return projecttest.Harness{
		Store: k, Orgs: kitOrgs{k}, Offers: []string{project.Private, project.OrgView},
		Person: func(t *testing.T) string {
			p := parity{t: t, st: k.users, ctx: t.Context(), at: time.Now().UTC(), tag: newTag()}
			return p.user("kit").ID.String()
		},
		JoinOrg: func(_ context.Context, orgID, personID, role string) error {
			return row(kitRow{kind: "org", org: kitID(orgID), user: kitID(personID), role: role})
		},
		NewProject: func(ctx context.Context, orgID, personID string) (string, error) {
			p, err := k.st.CreateProject(ctx, kitID(orgID), kitID(personID), "Kit", "kit-"+newTag(), time.Now().UTC())
			return p.ID.String(), err
		},
		Invite: func(_ context.Context, fromID, projectID, role string) (string, error) {
			_, hash, err := secret.NewToken()
			if err != nil {
				return "", err
			}
			return hex.EncodeToString(hash), row(kitRow{kind: "invite", project: kitID(projectID), user: kitID(fromID), role: role, hash: hash})
		},
		MarkOutside: func(_ context.Context, projectID, personID, role string) error {
			return row(kitRow{kind: "outside", project: kitID(projectID), user: kitID(personID), role: role})
		},
		Access: k.access,
		List: func(ctx context.Context, personID, orgID string) (ids []string, err error) {
			org := kitID(orgID)
			list, _, err := k.st.ListVisibleProjects(ctx, kitID(personID), &org, 200, nil)
			for _, p := range list {
				ids = append(ids, p.ID.String())
			}
			return ids, err
		},
	}
}

// kitOrgs is the kit's org.Store. Everybody has an account from sign-in.
type kitOrgs struct{ k *kitPeople }

func (o kitOrgs) Account(ctx context.Context, personID, name string) (string, error) {
	list, err := o.k.st.ListUserOrgs(ctx, kitID(personID))
	if err != nil {
		return "", err
	}
	for _, org := range list {
		if org.Personal {
			if name != "" && org.Handle == nil {
				err = o.k.st.OrgHandles().Rename(ctx, personID, org.ID.String(), name)
			}
			return org.ID.String(), err
		}
	}
	return "", store.ErrNotFound
}

func (o kitOrgs) Create(ctx context.Context, personID, name string) (string, error) {
	org, err := o.k.st.CreateOrg(ctx, kitID(personID), name, "kit-"+newTag(), name, time.Now().UTC())
	if err != nil {
		return "", err
	}
	return org.ID.String(), nil
}

func (o kitOrgs) SetRole(ctx context.Context, _, orgID, personID, role string) error {
	if role == store.OrgRoleOwner {
		return o.k.st.TransferOrgOwnership(ctx, kitID(orgID), kitID(personID))
	}
	_, err := o.k.st.UpdateOrgMemberRole(ctx, kitID(orgID), kitID(personID), role, time.Now().UTC())
	return err
}

func (o kitOrgs) Remove(ctx context.Context, _, orgID, personID string) error {
	org, err := o.k.st.GetOrg(ctx, kitID(orgID))
	if err != nil {
		return err
	}
	if org.Personal {
		return kitorg.ErrPersonal // as the route answers
	}
	_, err = o.k.st.RemoveOrgMember(ctx, kitID(orgID), kitID(personID), time.Now().UTC())
	return err
}

func eachKitStore(t *testing.T, f func(t *testing.T, k *kitPeople)) {
	t.Run("memstore", func(t *testing.T) {
		m := memstore.New()
		f(t, &kitPeople{t: t, st: m, users: m, member: map[[2]string]bool{}, raw: func(r kitRow) error {
			at := time.Now().UTC()
			switch r.kind {
			case "org":
				m.PutOrgMember(r.org, r.user, r.role, at)
			case "outside":
				m.SetOutside(r.project, r.user, r.role)
			case "invite":
				m.PutInvite(r.project, r.hash, r.role, r.user, at)
			}
			return nil
		}})
	})
	// As deploybot_api, so the role's rights are proven too.
	t.Run("postgres", func(t *testing.T) {
		_, d, api := reportStores(t)
		f(t, &kitPeople{t: t, st: api, users: d, member: map[[2]string]bool{}, raw: func(r kitRow) error {
			var err error
			ctx := context.Background()
			switch r.kind {
			case "org":
				_, err = d.pool.Exec(ctx, `INSERT INTO app.org_members (org_id, user_id, role, added_by, added_at) VALUES ($1, $2, $3, $2, now())`, r.org, r.user, r.role)
			case "outside":
				_, err = d.pool.Exec(ctx, `INSERT INTO app.project_members (project_id, user_id, role, added_by, created_at, outside) VALUES ($1, $2, $3, $2, now(), true)`, r.project, r.user, r.role)
			case "invite":
				_, err = d.pool.Exec(ctx, `INSERT INTO app.invites (id, project_id, token_hash, role, created_by, created_at, expires_at, max_uses)
VALUES (gen_random_uuid(), $1, $2, $3, $4, now(), now() + interval '1 hour', 5)`, r.project, r.hash, r.role, r.user)
			}
			return err
		}})
	})
}

func TestKitProjectContract(t *testing.T) {
	eachKitStore(t, func(t *testing.T, k *kitPeople) { projecttest.Run(t, k.harness()) })
}

func TestKitConvertContract(t *testing.T) {
	eachKitStore(t, func(t *testing.T, k *kitPeople) {
		h := k.harness()
		orgtest.RunConvert(t, orgtest.Harness{
			Store: kitOrgs{k}, Names: k.st.OrgHandles(), Person: h.Person, Join: h.JoinOrg,
			Role: func(ctx context.Context, orgID, personID string) (string, error) {
				role, err := k.st.OrgRole(ctx, kitID(orgID), kitID(personID))
				if errors.Is(err, store.ErrNotFound) {
					return "", nil
				}
				return role, err
			},
		}, k.st.OrgConverter(""))
	})
}
