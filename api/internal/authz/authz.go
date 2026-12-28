// Package authz is the one permission check for every authenticated request.
package authz

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/more-than-code/product-kit/server/role"
)

const (
	// CapSession is any signed-in user. It is not a project capability.
	// Project routes use the capabilities below, which follow design §2.
	CapSession = "session"
	// CapProjectView is what everyone who can open the project may read
	// (api-v1 v1.126), also a member of its organization without a role on it
	// when the organization can view it. The routes that ask for it limit
	// their answer for such a viewer. Everything else asks for more.
	CapProjectView  = "project_view"
	CapRead         = "read"
	CapProbe        = "probe"
	CapJoinToken    = "join_token"
	CapMembers      = "members"
	CapProjectWrite = "project_write"
	// CapCatalogEdit is catalog replace: owner or admin. Create, delete, and
	// permissions stay CapProjectWrite.
	CapCatalogEdit = "catalog_edit"
	// CapHealthWrite and CapAuditRead are phase-1 admin+ routes that §2 does
	// not name on their own. See NOTES.md.
	CapHealthWrite = "health_write"
	CapAuditRead   = "audit_read"
	// CapSecretReveal is reveal-again of a saved secret value (api-v1
	// v1.81, spec-secret-reveal D2): a project member with role owner or
	// admin. An org owner or admin with no project role does not hold it.
	CapSecretReveal = "secret_reveal"

	RoleOwner  = "owner"
	RoleAdmin  = "admin"
	RoleViewer = "viewer"
)

// ProjectFacts is the caller's standing in one project. MemberRole is their
// project role when it counts ("" for none). OrgRole is their role in the
// project's org ("" when not an org member). Outside is a role of someone who
// is not in the org: it manages no people. Visible is an org member to whom
// only the project's visibility shows it. Found is false when the project
// does not exist or is deleted.
type ProjectFacts struct {
	Found      bool
	MemberRole string
	OrgRole    string
	Outside    bool
	Visible    bool
}

// Lookup loads the caller's standing in a project.
type Lookup func(ctx context.Context, userID, projectID uuid.UUID) (ProjectFacts, error)

type ctxKey struct{}

// WithLookup stores the role lookup on the request context.
func WithLookup(ctx context.Context, lookup Lookup) context.Context {
	return context.WithValue(ctx, ctxKey{}, lookup)
}

// Denied is an authorization failure. Code is "forbidden", "not_found", or
// "unauthorized"; the protected-project guard adds "step_up_required",
// "project_protected" and "unavailable" with the Msg to answer ("" is the
// code's own phrase).
type Denied struct {
	Code string
	Msg  string
}

func (d *Denied) Error() string { return d.Code }

// Allows reports whether role may use capability. The zero role never may,
// except that CapSession does not consult a role.
func Allows(role, capability string) bool {
	switch capability {
	case CapSession:
		return role == RoleOwner || role == RoleAdmin || role == RoleViewer
	case CapProjectView, CapRead, CapProbe:
		return role == RoleOwner || role == RoleAdmin || role == RoleViewer
	case CapJoinToken, CapMembers, CapHealthWrite, CapAuditRead, CapCatalogEdit, CapSecretReveal:
		return role == RoleOwner || role == RoleAdmin
	case CapProjectWrite:
		return role == RoleOwner
	default:
		return false
	}
}

// orgAdminRole reports whether an org role manages the org.
func orgAdminRole(orgRole string) bool {
	return orgRole == role.Owner || orgRole == role.Admin
}

// AllowsProject is the v1.24 project rule (item 2): a project member's role,
// or an org owner or admin of the project's org acting as admin. The org
// owner also holds CapProjectWrite (rename, delete, transfer).
func AllowsProject(f ProjectFacts, capability string) bool {
	if !f.Found {
		return false
	}
	if capability == CapSecretReveal {
		// D2: the project role only; the org rule below does not extend it.
		return f.MemberRole != "" && Allows(f.MemberRole, capability)
	}
	if capability == CapProjectView {
		return Reaches(f)
	}
	if capability == CapMembers && f.Outside {
		return false
	}
	if f.MemberRole != "" && Allows(f.MemberRole, capability) {
		return true
	}
	if orgAdminRole(f.OrgRole) && Allows(RoleAdmin, capability) {
		return true
	}
	return f.OrgRole == role.Owner && capability == CapProjectWrite
}

// Reaches reports whether the caller sees the project at all: a member, an
// org owner or admin of its org, or an org member who may view it.
func Reaches(f ProjectFacts) bool {
	return f.Found && (f.MemberRole != "" || orgAdminRole(f.OrgRole) || f.Visible)
}

// AllCapabilities is every capability Authorize understands, for tests.
func AllCapabilities() []string {
	return []string{
		CapSession,
		CapProjectView,
		CapRead,
		CapProbe,
		CapJoinToken,
		CapMembers,
		CapProjectWrite,
		CapCatalogEdit,
		CapHealthWrite,
		CapAuditRead,
		CapSecretReveal,
	}
}

// Authorize decides whether userID may use capability in projectID.
// CapSession ignores projectID and succeeds for any non-nil user.
// A caller the project does not reach (Reaches) gets not_found. One whose
// role is too low gets forbidden.
func Authorize(ctx context.Context, userID, projectID uuid.UUID, capability string) error {
	if userID == uuid.Nil {
		return &Denied{Code: "unauthorized"}
	}
	if capability == CapSession {
		return nil
	}
	lookup, _ := ctx.Value(ctxKey{}).(Lookup)
	if lookup == nil {
		return errors.New("authz lookup is not configured")
	}
	facts, err := lookup(ctx, userID, projectID)
	if err != nil {
		return err
	}
	if !Reaches(facts) {
		return &Denied{Code: "not_found"}
	}
	if !AllowsProject(facts, capability) {
		return &Denied{Code: "forbidden"}
	}
	return nil
}
