package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	kitorg "github.com/more-than-code/product-kit/server/org"
	"github.com/more-than-code/product-kit/server/project"
)

// Who may open a project, and who changes its people (api-v1 v1.126, spec
// docs/spec-personal-spaces.md). The rules are Product Kit's server/project
// and server/org. Deploybot adds what the kit does not know: the project role
// owner, held by exactly one person, which reads as admin for the kit.

// Visibilities are the ones Deploybot offers: it has no role between viewer
// and admin, so the kit's org_work is left out.
var Visibilities = []string{project.Private, project.OrgView}

const projectRoleOwner = "owner"

// The values of Project.Via.
const (
	ViaMember     = "member"
	ViaOrg        = "org"
	ViaVisibility = "visibility"
)

// KitRole is a Deploybot project role as the kit knows it.
func KitRole(role string) string {
	if role == projectRoleOwner {
		return project.Admin
	}
	return role
}

// Kit is the person's standing as the kit reads it.
func (a ProjectAccess) Kit() project.Access {
	return project.Person{OrgRole: a.OrgRole, ProjectRole: KitRole(a.MemberRole), Outside: a.Outside}.Access(a.Visibility)
}

// Standing is the role that holds for the person and where it comes from
// (Project.Role and Project.Via), "" and "" for none.
func (a ProjectAccess) Standing() (role, via string) {
	k := a.Kit()
	switch k.Source {
	case project.SourceProject, project.SourceOutside:
		return a.MemberRole, ViaMember // the owner's own name for the kit's admin
	case project.SourceOrg:
		return k.Role, ViaOrg
	case project.SourceVisibility:
		return k.Role, ViaVisibility
	}
	return "", ""
}

// OrgRemoval is what ending a person's roles in an organization passed on.
// Joining ends the roles an older server left behind, so it can pass some too.
type OrgRemoval struct {
	// Passed are the projects they owned, now owned by NewOwner, the
	// organization's owner.
	Passed   []uuid.UUID
	NewOwner uuid.UUID
}

// And is both removals in the same organization.
func (r OrgRemoval) And(o OrgRemoval) OrgRemoval {
	if len(o.Passed) == 0 {
		return r
	}
	return OrgRemoval{Passed: append(r.Passed, o.Passed...), NewOwner: o.NewOwner}
}

// Candidate is a member of the organization without a role on the project.
type Candidate struct {
	UserID    uuid.UUID `json:"user_id"`
	Name      string    `json:"name"`
	AvatarURL *string   `json:"avatar_url,omitempty"`
}

// PersonAdded is a person who got a role on a project. JoinedOrg says that
// they joined its organization too.
type PersonAdded struct {
	Member
	JoinedOrg bool
	Removed   OrgRemoval
}

// ProjectPeopleStore changes who is on a project. Every change is one
// transaction that locks the project's organization, then the project, and
// then asks the kit's project.Facts about actorID. Its refusals are those of
// the kit (project.Status), and ErrOwner where the project's owner would lose
// the role or have it changed.
type ProjectPeopleStore interface {
	// ListMembers leaves out rows that do not count.
	ListMembers(ctx context.Context, projectID uuid.UUID, limit int, cursor *Cursor) ([]Member, *Cursor, error)
	// ListMemberCandidates pages by user id.
	ListMemberCandidates(ctx context.Context, projectID uuid.UUID, limit int, cursor *Cursor) ([]Candidate, *Cursor, error)
	// AddMember gives a member of the organization a role on the project.
	AddMember(ctx context.Context, projectID, userID uuid.UUID, role string, actorID uuid.UUID, at time.Time) (PersonAdded, error)
	// AddPerson does the same for anybody, for an owner or admin of the
	// organization: a person who is not in it joins it as member.
	AddPerson(ctx context.Context, projectID, userID uuid.UUID, role string, actorID uuid.UUID, at time.Time) (PersonAdded, error)
	UpdateMemberRole(ctx context.Context, projectID, userID uuid.UUID, role string, actorID uuid.UUID) (Member, error)
	RemoveMember(ctx context.Context, projectID, userID, actorID uuid.UUID) (OrgRemoval, error)
	// TransferOwnership makes newOwner, a person whose role counts and is not
	// marked outside, the owner, and the old owner an admin. In an account it
	// is kitorg.ErrPersonal.
	TransferOwnership(ctx context.Context, projectID, newOwner uuid.UUID) error
	// ListPassedOwnership is the audit rows, newest first, of projects that
	// passed from or to the person because their owner left the organization.
	ListPassedOwnership(ctx context.Context, userID uuid.UUID, since time.Time, limit int) ([]AuditEntry, error)
	// HasOutsideRole reports whether the person has a role marked outside, as
	// only the account of the public demo does.
	HasOutsideRole(ctx context.Context, userID uuid.UUID) (bool, error)
	SetProjectVisibility(ctx context.Context, projectID uuid.UUID, visibility string, actorID uuid.UUID) (Project, error)

	// OrgConverter turns an account into an organization that is shown as
	// name, or as its new unique name when name is "".
	OrgConverter(name string) kitorg.ConvertStore

	AdoptionStore
}

// AdoptionStore moves the people and organizations of an older server to the
// rules above, once.
type AdoptionStore interface {
	// AdoptAccounts runs the first start's steps 2 to 5 unless they ran
	// before. When they would change anything and approved is false it changes
	// nothing and returns ErrAdoptionNeedsYes with the counts.
	AdoptAccounts(ctx context.Context, approved bool, at time.Time) (Adoption, error)
	// ListAdoptionMails is the people who joined and whose email, or whose
	// organization's owner's email, has not gone out, by organization.
	ListAdoptionMails(ctx context.Context) ([]AdoptionMail, error)
	// MarkAdoptionMail records that the email of the joined person, or with
	// owner that about them to the organization's owner, went out.
	MarkAdoptionMail(ctx context.Context, orgID, userID uuid.UUID, owner bool, at time.Time) error
}

// ErrAdoptionNeedsYes stops the first start of the new server: moving people
// between organizations waits for the operator, who has seen the list first.
var ErrAdoptionNeedsYes = errors.New("store: people and accounts would be changed, and nobody has approved it")

// Adoption counts what the first start changed, or would change.
type Adoption struct {
	Ran                           bool
	Joined, Links, Marked, Opened int
}

// Touches reports whether there is anything to change.
func (a Adoption) Touches() bool { return a.Joined+a.Links+a.Marked+a.Opened > 0 }

// AdoptionMail is one person whom the first start made a member of an org.
type AdoptionMail struct {
	OrgID    uuid.UUID
	OrgName  string
	OwnerID  uuid.UUID
	UserID   uuid.UUID
	Name     string
	Projects []string
	// Returned: someone had removed them from the organization before.
	Returned bool
	// Person and Owner say which of the two emails has yet to go out.
	Person, Owner bool
}
