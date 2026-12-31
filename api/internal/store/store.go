// Package store is the persistence contract for the API.
// Handlers and the agent socket depend on this interface. Postgres and the
// in-memory fake both implement it. Tokens are passed only as SHA-256 digests.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/product-kit/server/handle"
)

var (
	ErrNotFound           = errors.New("not found")
	ErrUnknownMeasurement = errors.New("unknown measurement")
	ErrConflict           = errors.New("conflict")
	// ErrAutoActionLimit is an auto_action beyond AutoActionsPerHour.
	ErrAutoActionLimit = errors.New("auto action limit")
	// ErrPending is an idempotency key that was claimed and has no response yet.
	ErrPending      = errors.New("request in progress")
	ErrUnauthorized = errors.New("unauthorized")
	ErrOwner        = errors.New("owner")
	ErrExpired      = errors.New("expired")
	ErrState        = errors.New("invalid state")
	// ErrInvalid is a rejected write, such as sharing a host with its owner.
	ErrInvalid = errors.New("invalid")
	// ErrSecretFixed is a key PUT whose is_secret differs from the stored flag.
	ErrSecretFixed = errors.New("secret flag is fixed; delete and re-add the key")
	// ErrKeyExists is a generated key PUT over a key that already exists
	// (api-v1 v1.27 item 1, rev 3: there is no regenerate). Nothing is written.
	ErrKeyExists = errors.New("key already has a value")
	// ErrNotGenerated is a regenerate of a secret key whose value was
	// entered by hand (api-v1 v1.56): only an API-generated value may be
	// replaced by a new generated one. Nothing is written.
	ErrNotGenerated = errors.New("value was entered by hand")
	// ErrSecretEmpty is a key PUT of "" over an existing secret key (api-v1 v1.18).
	ErrSecretEmpty = errors.New("a secret value cannot be empty; delete the key instead")
	// ErrTooManyFiles is a new file name when the project already has MaxProjectFiles.
	ErrTooManyFiles = errors.New("too many files")
	// ErrReuse is a second redemption of an authorization code or a rotated refresh token.
	// The store has already revoked the tokens the contract requires.
	ErrReuse = errors.New("reuse")
	// ErrTarget is a resource that does not match the code or the grant family.
	ErrTarget = errors.New("invalid target")
)

// ValidAccessLevel reports whether level is a host access level (api-v1 v1.24).
func ValidAccessLevel(level string) bool {
	return level == "metrics" || level == "deploy"
}

// Org roles (api-v1 v1.24). Exactly one owner per org.
const (
	OrgRoleOwner  = "owner"
	OrgRoleAdmin  = "admin"
	OrgRoleMember = "member"
)

// OrgAdmin reports whether an org role manages the org (owner or admin).
func OrgAdmin(role string) bool {
	return role == OrgRoleOwner || role == OrgRoleAdmin
}

// Cursor is the position of the last item returned by a list.
// Time-ordered lists set At and ID. ID is a UUID string, or the decimal
// audit id. Host lists set Rank, Name, and ID instead (rank 0 owned, rank 1
// shared before v1.24; always 0 since) and leave At zero. A nil Rank is not a host cursor.
type Cursor struct {
	At   time.Time
	ID   string
	Rank *int
	Name string
}

type User struct {
	ID    uuid.UUID `json:"id"`
	Email string    `json:"email"`
	Name  string    `json:"name"`
	// AvatarURL is AvatarPath for an uploaded picture (api-v1 v1.123), else
	// the provider's https address, else empty.
	AvatarURL  string     `json:"avatar_url"`
	DisabledAt *time.Time `json:"-"`
	CreatedAt  time.Time  `json:"-"`
}

type Identity struct {
	ID              uuid.UUID `json:"-"`
	UserID          uuid.UUID `json:"-"`
	Provider        string    `json:"provider"`
	ProviderSubject string    `json:"-"`
	// Label names it to the person: the Google address or the GitHub login.
	Label string `json:"label"`
	// Email is the address by which it belongs to the account, as the provider
	// last gave it. It is empty for one the person added on the Sign-in methods
	// page (api-v1 v1.97), which says nothing about the account's mailbox.
	Email         string    `json:"email"`
	EmailVerified bool      `json:"-"`
	CreatedAt     time.Time `json:"-"`
	LastLoginAt   time.Time `json:"-"`
}

type Session struct {
	ID         uuid.UUID  `json:"-"`
	UserID     uuid.UUID  `json:"-"`
	Kind       string     `json:"-"`
	CreatedAt  time.Time  `json:"-"`
	ExpiresAt  time.Time  `json:"-"`
	LastSeenAt time.Time  `json:"-"`
	Audience   string     `json:"-"`
	GrantID    *uuid.UUID `json:"-"`
	ClientID   string     `json:"-"`
	CodeID     *uuid.UUID `json:"-"`
	RotatedAt  *time.Time `json:"-"`
	ProjectID  *uuid.UUID `json:"-"` // the one project of a KindProjectView session
}

type Project struct {
	ID    uuid.UUID `json:"id"`
	OrgID uuid.UUID `json:"org_id"`
	Name  string    `json:"name"`
	Slug  string    `json:"slug"`
	Role  string    `json:"role"`
	// Via is where Role comes from (api-v1 v1.126): "member" for a role on
	// the project, also one marked outside, "org" for an org owner or admin
	// (Role is then "admin"), "visibility" for an org member whom only the
	// project's visibility lets in (Role is then "viewer", reading only).
	// Empty when the row was not loaded for a caller.
	Via string `json:"via,omitempty"`
	// Visibility is api-v1 v1.126: what the project gives every member of its
	// organization, project.Private or project.OrgView of the kit.
	Visibility string `json:"visibility"`
	// Protected is api-v1 v1.103: a change to the project needs a passkey
	// check, or for an agent an unlock.
	Protected bool `json:"protected"`
	// BuiltIn is api-v1 v1.152: which of Deploybot's own services the project
	// uses.
	BuiltIn BuiltIn `json:"built_in"`
	// LogLimit is api-v1 v1.153: when the project's logs are deleted, nil while
	// they have no age limit.
	LogLimit *LogLimit `json:"log_limit"`
	// OrgName is the name of the project's org, set by the reach lists
	// (ListProjects, ListAllProjects, ListOrgProjects). Only GET /v1/me
	// sends it (api-v1 v1.37 item 4), so it is not marshalled here.
	OrgName   string     `json:"-"`
	CreatedBy uuid.UUID  `json:"-"`
	CreatedAt time.Time  `json:"created_at"`
	DeletedAt *time.Time `json:"-"`
}

// Org is an organization (api-v1 v1.24). Role is the caller's org role.
// Slug is server-side only and is never sent to agents.
type Org struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Slug string    `json:"slug"`
	// Handle is the unique name (api-v1 v1.85), nil until the owner picks one.
	Handle *string `json:"handle"`
	Role   string  `json:"role"`
	// Personal marks the caller's account (api-v1 v1.126): the organization
	// that is one person's alone. PersonalOf is that person, nil for any other.
	Personal   bool       `json:"personal"`
	PersonalOf *uuid.UUID `json:"-"`
	CreatedBy  uuid.UUID  `json:"-"`
	CreatedAt  time.Time  `json:"created_at"`
	DeletedAt  *time.Time `json:"-"`
	// ACMEEmail is the org's ACME contact (api-v1 v1.35 item 5), set by the
	// API on org reads for owners and admins only ("" when unset).
	ACMEEmail *string `json:"acme_email,omitempty"`
}

// OrgMember is one org membership.
type OrgMember struct {
	UserID uuid.UUID `json:"user_id"`
	// Email is left out of an answer to someone who may not see it (api-v1
	// v1.126).
	Email string `json:"email,omitempty"`
	Name  string `json:"name"`
	// AvatarURL is their picture as in User (api-v1 v1.123), left out of an
	// answer to an AI agent.
	AvatarURL *string   `json:"avatar_url,omitempty"`
	Role      string    `json:"role"`
	AddedAt   time.Time `json:"added_at"`
}

