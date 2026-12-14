package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// Setup requests (api-v1 v1.76, spec docs/spec-setup-requests.md): an agent
// proposes the steps that put a project on a host (create the project, host
// access, a domain assignment, host policy), and the person who asked
// approves them on one console page. Every step only adds. The request
// embeds RequestMeta; ProjectID is uuid.Nil until the project exists.

// SetupRequestTTL is how long a setup request can be approved (D2). The
// other request types keep RequestTTL.
const SetupRequestTTL = 24 * time.Hour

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
)

// SetupStepOrder is the fixed run order of the steps.
var SetupStepOrder = []string{StepCreateProject, StepHostAccess, StepDomain, StepHostPolicy}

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

// SetupRequest is one stored setup request. ProjectSlug is the slug of the
// named project, or the slug a project to create would get; with OrgID and
// HostID it is the subject (one open request per user and subject).
type SetupRequest struct {
	RequestMeta
	OrgID       uuid.UUID
	ProjectName string
	ProjectSlug string
	HostID      *uuid.UUID
	Steps       []SetupStep
}

// SetupRequestStore is the persistence of setup requests. A request of a
// deleted org, or of a deleted project once one is set, is missing.
type SetupRequestStore interface {
	// CreateSetupRequest stores a pending request. A pending, unexpired
	// request of in.UserID for the same org, project slug and host expires
	// at in.CreatedAt. in.UserID must have fewer than MaxOpenRequests other
	// open setup requests (ErrTooManySetupRequests). Rows RequestKeep past
	// their expiry are removed.
	CreateSetupRequest(ctx context.Context, hash []byte, in SetupRequest) error
	// GetSetupRequest returns one request. An unknown hash is ErrNotFound.
	GetSetupRequest(ctx context.Context, hash []byte) (SetupRequest, error)
	// SaveSetupRequest writes the steps and project of a pending request of
	// userID after an approval run, and moves it to RequestApproved with
	// done_at when approved is true. Expiry is not checked: an approval
	// that started in time is recorded. Another user's request is
	// ErrNotFound; one no longer pending is ErrRequestUsed.
	SaveSetupRequest(ctx context.Context, hash []byte, userID uuid.UUID, projectID uuid.UUID, steps []SetupStep, approved bool, at time.Time) error
	// DeclineSetupRequest marks a pending, unexpired request of userID
	// declined, as DeclineConnectRequest does.
	DeclineSetupRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error
}
