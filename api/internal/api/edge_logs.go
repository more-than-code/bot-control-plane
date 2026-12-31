package api

import (
	"errors"
	"net/http"

	"github.com/more-than-code/bot-control-plane/api/internal/agentws"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
)

// The edge's log (api-v1 v1.150, docs/spec-builtin-services.md section 5). It
// names the sites of every project on the host, so only the organization's
// owners and admins read it, in the console. Nothing is stored.

const (
	edgeLogsDefault = 200
	// edgeLogsMax is the most lines agent-protocol v1.43 allows in one task.
	edgeLogsMax = 1000
)

const (
	msgEdgeLogsOld      = "this host's agent cannot show the web server's log; upgrade bot-agent"
	msgEdgeLogsOutdated = "the web server still runs with its log from before the agent's upgrade; it is started again with the next change to its settings, and its log shows from then on"
	msgEdgeLogsFailed   = "the host could not read the web server's log"
)

type edgeLogsView struct {
	Container string `json:"container"`
	agentws.EdgeLogs
}

// handleEdgeLogs is POST /v1/hosts/{id}/edge/logs.
func (s *Server) handleEdgeLogs(w http.ResponseWriter, r *http.Request) {
	p, host, ok := s.fetchHost(w, r)
	if !ok {
		return
	}
	if _, ok := s.gateHost(w, r, p, host, authz.CapHostAdmin, nil, nil, audit.ActionEdgeLogs); !ok {
		return
	}
	var body struct {
		Lines *int `json:"lines"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	lines := edgeLogsDefault
	if body.Lines != nil {
		lines = *body.Lines
	}
	switch {
	case lines < 1 || lines > edgeLogsMax:
		writeCode(w, "bad_request", "invalid lines")
		return
	case host.RevokedAt != nil:
		writeCode(w, "conflict", "the host is revoked")
		return
	case host.Programs == nil || !host.Programs.EdgeLogs:
		write(w, http.StatusConflict, "unsupported_agent", msgEdgeLogsOld, nil)
		return
	case s.Hub == nil:
		writeCode(w, "unavailable", "host unavailable")
		return
	}
	logs, err := s.Hub.EdgeLogs(r.Context(), host, lines)
	if err != nil {
		writeEdgeLogsError(w, err)
		return
	}
	writeOK(w, http.StatusOK, edgeLogsView{Container: edgeContainer, EdgeLogs: logs})
}

// writeEdgeLogsError answers a failed edge_logs with a sentence of the API's
// own, never the agent's text.
func writeEdgeLogsError(w http.ResponseWriter, err error) {
	var ce *agentws.CallError
	if !errors.As(err, &ce) {
		writeCode(w, "error", "internal error")
		return
	}
	known, ok := edgeAgentErrors[ce.Agent]
	switch {
	case ce.Agent == agentws.EdgeLogOutdated:
		writeCode(w, "conflict", msgEdgeLogsOutdated)
	case ok:
		writeCode(w, ce.Code, known)
	case ce.Code == "unavailable" || ce.Code == "timeout":
		writeCode(w, ce.Code, ce.Msg)
	default:
		writeCode(w, "error", msgEdgeLogsFailed)
	}
}
