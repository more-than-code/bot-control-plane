package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/more-than-code/product-kit/server/visitorchat"
)

// What visitors ask (api-v1 v1.133, migration 0082, spec
// docs/spec-visitor-questions.md). A day is its midnight in UTC.

// VisitorChat is one ended chat of a visitor.
type VisitorChat struct {
	ID       string
	Chat     string
	Language string
	Day      time.Time
	Turns    []visitorchat.KeptTurn
	// Dropped is how many chats the demo server lost since the one before.
	Dropped int
}

// Size is the bytes of text in the chat.
func (c VisitorChat) Size() int {
	n := 0
	for _, t := range c.Turns {
		n += len(t.Question) + len(t.Answer)
	}
	return n
}

// VisitorLimits bound what is kept.
type VisitorLimits struct{ PerDay, Chats, Bytes int }

// VisitorSearch is what the owner looks for. Zero fields do not narrow it.
type VisitorSearch struct {
	Chat string
	Day  *time.Time
	// Words must each stand somewhere in the chat, whatever their case.
	Words []string
	After *Cursor
	Limit int
}

// VisitorCount is how many chats and questions one chat had.
type VisitorCount struct {
	Chat             string
	Chats, Questions int
	Dropped          int
}

// VisitorSummary is one week's row. Week is the first day it covers.
type VisitorSummary struct {
	Week      time.Time
	StartedAt time.Time
	// Result is nil when the summary was not made.
	Result   json.RawMessage
	MailedAt *time.Time
}

// VisitorChatStore is implemented by both stores.
type VisitorChatStore interface {
	// VisitorKeyMade is when the demo server's key was made, or nil without one.
	VisitorKeyMade(ctx context.Context) (*time.Time, error)
	// SetVisitorKey stores a new key's hash over the one before.
	SetVisitorKey(ctx context.Context, hash []byte, at time.Time) error
	// RemoveVisitorKey says whether there was a key.
	RemoveVisitorKey(ctx context.Context) (bool, error)
	// VisitorKeyIs says whether hash is the current key's.
	VisitorKeyIs(ctx context.Context, hash []byte) (bool, error)
	// SaveVisitorChat stores a chat once by its id. ErrNotFound: hash is not the
	// current key's. ErrConflict: a limit is reached.
	SaveVisitorChat(ctx context.Context, hash []byte, c VisitorChat, lim VisitorLimits) error
	// VisitorChatTotals is how many chats are kept, and the day of the last.
	VisitorChatTotals(ctx context.Context) (int, *time.Time, error)
	// SearchVisitorChats is newest day first, then by id.
	SearchVisitorChats(ctx context.Context, q VisitorSearch) ([]VisitorChat, error)
	// DeleteVisitorChat is ErrNotFound for a chat that is not there.
	DeleteVisitorChat(ctx context.Context, id string) error
	// DeleteVisitorChats deletes every chat and every summary.
	DeleteVisitorChats(ctx context.Context) error
	// CountVisitorChats counts by chat, from and to included.
	CountVisitorChats(ctx context.Context, from, to time.Time) ([]VisitorCount, error)
	// VisitorChatsBetween reads chats in the order of their random ids until
	// maxBytes of text, so a part of them is an even sample.
	VisitorChatsBetween(ctx context.Context, from, to time.Time, maxBytes int) ([]VisitorChat, error)
	// ClaimVisitorSummary writes the week's row and says whether this call did.
	ClaimVisitorSummary(ctx context.Context, week, at time.Time) (bool, error)
	// ReleaseVisitorSummary takes a claim back, for another try.
	ReleaseVisitorSummary(ctx context.Context, week time.Time) error
	// FinishVisitorSummary is ErrNotFound when the row was deleted meanwhile.
	FinishVisitorSummary(ctx context.Context, week time.Time, result json.RawMessage) error
	// MailVisitorSummary marks the week as mailed at at and says whether this
	// call did. A nil at takes the mark back.
	MailVisitorSummary(ctx context.Context, week time.Time, at *time.Time) (bool, error)
	// ListVisitorSummaries is newest first, at most limit.
	ListVisitorSummaries(ctx context.Context, limit int) ([]VisitorSummary, error)
	// PruneVisitorChats deletes chats up to the day chats, and summaries up to
	// the day summaries, both included.
	PruneVisitorChats(ctx context.Context, chats, summaries time.Time) error
}
