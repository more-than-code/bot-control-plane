package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/feedback"
	"github.com/more-than-code/product-kit/server/oauth/connect"
)

// The owner's connection of this server to Defect Drainer (api-v1 v1.115,
// docs/spec-support-agent.md). Its token never leaves the server and is sealed
// in the database. Connecting and disconnecting each take a fresh passkey
// answer (POST /v1/me/passkey-prompt, connect_feedback or
// disconnect_feedback).

const (
	purposeFeedbackConnect    = "feedback connect"
	purposeFeedbackDisconnect = "feedback disconnect"
	msgFeedbackStepUp         = "confirm with your passkey"
)

// feedbackOwner is the server's owner in the console; anyone else gets 404.
func (s *Server) feedbackOwner(w http.ResponseWriter, r *http.Request) (principal, bool) {
	p, ok := s.require(w, r)
	return p, ok && s.requireServerOwner(w, r, p)
}

// feedbackOn answers a server without BOT_FEEDBACK_URL.
func (s *Server) feedbackOn(w http.ResponseWriter) bool {
	if s.Feedback == nil {
		s.failReport(w, feedback.ErrUnavailable)
		return false
	}
	return true
}

// handleFeedbackConnection is GET /v1/feedback-connection.
func (s *Server) handleFeedbackConnection(w http.ResponseWriter, r *http.Request) {
	p, ok := s.feedbackOwner(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	if s.Feedback == nil {
		writeOK(w, http.StatusOK, map[string]any{"status": "off"})
		return
	}
	info, err := s.Feedback.connection.Status(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	out := map[string]any{"status": info.Status}
	if info.Status != connect.Disconnected {
		out["connected_at"] = info.ConnectedAt
		out["project_name"] = info.Fields["project_name"]
	}
	writeOK(w, http.StatusOK, out)
}

// handleFeedbackConnect is POST /v1/feedback-connection/connect: the address
// at Defect Drainer to send the owner's browser to.
func (s *Server) handleFeedbackConnect(w http.ResponseWriter, r *http.Request) {
	p, ok := s.feedbackOwner(w, r)
	if !ok || !s.feedbackOn(w) {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	credential, ok := credentialBody(w, r)
	if !ok || !s.finishPrompt(w, r, p, purposeFeedbackConnect, credential, msgFeedbackStepUp) {
		return
	}
	to, err := s.Feedback.connection.Start(r.Context(), p.Session.ID.String())
	if errors.Is(err, connect.ErrService) {
		writeCode(w, "bad_gateway", "Defect Drainer did not answer")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	writeOK(w, http.StatusOK, map[string]any{"url": to})
}

// handleFeedbackCallback is GET /v1/feedback-connection/callback, where Defect
// Drainer sends the browser back. It always answers with the page, so that the
// code does not stay in the address bar.
func (s *Server) handleFeedbackCallback(w http.ResponseWriter, r *http.Request) {
	p, ok := s.feedbackOwner(w, r)
	if !ok || !s.feedbackOn(w) {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	result := "connected"
	_, err := s.Feedback.connection.Callback(r.Context(), p.Session.ID.String(), r.URL.Query())
	switch {
	case err == nil:
		s.auditOK(context.WithoutCancel(r.Context()), p, store.AuditRow{Action: audit.ActionFeedbackConnect})
	case errors.Is(err, connect.ErrDenied):
		result = "denied"
	case errors.Is(err, connect.ErrState):
		result = "expired"
	default:
		result = "failed"
		s.logger().Warn("the feedback connection was not made", "service", errors.Is(err, connect.ErrService))
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, strings.TrimRight(s.ConsoleOrigin, "/")+feedbackPage+"?result="+result, http.StatusSeeOther)
}

// handleFeedbackDisconnect is DELETE /v1/feedback-connection. revoked false
// means that Defect Drainer did not confirm: the token can be removed there.
func (s *Server) handleFeedbackDisconnect(w http.ResponseWriter, r *http.Request) {
	p, ok := s.feedbackOwner(w, r)
	if !ok || !s.feedbackOn(w) {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	credential, ok := credentialBody(w, r)
	if !ok || !s.finishPrompt(w, r, p, purposeFeedbackDisconnect, credential, msgFeedbackStepUp) {
		return
	}
	revoked, err := s.Feedback.connection.Disconnect(r.Context())
	if errors.Is(err, connect.ErrNotConnected) {
		writeCode(w, "conflict", "not connected")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	s.auditOK(context.WithoutCancel(r.Context()), p, store.AuditRow{Action: audit.ActionFeedbackDisconnect, Detail: map[string]any{"revoked": revoked}})
	writeOK(w, http.StatusOK, map[string]any{"revoked": revoked})
}
