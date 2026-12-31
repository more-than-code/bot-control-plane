package agentws

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/ingest"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// The age limit of logs (agent-protocol v1.44, api-v1 v1.153).

// A host sends one log_limit frame for each project and for its web server on
// every connection. More than the burst wait for the next check.
const (
	limitBurst  = 128
	limitPerSec = 1
)

// LogLimits is config.log_limits. Projects is never nil; Edge is null while no
// project with an address on the host has a limit.
type LogLimits struct {
	Projects []ProjectLogLimit `json:"projects"`
	Edge     *store.LogLimit   `json:"edge"`
}

// ProjectLogLimit is one project's limit, by its slug.
type ProjectLogLimit struct {
	Project string `json:"project"`
	store.LogLimit
}

// wire is what the agent reads, to tell whether it changed; nil for nil.
func (l *LogLimits) wire() []byte {
	if l == nil {
		return nil
	}
	raw, _ := json.Marshal(l) // strings and integers only
	return raw
}

// LogLimitHooks are the API's part: Limits works out what a host keeps, and
// Checked takes the last check a host reported for the project slug, or for its
// web server when slug is "".
type LogLimitHooks struct {
	Limits  func(ctx context.Context, host store.Host) (LogLimits, error)
	Checked func(ctx context.Context, hostID uuid.UUID, slug string, check store.LogCheck)
}

// SetLogLimitHooks sets both.
func (h *Hub) SetLogLimitHooks(hooks LogLimitHooks) {
	h.mu.Lock()
	h.logLimits = hooks
	h.mu.Unlock()
}

func (h *Hub) logLimitHooks() LogLimitHooks {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.logLimits
}

func (h *Hub) hostLogLimits(ctx context.Context, host store.Host) (*LogLimits, error) {
	limits := h.logLimitHooks().Limits
	if limits == nil {
		return nil, nil
	}
	out, err := limits(ctx, host)
	return &out, err
}

// PushLogLimits sends a connected host its config when its limits on logs are
// no longer those it has.
func (h *Hub) PushLogLimits(ctx context.Context, hostID uuid.UUID) {
	h.pushConfig(ctx, hostID, true)
}

// onLogLimit takes a log_limit frame. A malformed one, and one over the
// throttle, is dropped with one log line; the socket stays up. There is no ack.
func (h *Hub) onLogLimit(ac *agentConn, f frame) {
	now := h.now()
	if !ac.allowLimit(now) {
		h.log.Info("ignored agent frame", "type", f.Type)
		return
	}
	slug, check, err := ingest.ParseLogCheck(f.Raw)
	if err != nil {
		h.log.Info("ignored agent frame", "type", f.Type)
		return
	}
	if check.At.After(now) {
		check.At = &now
	}
	if checked := h.logLimitHooks().Checked; checked != nil {
		checked(ac.parent, ac.hostID, slug, check)
	}
}

// allowLimit is a token bucket like allowMetrics.
func (ac *agentConn) allowLimit(now time.Time) bool {
	if ac.limitAt.IsZero() {
		ac.limitTokens = limitBurst
	} else if elapsed := now.Sub(ac.limitAt); elapsed > 0 {
		ac.limitTokens = min(limitBurst, ac.limitTokens+elapsed.Seconds()*limitPerSec)
	}
	ac.limitAt = now
	if ac.limitTokens < 1 {
		return false
	}
	ac.limitTokens--
	return true
}
