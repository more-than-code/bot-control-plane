package api

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/owner"
)

// The Users page (api-v1 v1.98, docs/spec-users-page.md): who has an account,
// for the one account that owns this server.

// serverOwner is the kit's owner check over the store, read on every call.
func (s *Server) serverOwner() owner.Lookup {
	return func(ctx context.Context, accountID string) (bool, error) {
		id, err := uuid.Parse(accountID)
		if err != nil {
			return false, err
		}
		return s.Store.IsServerOwner(ctx, id)
	}
}

// requireServerOwner answers anyone but the owner as an address that does not
// exist, then refuses a session that is not the console's.
func (s *Server) requireServerOwner(w http.ResponseWriter, r *http.Request, p principal) bool {
	if err := s.serverOwner().Check(r.Context(), p.User.ID.String()); err != nil {
		if _, _, refused := owner.Status(err); refused {
			s.handleNotFound(w, r)
			return false
		}
		s.fail(w, err)
		return false
	}
	return requireConsole(w, p)
}

type listedUser struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	Email      string     `json:"email"`
	JoinedAt   time.Time  `json:"joined_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	Owner      bool       `json:"owner"`
	You        bool       `json:"you"`
	Verified   bool       `json:"verified"`
	Blocked    bool       `json:"blocked"`
	// Progress is api-v1 v1.113.
	Progress userProgress `json:"progress"`
}

func viewListedUser(u store.ListedUser, viewer uuid.UUID) listedUser {
	return listedUser{
		ID: u.ID, Name: u.Name, Email: u.Email, JoinedAt: u.JoinedAt.UTC(), LastUsedAt: utcPtr(u.LastUsedAt),
		Owner: u.Owner, You: u.ID == viewer, Verified: u.Verified, Blocked: u.Blocked, Progress: viewProgress(u),
	}
}

// handleUserList is GET /v1/users. Anyone but the owner gets the answer of an
// address that does not exist, before anything is read.
func (s *Server) handleUserList(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	if !s.requireServerOwner(w, r, p) {
		return
	}
	users, total, err := s.Store.ListUsers(r.Context(), s.now(), s.now().Add(-activityProblemWindow), owner.ListMax)
	if err != nil {
		s.fail(w, err)
		return
	}
	// That the owner looked, never at whom.
	s.logger().Info("users listed", "found", len(users))
	view := make([]listedUser, 0, len(users))
	for _, u := range users {
		view = append(view, viewListedUser(u, p.User.ID))
	}
	writeOK(w, http.StatusOK, map[string]any{"users": view, "total": total})
}
