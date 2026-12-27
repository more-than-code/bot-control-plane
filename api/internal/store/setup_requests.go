package store

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Setup requests (api-v1 v1.76, spec docs/spec-setup-requests.md): an agent
// proposes the steps that put a project on a host (create the project, host
// access, a domain assignment, host policy), and the person who asked
// approves them on one console page. Every step only adds. Since api-v1
// v1.100 one request can cover several projects, and since v1.105 several
// hosts (docs/spec-setup-several-hosts.md). Since v1.111 a step can turn a
// host's edge on (docs/spec-setup-edge-on.md).

// SetupRequestTTL is how long a setup request can be approved (D2). The
// other request types keep RequestTTL.
const SetupRequestTTL = 24 * time.Hour

// MaxSetupProjects is the most projects one setup request covers.
const MaxSetupProjects = 16

// MaxSetupHosts is the most hosts one setup request covers, and
// MaxSetupPairs the most projects times hosts when there are several hosts.
const (
	MaxSetupHosts = 16
	MaxSetupPairs = 32
)

// RequestApproved is the done state of a setup request.
const RequestApproved = "approved"

// RequestTypeSetup is a setup request in the open-requests list.
const RequestTypeSetup = "setup"

// Setup steps, in the order they run.
const (
	StepCreateProject = "create_project"
	StepHostAccess    = "host_access"
	StepDomain        = "domain"
	StepHostPolicy    = "host_policy"
	StepHostEdge      = "host_edge"
)

// SetupStepOrder is the fixed run order of the steps.
var SetupStepOrder = []string{StepCreateProject, StepHostAccess, StepDomain, StepHostPolicy, StepHostEdge}

// Setup step states.
const (
	StepProposed  = "proposed"
	StepAlready   = "already"
	StepDone      = "done"
	StepSkipped   = "skipped"
	StepFailed    = "failed"
	StepNeedsRoot = "needs_root"
)

// ErrTooManySetupRequests is a create when the user already has
// MaxOpenRequests open setup requests.
var ErrTooManySetupRequests = errors.New("too many open setup requests; finish or wait for the ones you have")

// SetupStep is one step: what it asks for and, once tried, its result.
// Only the fields of its kind are set.
type SetupStep struct {
	Step  string `json:"step"`
	State string `json:"state"`
	// ProjectNo is the project the step is for, counted from 1, in a request
	// for several projects. It is 0 on a step for all of them (host_policy, host_edge)
	// and on every step of a request for one project.
	ProjectNo int `json:"project_no,omitempty"`
	// HostID is the host of a host_access, host_policy or host_edge step in a request
	// for several hosts, and nil on every other step (see StepHost).
	HostID *uuid.UUID `json:"host_id,omitempty"`
	// Level is the host_access level.
	Level string `json:"level,omitempty"`
	// Project, Images and Edge are what host_policy adds: the project's
	// slug, image patterns and edge = true.
	Project bool     `json:"project,omitempty"`
	Images  []string `json:"images,omitempty"`
	Edge    bool     `json:"edge,omitempty"`
	// DomainID and Pattern are the domain assignment.
	DomainID *uuid.UUID `json:"domain_id,omitempty"`
	Pattern  string     `json:"pattern,omitempty"`
	// ErrorCode and Message are a failed step's refusal.
	ErrorCode string `json:"error_code,omitempty"`
	Message   string `json:"message,omitempty"`
	// Snippet is the runner.toml lines of a needs_root step.
	Snippet string `json:"snippet,omitempty"`
}

// SetupProject is one project of a setup request. ID is uuid.Nil until the
// project exists; Slug is then the slug it would get. Creating it can number
// the slug, even to one another project of the request would get, so Key keeps
// the proposed slug: it names the project in step ids for the life of the
// request. It is empty in a request for one project.
type SetupProject struct {
	Key  string    `json:"key,omitempty"`
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Slug string    `json:"slug"`
}

// SetupHost is one host of a setup request for several, with its name when
// the request was made.
type SetupHost struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// SetupRequest is one stored setup request. It holds at least one project,
// and RequestMeta.ProjectID is not used. HostID is its host, or Hosts are its
// hosts when there are several (HostID is then nil). The slugs of Projects
// with OrgID and the hosts are the subject (one open request per user and
// subject).
type SetupRequest struct {
	RequestMeta
	OrgID    uuid.UUID
	Projects []SetupProject
	HostID   *uuid.UUID
	Hosts    []SetupHost
	Steps    []SetupStep
}

