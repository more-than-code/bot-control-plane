package api

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// The view-only token for one project (oauth-v1 v1.7, api-v1 v1.127, spec
// docs/spec-public-demo.md part B). It reads the routes below, for its own
// project, as a viewer. Every other route answers as for an unknown token.

// projectViewRoutes are the reads a project_view token may make. A route here
// must be a GET that a delegated session may read, under /v1/projects/{id}
// (TestProjectViewRoutes), so the token never reads more than an agent of the
// same person can.
var projectViewRoutes = []string{
	"GET /v1/projects/{id}",
	"GET /v1/projects/{id}/hosts",
	"GET /v1/projects/{id}/catalog",
	"GET /v1/projects/{id}/services",
	"GET /v1/projects/{id}/routes",
	"GET /v1/projects/{id}/catalog/{name}/deploys",
	"GET /v1/projects/{id}/catalog/{name}/deploys/{deploy_id}",
}

type projectViewKey struct{}

// viewedProject is the project of the request's project_view token, if it
// came with one.
func viewedProject(ctx context.Context) (uuid.UUID, bool) {
	id, ok := ctx.Value(projectViewKey{}).(uuid.UUID)
	return id, ok
}

// projectView signs the request in with a project_view token. found is false
// when the route takes none or the bearer is not one: the caller then answers
// as for any unknown token. A cookie never counts.
func (s *Server) projectView(r *http.Request, pattern string) (ctx context.Context, sess store.Session, user store.User, found bool) {
	if !slices.Contains(projectViewRoutes, pattern) {
		return nil, store.Session{}, store.User{}, false
	}
	sess, user, err := s.Auth.AuthenticateProjectView(r.Context(), r.Header.Get("Authorization"))
	if err != nil {
		return nil, store.Session{}, store.User{}, false
	}
	return context.WithValue(r.Context(), projectViewKey{}, *sess.ProjectID), sess, user, true
}

// projectAccess is the caller's standing in a project. A project_view token
// makes the caller a plain viewer of its one project, as long as the person
// behind it still reaches that project, and a stranger everywhere else.
func (s *Server) projectAccess(ctx context.Context, projectID, userID uuid.UUID) (store.ProjectAccess, error) {
	pa, err := s.Store.ProjectAccess(ctx, projectID, userID)
	if err != nil {
		return store.ProjectAccess{}, err
	}
	viewed, ok := viewedProject(ctx)
	if !ok {
		return pa, nil
	}
	if viewed != projectID || (pa.MemberRole == "" && !store.OrgAdmin(pa.OrgRole)) {
		return store.ProjectAccess{}, store.ErrNotFound
	}
	return store.ProjectAccess{MemberRole: authz.RoleViewer}, nil
}

// entryGrants is the entry's grants that may count for the caller. The ones
// to a person do not count for a project_view token, which is only a viewer.
func (s *Server) entryGrants(ctx context.Context, entryID uuid.UUID) ([]store.CatalogGrant, error) {
	grants, err := s.Store.ListCatalogGrants(ctx, entryID)
	if err != nil {
		return nil, err
	}
	if _, ok := viewedProject(ctx); ok {
		grants = slices.DeleteFunc(slices.Clone(grants), func(g store.CatalogGrant) bool {
			return !strings.HasPrefix(g.Subject, "role:")
		})
	}
	return grants, nil
}