// ProjectAccess is the caller's standing in a project: their membership role
// ("" when not a member) and their role in the project's org ("" when not an
// org member). The project exists and is not deleted.
//
// MemberRole is only a role that counts (api-v1 v1.126): the person is in the
// project's organization, or the role is marked Outside and they are not.
type ProjectAccess struct {
	OrgID      uuid.UUID
	MemberRole string
	OrgRole    string
	Outside    bool
	Visibility string
}

type Member struct {
	UserID uuid.UUID `json:"user_id"`
	// Email is left out of an answer to someone who may not see it (api-v1
	// v1.126).
	Email string `json:"email,omitempty"`
	Name  string `json:"name"`
	// AvatarURL is their picture as in User (api-v1 v1.123), left out of an
	// answer to an AI agent.
	AvatarURL *string   `json:"avatar_url,omitempty"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
	// Outside marks a role that counts without the organization (api-v1
	// v1.126). Only the operator of the database sets it.
	Outside bool `json:"outside"`
}

// TokenGrant is the host access a join token applies at enrolment (v1.24 item 5).
type TokenGrant struct {
	ProjectID uuid.UUID `json:"project_id"`
	Level     string    `json:"level"`
}

// OneGrant is the only grant of grants, or nil for none or several. It is
// how answers and rows from before several projects (api-v1 v1.146) name it.
func OneGrant(grants []TokenGrant) *TokenGrant {
	if len(grants) != 1 {
		return nil
	}
	g := grants[0]
	return &g
}

type JoinToken struct {
	ID           uuid.UUID   `json:"id"`
	OrgID        uuid.UUID   `json:"-"`
	Grant        *TokenGrant `json:"grant"`
	HostNameHint *string     `json:"host_name_hint"`
	CreatedBy    uuid.UUID   `json:"created_by"`
	CreatedAt    time.Time   `json:"created_at"`
	ExpiresAt    time.Time   `json:"expires_at"`
	UsedAt       *time.Time  `json:"used_at"`
	UsedByHostID *uuid.UUID  `json:"used_by_host_id"`
	RevokedAt    *time.Time  `json:"revoked_at"`
}

// Invite is a project membership link. The plaintext token is never stored
// and is not a field on this struct.
type Invite struct {
	ID        uuid.UUID  `json:"id"`
	ProjectID uuid.UUID  `json:"-"`
	Role      string     `json:"role"`
	CreatedBy uuid.UUID  `json:"created_by"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt time.Time  `json:"expires_at"`
	MaxUses   int        `json:"max_uses"`
	Uses      int        `json:"uses"`
	RevokedAt *time.Time `json:"revoked_at"`
}

// InviteUsable is the v1.5 rule: not revoked, not expired, and uses remain.
func InviteUsable(inv Invite, at time.Time) bool {
	return inv.RevokedAt == nil && at.Before(inv.ExpiresAt) && inv.Uses < inv.MaxUses
}

// InviteLookup is the read-only preview of an invite. Role is the invite's
// role, not the caller's current membership role.
//
// JoinsOrg is true when accepting also makes the caller a member of the
// project's organization (api-v1 v1.126).
type InviteLookup struct {
	ProjectID     uuid.UUID
	ProjectName   string
	OrgID         uuid.UUID
	OrgName       string
	Role          string
	AlreadyMember bool
	JoinsOrg      bool
}

// InviteAccept is the result of joining, or of already being a member. Before
// is the caller's role on the project until now, "" for none. When Role is
// the same as Before nothing changed and no use was counted.
type InviteAccept struct {
	InviteID  uuid.UUID
	ProjectID uuid.UUID
	OrgID     uuid.UUID
	Role      string
	Before    string
	JoinedOrg bool
	Removed   OrgRemoval
}

type Host struct {
	ID           uuid.UUID  `json:"id"`
	OrgID        uuid.UUID  `json:"org_id"`
	Name         string     `json:"name"`
	NodeType     string     `json:"node_type"`
	OS           string     `json:"os"`
	Arch         string     `json:"arch"`
	AlwaysOn     bool       `json:"always_on"`
	AgentVersion string     `json:"agent_version"`
	Status       string     `json:"status"`
	LastSeenAt   *time.Time `json:"last_seen_at"`
	EnrolledAt   time.Time  `json:"enrolled_at"`
	RevokedAt    *time.Time `json:"revoked_at"`
	// ArchivedAt is when an org owner or admin removed the revoked host
	// from the lists (api-v1 v1.40). Null otherwise.
	ArchivedAt *time.Time `json:"archived_at"`
	// AccessLevel is the level of the project in whose list the host appears
	// (metrics or deploy). Null in org-scoped views.
	AccessLevel *string `json:"access_level"`
	// Access is every project with access to the host. It is set only for
	// org admins and omitted otherwise.
	Access *[]HostAccess `json:"access,omitempty"`
	// Programs is the last hello programs object. Nil when the agent has
	// not reported a policy file.
	Programs *HostPrograms `json:"programs"`
	// Specs is what the host is made of (api-v1 v1.110). Nil until an agent
	// of agent-protocol v1.39 has connected.
	Specs *HostSpecs `json:"specs"`
	// Edge is the host's edge switch and state (api-v1 v1.35), filled by the
	// API on host reads; nil (left out) elsewhere.
	Edge *HostEdgeView `json:"edge,omitempty"`
	// Grants is the project access the host got as it joined, set only on
	// the host an enrolment returns, for its audit rows (api-v1 v1.24 item
	// 5, v1.146). Never sent.
	Grants []TokenGrant `json:"-"`
}

// GrantProjectID is the project the host joined with, or nil when it joined
// with none or several.
func (h Host) GrantProjectID() *uuid.UUID {
	g := OneGrant(h.Grants)
	if g == nil {
		return nil
	}
	return &g.ProjectID
}

// HostEdgeView is the edge summary on a host read (api-v1 v1.35).
type HostEdgeView struct {
	Enabled bool   `json:"enabled"`
	Status  string `json:"status"`
	// Logs is api-v1 v1.150: the host's agent can answer the edge's log.
	Logs bool `json:"logs"`
}

// HostAccess is one project's access to a host (api-v1 v1.24).
type HostAccess struct {
	HostID      uuid.UUID  `json:"-"`
	ProjectID   uuid.UUID  `json:"project_id"`
	ProjectName string     `json:"project_name"`
	Level       string     `json:"level"`
	GrantedBy   *uuid.UUID `json:"granted_by"`
	GrantedAt   time.Time  `json:"granted_at"`
}

// MemberAccess is one project with access to a host that the caller is a
// member of, with the caller's role in that project.
type MemberAccess struct {
	ProjectID uuid.UUID
	Level     string
	Role      string
}

// HostFacts is the caller's standing on a host: their role in the host's org
// ("" when not an org member) and every project with access to the host
// that they are a member of. Deleted projects are left out.
type HostFacts struct {
	OrgID   uuid.UUID
	OrgRole string
	Access  []MemberAccess
}

// EnrollInput is the host facts from an enroll frame. Name is the requested
// hostname before collision suffixes.
type EnrollInput struct {
	Name         string
	NodeType     string
	OS           string
	Arch         string
	AlwaysOn     bool
	AgentVersion string
}

type Credential struct {
	ID        uuid.UUID
	HostID    uuid.UUID
	Hash      []byte
	RevokedAt *time.Time
}

type Service struct {
	ID            uuid.UUID `json:"id"`
	HostID        uuid.UUID `json:"host_id"`
	Name          string    `json:"name"`
	Source        string    `json:"source"`
	Kind          string    `json:"kind"`
	Ports         []int     `json:"ports"`
	SystemdUnit   *string   `json:"systemd_unit"`
	SystemdScope  *string   `json:"systemd_scope"`
	ContainerName *string   `json:"container_name"`
	ImageDigest   *string   `json:"image_digest"`
	ProcessName   *string   `json:"process_name"`
	// ProjectID is nil for an org-level discovered service (api-v1 v1.24 item 6).
	ProjectID    *uuid.UUID `json:"project_id"`
	DisplayName  *string    `json:"display_name"`
	OwnerUser    *string    `json:"owner_user"`
	CatalogEntry *string    `json:"catalog_entry"`
	FirstSeenAt  time.Time  `json:"first_seen_at"`
	LastSeenAt   time.Time  `json:"last_seen_at"`
	// GoneAt is when the service was missing from its host's latest
	// complete services report. Null means that report included it.
	GoneAt *time.Time `json:"gone_at"`
	Health Health     `json:"health"`
}