// StepKey names the project in step ids and in the step's project.
func (p SetupProject) StepKey() string { return cmp.Or(p.Key, p.Slug) }

// StepProject is the project st is for, or nil for a step that is for all
// projects of a request for several.
func (r *SetupRequest) StepProject(st SetupStep) *SetupProject {
	if len(r.Projects) == 1 {
		return &r.Projects[0]
	}
	if st.ProjectNo < 1 || st.ProjectNo > len(r.Projects) {
		return nil
	}
	return &r.Projects[st.ProjectNo-1]
}

// StepID names a step within its request: the step's name, followed by the
// project's key on a per-project step of a request for several projects, and
// by "@" and the host's id on a host step of a request for several hosts.
func (r *SetupRequest) StepID(st SetupStep) string {
	id := st.Step
	if p := r.StepProject(st); p != nil && len(r.Projects) > 1 {
		id += ":" + p.StepKey()
	}
	if st.HostID != nil {
		id += "@" + st.HostID.String()
	}
	return id
}

// StepHost is the host st changes, or nil for a step that changes none.
func (r *SetupRequest) StepHost(st SetupStep) *uuid.UUID {
	if st.Step != StepHostAccess && st.Step != StepHostPolicy && st.Step != StepHostEdge {
		return nil
	}
	return cmp.Or(st.HostID, r.HostID)
}

// SubjectHosts is the host part of the subject for several hosts: every id,
// sorted. It is empty for a request with one host or none.
func (r *SetupRequest) SubjectHosts() []string {
	ids := make([]string, len(r.Hosts))
	for i, h := range r.Hosts {
		ids[i] = h.ID.String()
	}
	slices.Sort(ids)
	return ids
}

// HostNames is the names of several hosts, for lists that show the request.
func (r *SetupRequest) HostNames() string {
	names := make([]string, len(r.Hosts))
	for i, h := range r.Hosts {
		names[i] = h.Name
	}
	return strings.Join(names, ", ")
}

// SubjectSlugs is the project part of the subject: every proposed slug, sorted.
func (r *SetupRequest) SubjectSlugs() string {
	slugs := make([]string, len(r.Projects))
	for i, p := range r.Projects {
		slugs[i] = p.StepKey()
	}
	slices.Sort(slugs)
	return strings.Join(slugs, ",")
}

// ProjectNames is every project's name, for lists that show the request.
func (r *SetupRequest) ProjectNames() string {
	names := make([]string, len(r.Projects))
	for i, p := range r.Projects {
		names[i] = p.Name
	}
	return strings.Join(names, ", ")
}

// SetupRequestStore is the persistence of setup requests. A request of a
// deleted org is missing, and so is a request for one project once that
// project is deleted.
type SetupRequestStore interface {
	// CreateSetupRequest stores a pending request. A pending, unexpired
	// request of in.UserID for the same org, project slugs and hosts expires
	// at in.CreatedAt. in.UserID must have fewer than MaxOpenRequests other
	// open setup requests (ErrTooManySetupRequests). Rows RequestKeep past
	// their expiry are removed.
	CreateSetupRequest(ctx context.Context, hash []byte, in SetupRequest) error
	// GetSetupRequest returns one request. An unknown hash is ErrNotFound.
	GetSetupRequest(ctx context.Context, hash []byte) (SetupRequest, error)
	// SaveSetupRequest writes the steps and projects of a pending request of
	// userID after an approval run, and moves it to RequestApproved with
	// done_at when approved is true. Expiry is not checked: an approval
	// that started in time is recorded. Another user's request is
	// ErrNotFound; one no longer pending is ErrRequestUsed.
	SaveSetupRequest(ctx context.Context, hash []byte, userID uuid.UUID, projects []SetupProject, steps []SetupStep, approved bool, at time.Time) error
	// DeclineSetupRequest marks a pending, unexpired request of userID
	// declined, as DeclineConnectRequest does.
	DeclineSetupRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error
}
