package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

const (
	msgWithdrawAgent    = "only the person's AI agent takes a link back; the person declines it on its page"
	msgWithdrawAnswered = "the person already answered this request, so there is nothing to take back"
)

// withdrawView is the answer of a withdrawal, and the payload of the conflict
// for a request that was answered: type names what the request was.
type withdrawView struct {
	Type  string `json:"type"`
	State string `json:"state"`
}

// handleRequestWithdraw is POST /v1/requests/{request_id}/withdraw (api-v1
// v1.148): an agent closes a request of its own person that nobody answered
// yet, whatever its type. The id is the whole one-time id of the link, and
// only the person who owns the request has a use for it. Closing a proposal
// gives nothing away, so the person's roles are not checked again.
func (s *Server) handleRequestWithdraw(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	if !p.agent() {
		writeCode(w, "forbidden", msgWithdrawAgent)
		return
	}
	hash, ok := requestHash(r.PathValue("request_id"), false)
	if !ok {
		writeCode(w, "not_found", "not found")
		return
	}
	// The approval of a setup or a removal runs in several steps while its
	// row still says pending. A hash is of one type, so taking both guards
	// never holds up another request.
	if !s.setupRuns.begin(hash) {
		writeCode(w, "conflict", msgSetupRunning)
		return
	}
	defer s.setupRuns.end(hash)
	if !s.removalRuns.begin(hash) {
		writeCode(w, "conflict", msgRemovalRunning)
		return
	}
	defer s.removalRuns.end(hash)

	out, err := s.withdrawRequest(r.Context(), p, hash)
	switch {
	case errors.Is(err, store.ErrRequestUsed):
		if out.Type == store.RequestTypeHostCommand {
			out.State = stateForAgent(store.OwnCommand{State: out.State}, s.now())
		}
		write(w, statusFor("conflict"), "conflict", msgWithdrawAnswered, withdrawView{Type: out.Type, State: out.State})
	case errors.Is(err, store.ErrNotFound):
		writeCode(w, "not_found", "not found")
	case err != nil:
		s.fail(w, err)
	default:
		writeOK(w, http.StatusOK, withdrawView{Type: out.Type, State: out.State})
	}
}

// withdrawRequest takes back p's request and records it when that changed it.
func (s *Server) withdrawRequest(ctx context.Context, p principal, hash []byte) (store.ClosedRequest, error) {
	out, err := s.Store.WithdrawRequest(ctx, hash, p.User.ID, s.now())
	if err == nil && out.Withdrawn {
		s.auditOK(context.WithoutCancel(ctx), p, store.AuditRow{
			OrgID: out.OrgID, ProjectID: out.ProjectID, HostID: out.HostID,
			Action: audit.ActionRequestWithdraw,
			Detail: map[string]any{"type": out.Type, "request": auditRequestRef(hash)},
		})
	}
	return out, err
}
