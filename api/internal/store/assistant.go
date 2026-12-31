package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/product-kit/server/turns"
	"github.com/more-than-code/product-kit/server/usage"
)

// Chats with the support agent (api-v1 v1.116, migration 0072, spec
// docs/spec-support-agent.md, step 2). Every read names the person: there is
// no read over all people.

// AssistantChat is one conversation of one person.
type AssistantChat struct {
	// ID is made by the browser, unique for its person only.
	ID        uuid.UUID
	Title     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Roles of an AssistantMessage.
const (
	AssistantRoleUser  = "user"
	AssistantRoleAgent = "assistant"
)

// AssistantMessage is one message, redacted before it gets here.
type AssistantMessage struct {
	// TurnID is the same on a question and its answer.
	TurnID uuid.UUID
	Role   string
	Text   string
	// Parts is what the page shows, as the AI SDK's message parts.
	Parts json.RawMessage
	// Ended is how an answer ended (package agent's words), "" on a question.
	Ended string
	// FollowUp is set on a question that the person did not type: Text is the
	// program's note about this action's end.
	FollowUp  *uuid.UUID
	CreatedAt time.Time
}

// States of an AssistantAction. A waiting one past ExpiresAt has expired.
const (
	ActionWaiting   = "waiting"
	ActionRunning   = "running"
	ActionDone      = "done"
	ActionFailed    = "failed"
	ActionCancelled = "cancelled"
	// ActionWithdrawn: a newer card of the chat, or protection turned on.
	ActionWithdrawn = "withdrawn"
	// ActionOpen is the first state of a request and of a direct step, never of
	// a plan (api-v1 v1.157). What people see of an open request follows the
	// request itself, so one that was answered may still be open here.
	ActionOpen = "open"
)

// Plan tables of an AssistantAction.
const (
	PlanCatalog      = "catalog"
	PlanCatalogWrite = "catalog_write"
	PlanService      = "service"
	PlanEnvSet       = "env_set"
	PlanEdge         = "edge"
	// PlanRequest is a request that the person answers on its page: PlanHash is
	// the request's hash.
	PlanRequest = "request"
	// PlanStep is a step without a plan, a backup or taking a request back.
	PlanStep = "step"
)

// AssistantAction is a change the assistant prepared and only its person can
// confirm (api-v1 v1.124, migration 0077, spec docs/spec-deploy-agent.md).
type AssistantAction struct {
	ID     uuid.UUID
	UserID uuid.UUID
	ChatID uuid.UUID
	Kind   string
	// Level is ordinary, interrupts or highest.
	Level       string
	ProjectID   uuid.UUID
	ProjectName string
	HostID      *uuid.UUID
	HostName    string
	Entry       string
	// Changes is what the card shows, field by field, as JSON.
	Changes json.RawMessage
	// OrgID and OrgName are the organization of a request that has no project
	// of its own. ProjectID is uuid.Nil where there is no project.
	OrgID   *uuid.UUID
	OrgName string
	// RequestType is the type of the request, or of the one that the step takes
	// back, as ClosedRequest names it.
	RequestType string
	// DatabaseID is the database that the step backs up.
	DatabaseID *uuid.UUID
	// Plan is the plan's own sentence.
	Plan string
	// PlanTable and PlanHash name the plan's row. Its key is kept nowhere. Of a
	// step that takes a request back, PlanHash is the request's hash.
	PlanTable      string
	PlanHash       []byte
	IdempotencyKey string
	State          string
	Outcome        string
	Detail         string
	// DeployID is the deploy or rollback that ran, once it has begun.
	DeployID  *uuid.UUID
	CreatedAt time.Time
	ExpiresAt time.Time
	DecidedAt *time.Time
	// FollowedUpAt is when the assistant was told how it ended.
	FollowedUpAt *time.Time
}

// AssistantActionEnd is how a running action goes on. State ActionWaiting puts
// it back: nothing ran, and the person may confirm again.
type AssistantActionEnd struct{ State, Outcome, Detail string }

// AssistantStore is implemented by both stores.
type AssistantStore interface {
	// PutAssistantAction keeps a new action, waiting or open by its PlanTable,
	// and withdraws the chat's older plan or step. It is ErrNotFound when the
	// chat is gone, and ErrConflict while the chat has a request that nobody
	// answered, unless the action is the step that takes that one back.
	PutAssistantAction(ctx context.Context, a AssistantAction) error
	// GetAssistantAction is the person's own action, or ErrNotFound.
	GetAssistantAction(ctx context.Context, userID, id uuid.UUID) (AssistantAction, error)
	// ListAssistantActions is every action of the person's chat, oldest first.
	ListAssistantActions(ctx context.Context, userID, chatID uuid.UUID) ([]AssistantAction, error)
	// CountAssistantActions is how many changes were prepared for the person
	// since a time, in chats that are still there.
	CountAssistantActions(ctx context.Context, userID uuid.UUID, since time.Time) (int, error)
	// OpenAssistantRequest is the chat's request that nobody has answered at at,
	// by the request's own state, or ErrNotFound.
	OpenAssistantRequest(ctx context.Context, userID, chatID uuid.UUID, at time.Time) (AssistantAction, error)
	// SettleAssistantRequest ends the open action of a request that has ended.
	// It is ErrNotFound when the action is not open or gone.
	SettleAssistantRequest(ctx context.Context, id uuid.UUID, end AssistantActionEnd, at time.Time) error
	// ClaimAssistantAction makes the person's waiting plan or open step running.
	// Of several calls one wins; the others, one past ExpiresAt, and a request
	// get ErrConflict.
	ClaimAssistantAction(ctx context.Context, userID, id uuid.UUID, at time.Time) (AssistantAction, error)
	// CancelAssistantAction ends the person's waiting or open action and spends
	// its plan, or ErrConflict when it is neither. The request behind an action
	// is taken back first, with WithdrawRequest.
	CancelAssistantAction(ctx context.Context, userID, id uuid.UUID, at time.Time) error
	// SetAssistantActionDeploy keeps which deploy a running action started.
	SetAssistantActionDeploy(ctx context.Context, id, deployID uuid.UUID) error
	// EndAssistantAction ends a running action. It is ErrNotFound when the
	// action is not running or gone.
	EndAssistantAction(ctx context.Context, id uuid.UUID, end AssistantActionEnd) error
	// FollowUpAssistantAction marks the person's action, which was carried out
	// or failed, as followed up. Of several calls one wins; the others get
	// ErrConflict.
	FollowUpAssistantAction(ctx context.Context, userID, id uuid.UUID, at time.Time) error
	// EmailConfirmed says whether the account's address is proven. It is false
	// for an account that does not exist.
	EmailConfirmed(ctx context.Context, userID uuid.UUID) (bool, error)
	// StartAssistantChat makes the chat, or leaves the one that is there.
	StartAssistantChat(ctx context.Context, userID, chatID uuid.UUID, title string, at time.Time) error
	// ListAssistantChats is the person's chats that hold a message, the last
	// used first, at most limit.
	ListAssistantChats(ctx context.Context, userID uuid.UUID, limit int) ([]AssistantChat, error)
	// GetAssistantChat is the chat and its newest messages, oldest first, at
	// most limit, or ErrNotFound.
	GetAssistantChat(ctx context.Context, userID, chatID uuid.UUID, limit int) (AssistantChat, []AssistantMessage, error)
	// SaveAssistantTurn adds the messages, in order, after taking out those of
	// the turn replaces (uuid.Nil for none). It is ErrNotFound when the person
	// has deleted the chat meanwhile: nothing is kept then.
	SaveAssistantTurn(ctx context.Context, userID, chatID, replaces uuid.UUID, messages []AssistantMessage) error
	// DeleteAssistantChat deletes the chat with its messages, or ErrNotFound.
	DeleteAssistantChat(ctx context.Context, userID, chatID uuid.UUID) error
	// PruneAssistant deletes messages from before messages, the chats left
	// empty that were last used before it, and older stops and usage rows.
	PruneAssistant(ctx context.Context, messages, stops, usage time.Time) error
	// AssistantStops keeps the turns a person stopped.
	AssistantStops() turns.Store
	// AIUsage keeps what the model calls cost.
	AIUsage() usage.Store
}
