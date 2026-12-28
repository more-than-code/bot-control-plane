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
)

// Plan tables of an AssistantAction.
const (
	PlanCatalog      = "catalog"
	PlanCatalogWrite = "catalog_write"
	PlanService      = "service"
	PlanEnvSet       = "env_set"
	PlanEdge         = "edge"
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
	// Plan is the plan's own sentence.
	Plan string
	// PlanTable and PlanHash name the plan's row. Its key is kept nowhere.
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
	// PutAssistantAction keeps a new waiting action and withdraws the chat's
	// older one with its plan. It is ErrNotFound when the chat is gone.
	PutAssistantAction(ctx context.Context, a AssistantAction) error
	// GetAssistantAction is the person's own action, or ErrNotFound.
	GetAssistantAction(ctx context.Context, userID, id uuid.UUID) (AssistantAction, error)
	// ListAssistantActions is every action of the person's chat, oldest first.
	ListAssistantActions(ctx context.Context, userID, chatID uuid.UUID) ([]AssistantAction, error)
	// CountAssistantActions is how many changes were prepared for the person
	// since a time, in chats that are still there.
	CountAssistantActions(ctx context.Context, userID uuid.UUID, since time.Time) (int, error)
	// ClaimAssistantAction makes the person's waiting action running. Of several
	// calls one wins; the others, and one past ExpiresAt, get ErrConflict.
	ClaimAssistantAction(ctx context.Context, userID, id uuid.UUID, at time.Time) (AssistantAction, error)
	// CancelAssistantAction ends the person's waiting action and spends its
	// plan, or ErrConflict when it is not waiting.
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
