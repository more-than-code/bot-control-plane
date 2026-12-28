package db

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// The seeds put people where a test needs them, by the store's own rules:
// whoever has a project role is in its organization, and an account that gets
// company is an ordinary organization.

// openOrg turns an account into an ordinary organization and returns its
// owner, who may add anybody.
func openOrg(ctx context.Context, st store.Store, orgID uuid.UUID) (uuid.UUID, error) {
	switch st := st.(type) {
	case *memstore.Mem:
		st.MakeOrg(orgID)
	case *DB:
		if _, err := st.pool.Exec(ctx, `UPDATE app.orgs SET personal_of = NULL WHERE id = $1`, orgID); err != nil {
			return uuid.Nil, err
		}
	}
	members, _, err := st.ListOrgMembers(ctx, orgID, 200, nil)
	for _, m := range members {
		if m.Role == store.OrgRoleOwner {
			return m.UserID, nil
		}
	}
	return uuid.Nil, errors.Join(err, store.ErrNotFound)
}

// seedMember gives a person a role on a project. They join its organization
// as member when they are not in it.
func seedMember(ctx context.Context, st store.Store, projectID, userID uuid.UUID, role string, _ uuid.UUID, at time.Time) (store.Member, error) {
	p, err := st.GetProject(ctx, projectID)
	if err != nil {
		return store.Member{}, err
	}
	owner, err := openOrg(ctx, st, p.OrgID)
	if err != nil {
		return store.Member{}, err
	}
	added, err := st.AddPerson(ctx, projectID, userID, role, owner, at)
	return added.Member, err
}

// seedRole changes a role as the owner of the organization.
func seedRole(ctx context.Context, st store.Store, projectID, userID uuid.UUID, role string) (store.Member, error) {
	p, err := st.GetProject(ctx, projectID)
	if err != nil {
		return store.Member{}, err
	}
	owner, err := openOrg(ctx, st, p.OrgID)
	if err != nil {
		return store.Member{}, err
	}
	return st.UpdateMemberRole(ctx, projectID, userID, role, owner)
}

// seedOrgMember gives a person this role in an organization, also when they
// are in it already.
func seedOrgMember(ctx context.Context, st store.Store, orgID, userID uuid.UUID, role string, by uuid.UUID, at time.Time) (store.OrgMember, error) {
	if _, err := openOrg(ctx, st, orgID); err != nil {
		return store.OrgMember{}, err
	}
	had, err := st.OrgRole(ctx, orgID, userID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		member, _, err := st.AddOrgMember(ctx, orgID, userID, role, by, at)
		return member, err
	case err != nil:
		return store.OrgMember{}, err
	case had == role:
		return store.OrgMember{UserID: userID, Role: role}, nil
	}
	return st.UpdateOrgMemberRole(ctx, orgID, userID, role, at)
}

// seedProject makes a project whose owner joins the organization first when
// they are not in it.
func seedProject(ctx context.Context, st store.Store, orgID, ownerID uuid.UUID, name, slug string, at time.Time) (store.Project, error) {
	if _, err := st.OrgRole(ctx, orgID, ownerID); errors.Is(err, store.ErrNotFound) {
		if _, err := seedOrgMember(ctx, st, orgID, ownerID, store.OrgRoleMember, ownerID, at); err != nil {
			return store.Project{}, err
		}
	}
	return st.CreateProject(ctx, orgID, ownerID, name, slug, at)
}
