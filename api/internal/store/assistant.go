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
	Ended     string
	CreatedAt time.Time
}

// AssistantStore is implemented by both stores.
type AssistantStore interface {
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
