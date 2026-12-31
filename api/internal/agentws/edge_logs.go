package agentws

import (
	"context"
	"encoding/json"

	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// EdgeLogOutdated is the agent's refusal of a log written before its lines
// left the visitor out (agent-protocol v1.43).
const EdgeLogOutdated = "log_outdated"

// edgeLogsTimeoutSec is the edge_logs task budget: one read of a log.
const edgeLogsTimeoutSec = 30

// EdgeLogs is the answer of edge_logs, oldest line first. Lines is never nil.
type EdgeLogs struct {
	Lines     []string `json:"lines"`
	Truncated bool     `json:"truncated"`
}

// EdgeLogs asks a live host for the last lines of its edge's log
// (agent-protocol v1.43). The caller checks that the host's agent has the task.
func (h *Hub) EdgeLogs(ctx context.Context, host store.Host, lines int) (EdgeLogs, error) {
	res, err := h.live(ctx, host, "edge_logs", nil, map[string]any{"lines": lines}, edgeLogsTimeoutSec)
	if err != nil {
		return EdgeLogs{}, err
	}
	var out EdgeLogs
	if json.Unmarshal(res.Payload, &out) != nil || out.Lines == nil {
		return EdgeLogs{}, &CallError{Code: "error", Msg: "the host sent an unexpected answer"}
	}
	return out, nil
}