// ProjectService is one row of GET /v1/projects/{id}/services.
// HostStatus is filled by the API with the same rules as Host.status.
// HostRevokedAt and HostAlwaysOn are not part of the JSON.
type ProjectService struct {
	Service
	HostName      string     `json:"host_name"`
	HostStatus    string     `json:"host_status"`
	ProjectName   string     `json:"project_name"`
	HostRevokedAt *time.Time `json:"-"`
	HostAlwaysOn  bool       `json:"-"`
}

// ServiceListQuery is the server-side filter for a project services list.
// Q is already trimmed. Sort is name, host, kind, status, or last_seen.
// Dir is asc or desc. Offset is the number of matching rows to skip.
// View is all, deploybot, or deploybot_and_discovered. Empty means all.
// The HTTP handler rejects any other value before it reaches the store.
type ServiceListQuery struct {
	Q      string
	HostID *uuid.UUID
	Sort   string
	Dir    string
	Limit  int
	Offset int
	View   string
	// Entries, when not nil, keeps only what runs of these catalog entries of
	// the project, and Q then matches only the entry's and the host's name.
	Entries []string
}

// ServicePage is one page of a project services list. Total counts every
// matching row, including rows on other pages.
type ServicePage struct {
	Items []ProjectService
	Total int
}

type Health struct {
	Status        string     `json:"status"`
	LastCheckedAt *time.Time `json:"last_checked_at"`
	LatencyMS     *float64   `json:"latency_ms"`
	// Source is "docker" or "check" for the chosen row, and null when there is no row.
	Source *string `json:"source"`
}

type Discovered struct {
	Name          string
	Kind          string
	Ports         []int
	SystemdUnit   *string
	SystemdScope  *string
	ContainerName *string
	ImageDigest   *string
	ProcessName   *string
	// OwnerUser is the account that owns the listening socket.
	// The store drops values that are not printable or are longer than 64 bytes.
	OwnerUser *string
	// Owner is the agent-protocol v1.3 catalog owner. Nil when the agent
	// did not set one.
	Owner *DiscoveredOwner
}

type HealthCheck struct {
	ID              uuid.UUID `json:"id"`
	ServiceID       uuid.UUID `json:"service_id"`
	Protocol        string    `json:"protocol"`
	Port            int       `json:"port"`
	Path            *string   `json:"path"`
	IntervalSec     int       `json:"interval_sec"`
	ExpectStatusMin int       `json:"expect_status_min"`
	ExpectStatusMax int       `json:"expect_status_max"`
	Enabled         bool      `json:"enabled"`
}

type HealthCheckInput struct {
	Protocol        string
	Port            int
	Path            *string
	IntervalSec     int
	ExpectStatusMin int
	ExpectStatusMax int
	Enabled         bool
}

// AgentCheck is one health check in the agent config frame. Service is the
// service name, not its id.
type AgentCheck struct {
	ID              uuid.UUID
	Service         string
	Protocol        string
	Port            int
	Path            *string
	IntervalSec     int
	ExpectStatusMin int
	ExpectStatusMax int
}

// Sample is one validated metrics sample. HostID is set by the store on insert.
type Sample struct {
	HostID    uuid.UUID
	ServiceID *uuid.UUID
	M         string
	T         time.Time
	Tags      map[string]string
	Floats    map[string]float64
	Ints      map[string]int64
	Strs      map[string]string
	Nulls     map[string]bool
}

// ChartPoint is one aggregated bucket. V is nil when the bucket has no samples.
type ChartPoint struct {
	T time.Time
	V *float64
}

// ChartSeries is one named line. QueryChart returns at most 500 points.
type ChartSeries struct {
	Name   string
	Unit   string
	Points []ChartPoint
}

type ProcessItem struct {
	PID         int        `json:"pid"`
	ProcessName string     `json:"process_name"`
	User        string     `json:"user"`
	Cmdline     string     `json:"cmdline"`
	ServiceID   *uuid.UUID `json:"service_id"`
	CPUUsage    float64    `json:"cpu_usage"`
	MemoryRSS   int64      `json:"memory_rss"`
	MemoryUsage float64    `json:"memory_usage"`
	NumThreads  int        `json:"num_threads"`
	StartedAt   *time.Time `json:"started_at"`
}

type HealthPoint struct {
	T          time.Time  `json:"t"`
	CheckID    *uuid.UUID `json:"check_id"`
	Protocol   string     `json:"protocol"`
	Port       *int       `json:"port"`
	Result     string     `json:"result"`
	HTTPStatus *int       `json:"http_status"`
	LatencyMS  *float64   `json:"latency_ms"`
}

type AuditRow struct {
	At          time.Time
	ActorUserID *uuid.UUID
	Via         string
	OrgID       *uuid.UUID
	ProjectID   *uuid.UUID
	HostID      *uuid.UUID
	ServiceID   *uuid.UUID
	Action      string
	Decision    string
	TaskID      *uuid.UUID
	Result      *string
	ErrorCode   *string
	Detail      map[string]any
}

type AuditEntry struct {
	ID          string          `json:"id"`
	At          time.Time       `json:"at"`
	ActorUserID *uuid.UUID      `json:"actor_user_id"`
	Via         string          `json:"via"`
	OrgID       *uuid.UUID      `json:"org_id"`
	ProjectID   *uuid.UUID      `json:"project_id"`
	HostID      *uuid.UUID      `json:"host_id"`
	ServiceID   *uuid.UUID      `json:"service_id"`
	Action      string          `json:"action"`
	Decision    string          `json:"decision"`
	TaskID      *uuid.UUID      `json:"task_id"`
	Result      *string         `json:"result"`
	ErrorCode   *string         `json:"error_code"`
	Detail      json.RawMessage `json:"detail"`
}

type Device struct {
	ID         uuid.UUID
	Hash       []byte
	UserCode   string
	ClientName string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	ApprovedBy *uuid.UUID
	ApprovedAt *time.Time
	DeniedAt   *time.Time
	ConsumedAt *time.Time
}

// Store is the full phase-1 persistence surface.
type Store interface {
	ValueRequestStore
	EnrollRequestStore
	FileRequestStore
	ConnectRequestStore
	SetupRequestStore
	RemovalRequestStore
	ProtectionStore
	HostApprovalStore
	CopyRequestStore
	DatabaseStore
	SQLStore
	WithdrawStore
	VolumeCopyStore
	RelayStore
	OwnCommandStore
	EdgeStore
	NotificationStore
	ProblemStore
	ProblemEmailStore
	LanguageStore
	ProfileStore
	HostFileStore
	AgentUpgradeStore
	HostAlertStore
	PasskeyStore
	AccountStore
	UserListStore
	ReportStore
	AssistantStore
	ServerSettingStore
	SealedRowStore
	VisitorChatStore
	// ListOpenRequests is the user's pending, unexpired value, file,
	// connect, setup and copy requests at at, newest first, at most max
	// (api-v1 v1.33 item 8, v1.76, v1.90), in projects that are not deleted (a setup
	// request: in an org that is not deleted).
	ListOpenRequests(ctx context.Context, userID uuid.UUID, at time.Time, max int) ([]OpenRequest, error)

	GetUser(ctx context.Context, id uuid.UUID) (User, error)
	// UserByEmail finds only a user whose address is proven: a sign-up that
	// was never confirmed is ErrNotFound (api-v1 v1.84).
	UserByEmail(ctx context.Context, email string) (User, error)
	ListIdentities(ctx context.Context, userID uuid.UUID) ([]Identity, error)

	CreateSession(ctx context.Context, userID uuid.UUID, tokenHash []byte, kind string, expiresAt, at time.Time) (Session, error)
	// GetSession returns ErrUnauthorized when the token is unknown, expired, or the user is disabled.
	GetSession(ctx context.Context, tokenHash []byte, now time.Time) (Session, User, error)
	DeleteSession(ctx context.Context, id uuid.UUID) error
	// SessionLives reports whether GetSession would still take the token of
	// the session, for one without a grant.
	SessionLives(ctx context.Context, id uuid.UUID, now time.Time) (bool, error)
	TouchSession(ctx context.Context, id uuid.UUID, at time.Time) error

	// CreateOrg creates an org owned by ownerID. The slug is baseSlug, made
	// unique. uniqueName is its handle, already checked by the kit's
	// handle.Service, or "" for none; when it is taken nothing is made and the
	// error is handle.ErrUnavailable. Someone who owns kitorg.MaxOwned orgs gets
	// kitorg.ErrLimit.
	CreateOrg(ctx context.Context, ownerID uuid.UUID, name, baseSlug, uniqueName string, at time.Time) (Org, error)
	// OrgHandles is the storage of unique org names (migration 0052).
	OrgHandles() handle.Store
	// GetOrg returns ErrNotFound for a missing or deleted org. Role is empty.
	GetOrg(ctx context.Context, id uuid.UUID) (Org, error)
	// OrgRole returns ErrNotFound when the user is not a member or the org is deleted or missing.
	OrgRole(ctx context.Context, orgID, userID uuid.UUID) (string, error)
	// ListUserOrgs returns the caller's orgs with their role, oldest first.
	ListUserOrgs(ctx context.Context, userID uuid.UUID) ([]Org, error)
	RenameOrg(ctx context.Context, id uuid.UUID, name string) (Org, error)
	// DeleteOrg soft-deletes the org and every project in it, and revokes every
	// host credential of the org in one transaction. It returns the host ids.
	DeleteOrg(ctx context.Context, id uuid.UUID, at time.Time) ([]uuid.UUID, error)
	ListOrgMembers(ctx context.Context, orgID uuid.UUID, limit int, cursor *Cursor) ([]OrgMember, *Cursor, error)
	// AddOrgMember adds admin or member. An existing member is ErrConflict, an
	// account kitorg.ErrPersonal. Project roles the person still has in the org
	// end first (spec-personal-spaces, "Nothing old comes back").
	AddOrgMember(ctx context.Context, orgID, userID uuid.UUID, role string, addedBy uuid.UUID, at time.Time) (OrgMember, OrgRemoval, error)
	// UpdateOrgMemberRole changes admin or member. The owner is ErrOwner. A
	// member who no longer manages the org loses their open invite links in it.
	UpdateOrgMemberRole(ctx context.Context, orgID, userID uuid.UUID, role string, at time.Time) (OrgMember, error)
	// RemoveOrgMember removes a member with all their project roles in the org
	// and their open invite links. The owner is ErrOwner. It returns the
	// projects whose ownership passed to the org's owner.
	RemoveOrgMember(ctx context.Context, orgID, userID uuid.UUID, at time.Time) (OrgRemoval, error)
	// TransferOrgOwnership makes newOwner (an org member) the owner and the old owner an admin.
	TransferOrgOwnership(ctx context.Context, orgID, newOwner uuid.UUID) error

	// CreateProject creates a project in orgID with ownerID as project owner.
	CreateProject(ctx context.Context, orgID, ownerID uuid.UUID, name, baseSlug string, at time.Time) (Project, error)
	// ListAllProjects returns the projects the user has a role in: a role on
	// the project (via "member") or as owner or admin of its org (via "org",
	// role "admin"). Most callers read further without another check, so it
	// never lists a project that only its visibility opens.
	ListAllProjects(ctx context.Context, userID uuid.UUID) ([]Project, error)
	// ListOrgProjects is ListAllProjects limited to one org.
	ListOrgProjects(ctx context.Context, orgID, userID uuid.UUID) ([]Project, error)
	// ListVisibleProjects also lists the projects that only their visibility
	// opens (via "visibility"), paged, in every org or in orgID. Only the three
	// project list routes may call it (TestVisibleProjectsCallers).
	ListVisibleProjects(ctx context.Context, userID uuid.UUID, orgID *uuid.UUID, limit int, cursor *Cursor) ([]Project, *Cursor, error)
	GetProject(ctx context.Context, id uuid.UUID) (Project, error)
	// Role returns ErrNotFound when the user is not a member or the project is deleted or missing.
	// It is membership only; ProjectAccess also reports the org role.
	Role(ctx context.Context, projectID, userID uuid.UUID) (string, error)
	// ProjectAccess returns ErrNotFound when the project is missing or deleted.
	ProjectAccess(ctx context.Context, projectID, userID uuid.UUID) (ProjectAccess, error)
	RenameProject(ctx context.Context, id uuid.UUID, name string) (Project, error)
	// DeleteProject soft-deletes the project (api-v1 v1.24 item 7). It revokes
	// no host: it deletes the project's host_access rows, revokes join tokens
	// that grant the project, marks the project's services gone, and deletes
	// its invites, catalog and secrets, in one transaction.
	DeleteProject(ctx context.Context, id uuid.UUID, at time.Time) error

	ProjectPeopleStore
	BuiltInStore
	LogLimitStore

	// CreateJoinToken creates an org token. A grant whose project is not a live
	// project of orgID is ErrNotFound.
	CreateJoinToken(ctx context.Context, orgID uuid.UUID, hash []byte, hint *string, grant *TokenGrant, createdBy uuid.UUID, expiresAt, at time.Time) (JoinToken, error)
	// ListJoinTokens lists the org's tokens. grantProject non-nil keeps only
	// tokens whose grant names that project (the v1.0 project routes).
	ListJoinTokens(ctx context.Context, orgID uuid.UUID, grantProject *uuid.UUID, limit int, cursor *Cursor) ([]JoinToken, *Cursor, error)
	// RevokeJoinToken revokes an org token. With grantProject non-nil, a token
	// whose grant names another project is ErrNotFound.
	RevokeJoinToken(ctx context.Context, orgID uuid.UUID, grantProject *uuid.UUID, tokenID uuid.UUID, at time.Time) error
	// ConsumeJoinToken marks the token used and creates the host and credential in one step.
	// The host joins the token's org with a name unique in that org, and the
	// token's grant becomes a host_access row in the same transaction.
	// A bad, used, revoked, or expired token, or a deleted org, returns ErrUnauthorized.
	ConsumeJoinToken(ctx context.Context, tokenHash []byte, in EnrollInput, credentialID uuid.UUID, credentialHash []byte, at time.Time) (Host, error)

	CreateInvite(ctx context.Context, projectID uuid.UUID, hash []byte, role string, createdBy uuid.UUID, expiresAt, at time.Time, maxUses int) (Invite, error)
	// ListInvites returns every invite of the project, newest first, including unusable rows.
	ListInvites(ctx context.Context, projectID uuid.UUID, limit int, cursor *Cursor) ([]Invite, *Cursor, error)
	// RevokeInvite sets revoked_at. A second call keeps the original time. Another project's invite is ErrNotFound.
	RevokeInvite(ctx context.Context, projectID, inviteID uuid.UUID, at time.Time) error
	// LookupInvite does not change state. An unknown digest, or an expired, revoked, used-up, or deleted-project invite, is ErrNotFound,
	// and so is one whose maker may no longer invite (api-v1 v1.126).
	LookupInvite(ctx context.Context, tokenHash []byte, userID uuid.UUID, at time.Time) (InviteLookup, error)
	// AcceptInvite makes the caller a member of the project's org, if they are not in it, and gives them the invite's
	// role on the project. Someone with a role keeps the higher one. A use is counted when anything changed.
	// Unknown and unusable tokens are ErrNotFound.
	AcceptInvite(ctx context.Context, tokenHash []byte, userID uuid.UUID, at time.Time) (InviteAccept, error)

	GetHost(ctx context.Context, id uuid.UUID) (Host, error)
	// ListHosts returns the hosts projectID has access to, ordered by name,
	// then id, with AccessLevel set to that project's level. A cursor resumes
	// by comparing (name, id) with the cursor's values (Rank is always 0).
	// It does not look the cursor host up.
	ListHosts(ctx context.Context, projectID uuid.UUID, limit int, cursor *Cursor) ([]Host, *Cursor, error)
	// ListOrgHosts returns every host of the org with Access filled, paged like ListHosts.
	ListOrgHosts(ctx context.Context, orgID uuid.UUID, limit int, cursor *Cursor) ([]Host, *Cursor, error)
	// HostFacts returns ErrNotFound when the host does not exist.
	HostFacts(ctx context.Context, userID, hostID uuid.UUID) (HostFacts, error)
	// ListHostAccess returns the host's access rows ordered by project name, then id.
	ListHostAccess(ctx context.Context, hostID uuid.UUID) ([]HostAccess, error)
	// PutHostAccess inserts or updates a row. created is true on insert. A
	// missing or revoked host, a deleted org, or a project that is missing,
	// deleted or not in the host's org, returns ErrNotFound.
	PutHostAccess(ctx context.Context, hostID, projectID uuid.UUID, level string, grantedBy uuid.UUID, at time.Time) (HostAccess, bool, error)
	// DeleteHostAccess removes the row. ErrConflict when that project still
	// has live services on the host, unless reassignOrg moves them to the org
	// (project_id null) in the same transaction. It returns the removed row.
	DeleteHostAccess(ctx context.Context, hostID, projectID uuid.UUID, reassignOrg bool) (HostAccess, error)
	RevokeHost(ctx context.Context, hostID uuid.UUID, at time.Time) error
	// RenameHost sets a live host's name (api-v1 v1.38 item 2) and returns
	// the name it had. The same name changes nothing. ErrNotFound for an
	// unknown host, ErrState for a revoked one, ErrConflict when a live host
	// of the org already has the name.
	RenameHost(ctx context.Context, hostID uuid.UUID, name string) (string, error)
	// ArchiveHost removes a revoked host from the lists (api-v1 v1.40) and
	// returns its archived_at. changed is true only when this call wrote it;
	// an already archived host keeps its time and nothing is written.
	// ErrNotFound for an unknown host, ErrState for a live one.
	ArchiveHost(ctx context.Context, hostID uuid.UUID, at time.Time) (archivedAt time.Time, changed bool, err error)
	TouchHost(ctx context.Context, hostID uuid.UUID, at time.Time, version, osName, arch string) error

	// LookupCredential finds the credential by digest. Revoked rows are returned
	// so the caller can answer forbidden rather than unauthenticated.
	// Unknown digests return ErrUnauthorized.
	LookupCredential(ctx context.Context, hash []byte) (Credential, Host, error)

	// ListServices returns at most 500 services on the host, ordered by name.
	// projects nil returns every service. A non-nil slice, including an empty
	// one, returns services whose project_id is in that set.
	ListServices(ctx context.Context, hostID uuid.UUID, projects []uuid.UUID, now time.Time) ([]Service, error)
	GetService(ctx context.Context, id uuid.UUID, now time.Time) (Service, error)
	// EntryContainerHosts returns, ordered by host name, the hosts whose
	// latest services report still has a container of projectID's entry
	// (gone_at null): a Deploybot-owned row of the entry, or, when
	// containerName is not "", a discovered container row of that name (a
	// deleted entry's container is reported as discovered; api-v1 v1.79).
	// Revoked and archived hosts are left out: nothing can reach them.
	EntryContainerHosts(ctx context.Context, projectID uuid.UUID, entry, containerName string) ([]Host, error)
	// ListProjectServices returns the v1.3 rows for projectID, inside View.
	// Filtering, search, sort, total, and paging happen in the store.
	// A HostID those rows cannot reach returns ErrInvalid.
	ListProjectServices(ctx context.Context, projectID uuid.UUID, q ServiceListQuery, now time.Time) (ServicePage, error)
	// SetServiceDisplayName sets or clears display_name. name nil clears it.
	// A case-insensitive duplicate on the same host returns ErrConflict.
	// A missing service returns ErrNotFound. Rediscovery does not call this.
	SetServiceDisplayName(ctx context.Context, id uuid.UUID, name *string, now time.Time) (Service, error)
	// UpsertDiscovered stores one services report for hostID.
	// complete false writes nothing and does not read the host; presence
	// is ignored. complete true upserts items and clears gone_at on those
	// rows. presence true also sets gone_at to at on this host's other
	// rows that are still present. A row that is already gone keeps its
	// time. Other hosts are not modified. Ids, display_name, and health
	// checks are not modified.
	UpsertDiscovered(ctx context.Context, hostID uuid.UUID, items []Discovered, at time.Time, complete bool, presence bool) error
	ReplaceHealthChecks(ctx context.Context, serviceID uuid.UUID, checks []HealthCheckInput) ([]HealthCheck, error)
	ListHealthChecks(ctx context.Context, serviceID uuid.UUID) ([]HealthCheck, error)
	// ListHealthChecksForServices reads the checks of many services in one call
	// (api-v1 v1.18 include=health_checks). Keys are service ids; a service
	// without checks has no key. Each slice is ordered by id like ListHealthChecks.
	ListHealthChecksForServices(ctx context.Context, serviceIDs []string) (map[string][]HealthCheck, error)
	HealthChecksForHost(ctx context.Context, hostID uuid.UUID) ([]AgentCheck, error)

	// InsertBatch inserts samples once per (host, batch). inserted is false when the batch was already stored.
	InsertBatch(ctx context.Context, hostID, batchID uuid.UUID, samples []Sample, at time.Time) (inserted bool, err error)
	// QueryChart returns at most 500 aggregated buckets per series. It does not return raw samples.
	// path is the disk mount (m=disk only; "" is "/", api-v1 v1.49 item 4).
	QueryChart(ctx context.Context, hostID uuid.UUID, measurement, path string, from, to time.Time, stepSec int) ([]ChartSeries, error)
	LoadMetric(ctx context.Context, hostID uuid.UUID, measurement string, from, to time.Time) ([]Sample, error)
	// LatestProcesses returns the newest sample group for the host, sorted and
	// limited in the store. It is not filtered by service project.
	LatestProcesses(ctx context.Context, hostID uuid.UUID, since time.Time, sortKey string, limit int) (*time.Time, []ProcessItem, error)
	HealthHistory(ctx context.Context, serviceID uuid.UUID, from, to time.Time, limit int) ([]HealthPoint, error)
	// DeleteExpiredDevices removes device codes with expires_at before the cutoff and returns their hashes.
	DeleteExpiredDevices(ctx context.Context, before time.Time) ([][]byte, error)
	// DeleteOldBatches removes ingest batch ids received before the cutoff.
	DeleteOldBatches(ctx context.Context, before time.Time) error

	// AddListenerLooks adds one look to each port's UTC day of at, at most one
	// element per port (api-v1 v1.88).
	AddListenerLooks(ctx context.Context, hostID uuid.UUID, looks []ListenerLook, at time.Time) error
	// ListListenerDays returns the host's kept days, by port, oldest first.
	ListListenerDays(ctx context.Context, hostID uuid.UUID) ([]ListenerDay, error)
	// PruneListenerDays deletes the days before before's UTC day.
	PruneListenerDays(ctx context.Context, before time.Time) error

	InsertAudit(ctx context.Context, row AuditRow) error
	ListAudit(ctx context.Context, projectID uuid.UUID, limit int, cursor *Cursor) ([]AuditEntry, *Cursor, error)
	// ListOrgAudit returns the rows whose org_id is orgID, newest first.
	ListOrgAudit(ctx context.Context, orgID uuid.UUID, limit int, cursor *Cursor) ([]AuditEntry, *Cursor, error)
	// LatestCatalogDeploy returns the newest catalog.deploy audit row of the
	// project for entry on host (detail entry, host_id), or ErrNotFound. Only
	// ID, At, Action, Decision and Detail are set (api-v1 v1.29 item 7).
	LatestCatalogDeploy(ctx context.Context, projectID uuid.UUID, entry string, hostID uuid.UUID) (AuditEntry, error)

	CreateDevice(ctx context.Context, row Device) error
	DeviceByUserCode(ctx context.Context, code string) (Device, error)
	DeviceByHash(ctx context.Context, hash []byte) (Device, error)
	ApproveDevice(ctx context.Context, code string, userID uuid.UUID, at time.Time) error
	DenyDevice(ctx context.Context, code string, userID uuid.UUID, at time.Time) error
	// ConsumeDevice marks an approved, unconsumed, unexpired device used and returns it.
	// A lost race returns ErrConflict.
	ConsumeDevice(ctx context.Context, hash []byte, at time.Time) (Device, error)

	PutOAuthClient(ctx context.Context, c OAuthClient) error
	GetOAuthClient(ctx context.Context, id string) (OAuthClient, error)
	TouchOAuthClient(ctx context.Context, id string, at time.Time) error
	DeleteStalePublicClients(ctx context.Context, before time.Time) error

	InsertOAuthRequest(ctx context.Context, req OAuthRequest) error
	GetOAuthRequest(ctx context.Context, id string) (OAuthRequest, error)
	// ApproveOAuth reuses or creates the grant, stores the code, and marks the request allowed.
	// An unknown, expired, or already decided request returns ErrNotFound.
	ApproveOAuth(ctx context.Context, in ApproveCode) (OAuthGrant, error)
	// DenyOAuth marks the request denied. An unknown, expired, or decided request returns ErrNotFound.
	DenyOAuth(ctx context.Context, requestID string, userID uuid.UUID, at time.Time) (OAuthRequest, error)

	FindLiveGrant(ctx context.Context, userID uuid.UUID, clientID, resource string) (OAuthGrant, error)
	ListUserGrants(ctx context.Context, userID uuid.UUID) ([]OAuthGrant, error)
	// RevokeUserGrant revokes the family when the grant is active and owned by userID.
	// Anything else returns ErrNotFound.
	RevokeUserGrant(ctx context.Context, userID, grantID uuid.UUID, at time.Time) error

	PeekOAuthCode(ctx context.Context, hash []byte) (OAuthCode, error)
	// RedeemOAuthCode consumes a code and inserts the access and refresh sessions.
	// A second call revokes the sessions issued from the first redemption and returns ErrReuse.
	// A resource mismatch returns ErrTarget and does not consume the code.
	// A client or redirect mismatch returns ErrInvalid and does not consume the code.
	// An expired code returns ErrExpired and does not consume the code.
	RedeemOAuthCode(ctx context.Context, in RedeemCode) (access Session, refresh Session, err error)
	// RotateRefresh revokes the presented refresh token and inserts a new pair.
	// An already-rotated token revokes the family and returns ErrReuse.
	// A resource mismatch returns ErrTarget and does not rotate.
	RotateRefresh(ctx context.Context, in RotateRefresh) (access Session, refresh Session, err error)
	// IssueDelegated checks the subject under a lock and inserts an api_delegated session.
	// A subject that fails the oauth-v1 §4.3 rules returns ErrUnauthorized.
	IssueDelegated(ctx context.Context, in IssueDelegated) (Session, error)
	// IssueProjectView does the same for a project_view session. It does not
	// look at the user's role in the project.
	IssueProjectView(ctx context.Context, in IssueProjectView) (Session, error)
	// IssueDeviceAccess opens a device grant family and inserts an mcp_access session.
	IssueDeviceAccess(ctx context.Context, in IssueDevice) (Session, error)
	// RevokeTokenFamily revokes the grant family of an mcp_access or mcp_refresh token.
	// Unknown digests return Found false and a nil error.
	RevokeTokenFamily(ctx context.Context, tokenHash []byte, at time.Time, allowClient string, confidential bool) (RevokeResult, error)

	CreateBoundSession(ctx context.Context, in BoundSession) (Session, error)

	CreateCatalogEntry(ctx context.Context, projectID uuid.UUID, in CatalogWrite) (CatalogEntry, error)
	// ReplaceCatalogEntry updates the spec. oldHash is the hash before the write.
	ReplaceCatalogEntry(ctx context.Context, projectID uuid.UUID, name string, in CatalogWrite) (oldHash string, entry CatalogEntry, err error)
	// DeleteCatalogEntry removes the entry. Grants and confirmations go with it.
	DeleteCatalogEntry(ctx context.Context, projectID uuid.UUID, name string) (CatalogEntry, error)
	GetCatalogEntry(ctx context.Context, projectID uuid.UUID, name string) (CatalogEntry, error)
	ListCatalogEntries(ctx context.Context, projectID uuid.UUID) ([]CatalogEntry, error)
	// CatalogLastDeployed returns, by entry ID, the newest deploy or run that a
	// person or AI started (via console or mcp; api-v1 v1.21). An image entry
	// uses the newest image_deploys started_at on any host with any outcome; a
	// program entry uses the newest allowed program.run audit row for its name
	// in projectID. Entries with none are absent. It runs at most one query per
	// kind, whatever the number of entries.
	CatalogLastDeployed(ctx context.Context, projectID uuid.UUID, entries []CatalogEntry) (map[uuid.UUID]time.Time, error)
	ListCatalogGrants(ctx context.Context, entryID uuid.UUID) ([]CatalogGrant, error)
	ReplaceCatalogGrants(ctx context.Context, projectID uuid.UUID, name string, grants []CatalogGrant) error

	// HostProjectAccess is the project's access level on the host, "deploy"
	// or "metrics", or "" when it has none. A missing host is ErrNotFound.
	HostProjectAccess(ctx context.Context, projectID, hostID uuid.UUID) (string, error)

	PutConfirmation(ctx context.Context, hash []byte, c CatalogConfirmation) error
	GetConfirmation(ctx context.Context, hash []byte) (CatalogConfirmation, error)
	// MarkConfirmationUsed sets used_at when the row is unused, unexpired, and owned by userID.
	// Anything else is ErrNotFound.
	MarkConfirmationUsed(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error
	// ReopenConfirmation clears used_at of a row owned by userID and used
	// at or before at, after the host refused the task so nothing ran
	// (api-v1 v1.55 item 2). expires_at becomes at least until, even when
	// the plan expired while the host was asked. It returns the row's
	// expires_at; anything else is ErrNotFound.
	ReopenConfirmation(ctx context.Context, hash []byte, userID uuid.UUID, at, until time.Time) (time.Time, error)
	// PutServiceConfirmation inserts one health-check plan. A duplicate token hash is ErrConflict.
	PutServiceConfirmation(ctx context.Context, hash []byte, c ServiceConfirmation) error
	GetServiceConfirmation(ctx context.Context, hash []byte) (ServiceConfirmation, error)
	// MarkServiceConfirmationUsed sets used_at when the row is unused, unexpired, and owned by userID.
	// Anything else is ErrNotFound. It does not read catalog_confirmations.
	MarkServiceConfirmationUsed(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error
	// CommitHealthReplacement locks the service row, compares its check set
	// with the confirmation's current hash, marks the plan used, and replaces
	// the checks. A mismatch is ErrConflict and does not mark the plan.
	// Unknown, used, expired, and foreign plans are ErrNotFound.
	// The console ReplaceHealthChecks takes the same service lock.
	CommitHealthReplacement(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) ([]HealthCheck, error)
	// PutCatalogWriteConfirmation inserts one catalog-write plan. A duplicate token hash is ErrConflict.
	PutCatalogWriteConfirmation(ctx context.Context, hash []byte, c CatalogWriteConfirmation) error
	GetCatalogWriteConfirmation(ctx context.Context, hash []byte) (CatalogWriteConfirmation, error)
	// CommitCatalogWrite locks the plan, re-checks the name or spec_hash, applies
	// the write through the console create, replace, or delete path, and marks
	// the plan used. in.Name must equal the row's entry name. For create and
	// update, in.ImageRaw must be the same JSON value as the stored body.
	// A taken create name, a spec_hash mismatch, a missing update or delete
	// entry, or a body mismatch is ErrConflict and does not mark the plan.
	// Unknown, used, expired, and foreign plans are ErrNotFound.
	// oldHash is empty for create and is the previous hash for update.
	CommitCatalogWrite(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time, in CatalogWrite) (oldHash string, entry CatalogEntry, err error)
	// MarkCatalogWriteConfirmationUsed sets used_at of a remove_leftover plan
	// (api-v1 v1.79) when it is unused, unexpired, and owned by userID.
	// Anything else, including another action, is ErrNotFound.
	MarkCatalogWriteConfirmationUsed(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error
	// GetIdempotency returns ErrNotFound when the key is missing or older than IdempotencyTTL.
	// A stale row is deleted. A claimed row with no response has Pending set.
	GetIdempotency(ctx context.Context, userID uuid.UUID, key string, at time.Time) (IdempotencyRecord, error)
	// ClaimIdempotency inserts (user, key, hash) before the handler acts.
	// claimed is true only for the insert. A finished row with the same hash
	// is returned with claimed false. A different finished hash is ErrConflict.
	// A row with no response yet is ErrPending. A stale row is replaced.
	ClaimIdempotency(ctx context.Context, userID uuid.UUID, key string, hash []byte, at time.Time) (IdempotencyRecord, bool, error)
	PutIdempotency(ctx context.Context, userID uuid.UUID, key string, rec IdempotencyRecord) error
	ReplaceIdempotencyResponse(ctx context.Context, userID uuid.UUID, key string, status int, body []byte) error
	// ReleaseIdempotency deletes the user's key row, claimed or finished, so
	// the next request with that key runs as new (api-v1 v1.42 item 2: a
	// running-operation or changed-plan conflict is not stored). A missing
	// row is not an error.
	ReleaseIdempotency(ctx context.Context, userID uuid.UUID, key string) error
	SetHostPrograms(ctx context.Context, hostID uuid.UUID, programs *HostPrograms) error
	// SetHostSpecs stores what the host is made of (api-v1 v1.110).
	SetHostSpecs(ctx context.Context, hostID uuid.UUID, specs HostSpecs) error

	// BeginImageOp inserts one in-flight deploy for (host, entry).
	// until is the deadline stored on the row. A second in-flight row whose
	// deadline is still after at returns *ImageOpRunning (an ErrConflict). A row whose deadline
	// is missing or not after at is marked outcome timeout in the same
	// transaction, and the new row proceeds.
	BeginImageOp(ctx context.Context, entryID, hostID uuid.UUID, specHash string, by uuid.UUID, via string, at, until time.Time) (ImageDeploy, error)
	// FinishImageDeploy records the outcome and clears in-flight.
	FinishImageDeploy(ctx context.Context, id uuid.UUID, outcome string, digest *string, exitCode *int, at time.Time) (ImageDeploy, error)
	// FinishImageDeployWith is FinishImageDeploy that also stores the
	// reason, final container state and log tail (api-v1 v1.47).
	FinishImageDeployWith(ctx context.Context, id uuid.UUID, in DeployFinish) (ImageDeploy, error)
	// GetImageDeploy returns one finished or in-flight row of (entry, host)
	// with its LogTail, or ErrNotFound (api-v1 v1.47).
	GetImageDeploy(ctx context.Context, entryID, hostID, id uuid.UUID) (ImageDeploy, error)
	// ReleaseImageOp deletes an in-flight row. A finished row is left as it is.
	ReleaseImageOp(ctx context.Context, id uuid.UUID) error
	// SetImageOpTask records the agent task id and action (deploy or
	// rollback) on an in-flight row before the task is sent (api-v1 v1.50
	// item 3), and the volumes of its container (api-v1 v1.141): nil for a
	// rollback, whose container has those of an earlier deploy. ErrNotFound when
	// the row is not in flight.
	SetImageOpTask(ctx context.Context, id, taskID uuid.UUID, action string, volumes []string) error
	// ImageDeployByTask returns the row of host whose task id is taskID,
	// with its action, project and entry name, or ErrNotFound.
	ImageDeployByTask(ctx context.Context, hostID, taskID uuid.UUID) (DeployTask, error)
	// SettleLateImageDeploy stores a late result on a row that is still in
	// flight (finished_at becomes in.At) or was settled timeout by a
	// different outcome (finished_at is kept, so history order does not
	// move). Any other row, and a timeout row given timeout again, is
	// ErrNotFound and left alone (api-v1 v1.50 items 3 and 9).
	SettleLateImageDeploy(ctx context.Context, id uuid.UUID, in DeployFinish) (ImageDeploy, error)
	// TimeoutStaleImageOps settles every in-flight row whose in_flight_until
	// is before at as outcome timeout with finished_at at, and returns those
	// rows with their project and entry name (api-v1 v1.50; Action is the
	// stored task action or ""). It holds no state outside the store.
	TimeoutStaleImageOps(ctx context.Context, at time.Time) ([]DeployTask, error)
	// ListImageDeploys returns finished rows newest first: the newest 50
	// non-automatic rows, plus at most the newest 20 automatic (via agent)
	// rows newer than the oldest of those (v1.15 rev 2 item 5).
	ListImageDeploys(ctx context.Context, entryID, hostID uuid.UUID) ([]ImageDeploy, error)
	// RunningImageOp returns the in-flight row for (entry, host), whatever
	// its deadline, or ErrNotFound when there is none (api-v1 v1.42 item 1).
	RunningImageOp(ctx context.Context, entryID, hostID uuid.UUID) (ImageDeploy, error)
	// HostImageOpRunning reports whether any entry has an image operation in
	// flight on the host, its deadline still after at.
	HostImageOpRunning(ctx context.Context, hostID uuid.UUID, at time.Time) (bool, error)
	// RollbackDigests returns up to three newest distinct succeeded or unchanged digests.
	RollbackDigests(ctx context.Context, entryID, hostID uuid.UUID) ([]string, error)
	// ImageDigestHolds lists the digests the given image entries hold
	// (api-v1 v1.45 §5): a live service of the entry running it, and
	// DeployHolds of each host's deploy rows.
	ImageDigestHolds(ctx context.Context, entries []EntryKey) ([]DigestHold, error)
	// AutoActionTarget resolves an auto_action's project slug and entry name
	// for one host. ErrNotFound: unknown or deleted project, no image entry of
	// that name, or a project without deploy access to the host. It writes nothing.
	AutoActionTarget(ctx context.Context, hostID uuid.UUID, projectSlug, entry string) (AutoTarget, error)
	// RecordAutoAction stores one agent automatic action as a finished
	// image_deploys row with via agent and no user (api-v1 v1.15 item 3).
	// spec_hash is the entry's last finished row on the host (the entry's
	// hash when there is none). A nil digest becomes the digest of the last
	// succeeded or unchanged user deploy (never an agent row), except for
	// auto_failed, which stays null. A replayed id returns
	// inserted false and writes nothing. ErrAutoActionLimit when the
	// (entry, host) already has AutoActionsPerHour agent rows in the hour
	// before in.At.
	RecordAutoAction(ctx context.Context, in AutoAction) (row ImageDeploy, inserted bool, err error)

	// Env sets. Value flags (api-v1 v1.27 item 2): every value write in
	// PutEnvSet, CreateEnvSet, MergeEnvSet, and PutEnvKey stores needs_value,
	// reveal_pending, and generated false, except a PutEnvKey with Generated
	// on a secret key, which stores reveal_pending and generated true.
	// MakeEnvKeysSecret stores reveal_pending and generated false and keeps
	// needs_value: making a placeholder secret is not a value write.
	// CreateEnvSetNames stores placeholders with needs_value; duplicate or
	// invalid key names are ErrInvalid. PutEnvSet with "" for an existing
	// secret key is ErrSecretEmpty and writes nothing, as for MergeEnvSet.
	// RevealEnvKey clears reveal_pending only.
	//
	// ListEnvKeyNames returns key names only, including sets that have none.
	ListEnvKeyNames(ctx context.Context, projectID uuid.UUID) (map[string][]string, error)
	ListEnvSets(ctx context.Context, projectID uuid.UUID) ([]EnvSet, error)
	GetEnvSet(ctx context.Context, projectID uuid.UUID, name string) (EnvSet, error)
	// PutEnvSet replaces the set. A key already in the set keeps is_secret.
	// A key new to the set is secret when newKeysSecret is true.
	// Keys left out are removed.
	// Referencing image entries are rehashed.
	PutEnvSet(ctx context.Context, projectID uuid.UUID, name string, keys []EnvSecret, actor uuid.UUID, at time.Time, newKeysSecret bool) (EnvSet, error)
	// CreateEnvSet creates the set with keys (api-v1 v1.19 mode create).
	// An existing set is ErrConflict and nothing changes. Each key is secret
	// when newKeysSecret is true. Referencing image entries are rehashed.
	CreateEnvSet(ctx context.Context, projectID uuid.UUID, name string, keys []EnvSecret, actor uuid.UUID, at time.Time, newKeysSecret bool) (EnvSet, error)
	// MergeEnvSet upserts keys into an existing set (api-v1 v1.19 mode merge).
	// A missing set is ErrNotFound. A key already in the set keeps is_secret;
	// a key new to the set is secret when newKeysSecret is true. Keys left out
	// are kept. An empty Plain for an existing secret key is ErrSecretEmpty.
	// Any error writes nothing. Referencing image entries are rehashed.
	// It returns the set and the names new to the set, sorted.
	MergeEnvSet(ctx context.Context, projectID uuid.UUID, name string, keys []EnvSecret, actor uuid.UUID, at time.Time, newKeysSecret bool) (EnvSet, []string, error)
	// PutEnvKey creates the set when it is absent and upserts one key.
	// A Generated put on an existing key is ErrKeyExists, checked first,
	// unless the key is a needs_value placeholder, which it fills (v1.27).
	// A Secret that differs from the stored flag is ErrSecretFixed.
	// An empty Plain for an existing secret key is ErrSecretEmpty; nothing is written.
	// The bool is true when the key was created. Only a created key rehashes.
	// With Regenerate (and Generated) the key must already exist, be secret
	// and hold a generated value: a missing set or key is ErrNotFound and
	// writes nothing, a plain key is ErrSecretFixed, a hand-entered value is
	// ErrNotGenerated (v1.56); ErrKeyExists does not apply.
	PutEnvKey(ctx context.Context, projectID uuid.UUID, name string, in EnvKeyPut, actor uuid.UUID, at time.Time) (EnvKey, bool, error)
	// MakeEnvKeysSecret marks plain keys secret in one transaction (api-v1 v1.17).
	// It locks the set, then the named values, and calls seal with each plain
	// value. A missing set is ErrNotFound; a key not in the set is
	// *MissingEnvKeyError and nothing changes. Keys already secret are skipped.
	// The set's updated_at and updated_by change only when a key changed.
	// There is no rehash: spec_hash covers key names only.
	// It returns the set and the changed key names, sorted.
	MakeEnvKeysSecret(ctx context.Context, projectID uuid.UUID, name string, keys []string, seal EnvSealer, actor uuid.UUID, at time.Time) (EnvSet, []string, error)
	// RevealEnvKey clears reveal_pending on one key in a single statement and
	// returns its sealed material (api-v1 v1.27 item 3). A missing set or key
	// is ErrNotFound; a key that was not pending is ErrConflict. At most one
	// call succeeds per generated write.
	RevealEnvKey(ctx context.Context, projectID uuid.UUID, name, key string) (EnvMaterial, error)
	// CreateEnvSetNames creates a set from key names only (api-v1 v1.27 item
	// 4): generated keys and placeholders (see EnvKeyCreate). An existing set
	// is ErrConflict. With confirm (a token hash), the env set plan is checked
	// and marked used in the same transaction: a missing, used, or expired plan,
	// or another actor's, is ErrNotFound. Any error writes nothing and leaves
	// the plan unused.
	CreateEnvSetNames(ctx context.Context, projectID uuid.UUID, name string, keys []EnvKeyCreate, confirm []byte, actor uuid.UUID, at time.Time) (EnvSet, error)
	// PutEnvSetConfirmation inserts one env set plan and drops expired ones.
	// A duplicate token hash is ErrConflict.
	PutEnvSetConfirmation(ctx context.Context, hash []byte, c EnvSetConfirmation) error
	GetEnvSetConfirmation(ctx context.Context, hash []byte) (EnvSetConfirmation, error)
	// DeleteEnvKey removes one key and leaves the set, including an empty set.
	// A missing set or key is ErrNotFound. Referencing entries are rehashed.
	DeleteEnvKey(ctx context.Context, projectID uuid.UUID, name, key string, actor uuid.UUID, at time.Time) error
	// DeleteEnvSet returns ErrConflict when an image entry references the set.
	DeleteEnvSet(ctx context.Context, projectID uuid.UUID, name string) error
	// ApplyEnvSetChange applies a confirmed env set plan (api-v1 v1.33 items
	// 1 and 2) in one transaction: it locks and checks the plan (confirm, a
	// token hash: a missing, used, expired or foreign plan, or a missing set,
	// is ErrNotFound), then deletes the set (ErrConflict when an entry names
	// it), or applies Set (existing plain keys only), Add (new keys only),
	// Remove (existing keys) and MakeSecret (existing keys; seal is called
	// with each plain value), and marks the plan used. A key whose state no
	// longer fits is ErrConflict. Any error writes nothing and leaves the
	// plan unused. Referencing entries are rehashed.
	ApplyEnvSetChange(ctx context.Context, projectID uuid.UUID, name string, ch EnvSetChange, confirm []byte, seal EnvSealer, actor uuid.UUID, at time.Time) (EnvSet, error)
	// ListEnvMaterial returns plaintext and ciphertext for one set. It is not an HTTP body.
	ListEnvMaterial(ctx context.Context, projectID uuid.UUID, name string) ([]EnvMaterial, error)
	// ListLiveRetired returns the project's retired secret values that the
	// image entry may still hold (api-v1 v1.74): those retired after the
	// newest successful deploy on any host the entry has one on, less
	// RetiredFreshMargin. A host
	// whose newest success is a rollback (by hand or by the agent) counts
	// as holding every retired value, since the container it brought back
	// is older. Every write that replaces or removes a secret value that
	// had one retires it in the same transaction; a plain value or a
	// needs_value placeholder never is.
	ListLiveRetired(ctx context.Context, projectID, entryID uuid.UUID) ([]RetiredValue, error)
	// PruneRetired deletes retired values live for no image entry of their
	// project (all projects when projectID is nil) and returns how many.
	PruneRetired(ctx context.Context, projectID *uuid.UUID) (int, error)

	ListRegistries(ctx context.Context, projectID uuid.UUID) ([]Registry, error)
	PutRegistry(ctx context.Context, projectID uuid.UUID, host string, in RegistryWrite, actor uuid.UUID, at time.Time) (Registry, error)
	DeleteRegistry(ctx context.Context, projectID uuid.UUID, host string) error
	// GetRegistryMaterial returns one ciphertext. A missing host is ErrNotFound.
	GetRegistryMaterial(ctx context.Context, projectID uuid.UUID, host string) (RegistryMaterial, error)
	// RefreshRegistry stores a refreshed GitHub token on the github row
	// whose refresh nonce is still oldRefreshNonce (api-v1 v1.43): the
	// access token and the refresh material, nothing else (updated_at and
	// updated_by stay). It reports false, writing nothing, when no such row
	// exists (a lost race, a reconnect, a delete).
	RefreshRegistry(ctx context.Context, projectID uuid.UUID, host string, oldRefreshNonce []byte, in RegistryRefresh) (bool, error)
	// ClearRegistryRefresh drops the refresh token and its expiry from the
	// github row whose refresh nonce is still oldRefreshNonce, keeping the
	// access token and access_expires_at. It reports whether it cleared.
	ClearRegistryRefresh(ctx context.Context, projectID uuid.UUID, host string, oldRefreshNonce []byte) (bool, error)
	// ListRegistryRefreshDue returns the github logins of live projects that
	// hold a refresh token and whose access token expires before before.
	ListRegistryRefreshDue(ctx context.Context, before time.Time) ([]RegistryLogin, error)

	// ListProjectFiles returns metadata sorted by name. SHA256 is nil when secret.
	ListProjectFiles(ctx context.Context, projectID uuid.UUID) ([]ProjectFile, error)
	// GetProjectFile returns metadata. Plain is set only for a plain file.
	GetProjectFile(ctx context.Context, projectID uuid.UUID, name string) (ProjectFile, error)
	// ProjectFileExists reports whether the project has the file, reading no
	// content. A missing or deleted project is ErrNotFound.
	ProjectFileExists(ctx context.Context, projectID uuid.UUID, name string) (bool, error)
	// PutProjectFile creates or replaces one file. A new name past MaxProjectFiles
	// is ErrTooManyFiles. Replacing an existing name is allowed at the limit.
	PutProjectFile(ctx context.Context, projectID uuid.UUID, name string, in FileWrite, actor uuid.UUID, at time.Time) (ProjectFile, error)
	// DeleteProjectFile returns *FileInUse when an image entry names the file.
	DeleteProjectFile(ctx context.Context, projectID uuid.UUID, name string) error
	// ListFileMaterial returns plaintext and ciphertext. It is not an HTTP body.
	ListFileMaterial(ctx context.Context, projectID uuid.UUID) ([]FileMaterial, error)
}
