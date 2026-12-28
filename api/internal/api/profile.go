package api

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/profile"
	"github.com/more-than-code/product-kit/server/ratelimit"
)

// A person's own profile (api-v1 v1.123, docs/spec-profile-page.md): the name
// and picture others see, and what the person did themselves. Console
// sessions only. The kit checks the name and the picture.

// profileRule limits a person's saved changes, so that the routes cannot fill
// the database.
var profileRule = ratelimit.Rule{Kind: "profile", Window: time.Hour, Limit: 20}

func (s *Server) profileChangeAllowed(w http.ResponseWriter, r *http.Request, p principal) bool {
	ok, wait := s.profileLimits.allow(r.Context(), s.now, profileRule, p.User.ID.String())
	if !ok {
		writeRetryLimited(w, wait)
	}
	return ok
}

// handleProfilePut is PUT /v1/me/profile.
func (s *Server) handleProfilePut(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok || !requireConsole(w, p) {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	name, err := profile.Name(body.Name)
	if err != nil {
		writeCode(w, "invalid_name", "")
		return
	}
	if !s.profileChangeAllowed(w, r, p) {
		return
	}
	user, err := s.Store.SetUserName(r.Context(), p.User.ID, name, s.now())
	if err != nil {
		s.fail(w, err)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{Action: audit.ActionProfileName})
	writeOK(w, http.StatusOK, user)
}

// handleAvatarPut is PUT /v1/me/avatar. The body is the picture. Its type is
// read from its bytes, so the request's Content-Type says nothing here.
func (s *Server) handleAvatarPut(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok || !requireConsole(w, p) {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	// One byte over the limit is enough to know.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, profile.MaxPictureBytes))
	var tooLarge *http.MaxBytesError
	if err != nil && !errors.As(err, &tooLarge) {
		writeCode(w, "bad_request", "")
		return
	}
	picture, checked := profile.CheckPicture(body)
	switch {
	case tooLarge != nil, errors.Is(checked, profile.ErrPictureTooLarge):
		writeCode(w, "picture_too_large", "")
		return
	case checked != nil:
		writeCode(w, "invalid_picture", "")
		return
	}
	if !s.profileChangeAllowed(w, r, p) {
		return
	}
	sum := sha256.Sum256(picture.Data)
	a := store.Avatar{ContentType: picture.ContentType, Data: picture.Data, Version: hex.EncodeToString(sum[:8])}
	if err := s.Store.PutAvatar(r.Context(), p.User.ID, a, s.now()); err != nil {
		s.fail(w, err)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{Action: audit.ActionProfilePicture, Detail: map[string]any{"bytes": len(a.Data)}})
	writeOK(w, http.StatusOK, map[string]string{"avatar_url": store.AvatarPath(p.User.ID, a.Version)})
}

// handleAvatarDelete is DELETE /v1/me/avatar.
func (s *Server) handleAvatarDelete(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok || !requireConsole(w, p) {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	if !s.profileChangeAllowed(w, r, p) {
		return
	}
	if err := s.Store.DeleteAvatar(r.Context(), p.User.ID, s.now()); err != nil {
		s.fail(w, err)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{Action: audit.ActionProfilePictureRemove})
	w.WriteHeader(http.StatusNoContent)
}

// handleAvatarGet is GET /v1/users/{id}/avatar. An id that is no account, a
// disabled account and one without an uploaded picture get the same answer.
func (s *Server) handleAvatarGet(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok || !requireConsole(w, p) {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, store.ErrNotFound)
		return
	}
	a, err := s.Store.GetAvatar(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	// Only the address with this picture's own version may be kept for good.
	cache := "private, no-cache"
	if r.URL.Query().Get("v") == a.Version {
		cache = "private, max-age=31536000, immutable"
	}
	h := w.Header()
	h.Set("Content-Type", a.ContentType)
	h.Set("Content-Length", strconv.Itoa(len(a.Data)))
	h.Set("Content-Disposition", "attachment")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", cache)
	_, _ = w.Write(a.Data)
}

type ownActivityDay struct {
	Day    string             `json:"day"`
	Events []ownActivityEvent `json:"events"`
}

type ownActivityEvent struct {
	Kind  string   `json:"kind"`
	Count int      `json:"count"`
	Via   []string `json:"via"`
	// Project is left out for an action outside a project and for a project
	// the person can no longer open.
	Project *ownActivityProject `json:"project,omitempty"`
}

type ownActivityProject struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// foldOwnDays turns the counts, which come newest day first, into kinds per
// project. open are the projects the person can open now.
func foldOwnDays(rows []store.OwnAction, open []store.Project) []ownActivityDay {
	names := map[uuid.UUID]string{}
	for _, p := range open {
		names[p.ID] = p.Name
	}
	out := []ownActivityDay{}
	for _, r := range rows {
		kind := activityKind(r.Action)
		if kind == kindLeftOut {
			continue
		}
		event := ownActivityEvent{Kind: kind}
		if r.ProjectID != nil {
			if name, ok := names[*r.ProjectID]; ok {
				event.Project = &ownActivityProject{ID: *r.ProjectID, Name: name}
			}
		}
		day := r.Day.Format(time.DateOnly)
		if len(out) == 0 || out[len(out)-1].Day != day {
			out = append(out, ownActivityDay{Day: day})
		}
		events := &out[len(out)-1].Events
		i := slices.IndexFunc(*events, func(e ownActivityEvent) bool {
			return e.Kind == kind && (e.Project == nil) == (event.Project == nil) && (e.Project == nil || e.Project.ID == event.Project.ID)
		})
		if i < 0 {
			*events = append(*events, event)
			i = len(*events) - 1
		}
		e := &(*events)[i]
		e.Count += r.Count
		if !slices.Contains(e.Via, r.Via) {
			e.Via = append(e.Via, r.Via)
			slices.Sort(e.Via)
		}
	}
	// The kinds in one order whatever the ids are: by project name, those
	// without one last.
	for _, d := range out {
		slices.SortStableFunc(d.Events, func(a, b ownActivityEvent) int {
			switch {
			case a.Project == nil && b.Project == nil:
				return 0
			case a.Project == nil:
				return 1
			case b.Project == nil:
				return -1
			}
			return strings.Compare(a.Project.Name, b.Project.Name)
		})
	}
	return out
}

// handleOwnActivity is GET /v1/me/activity. It takes no id, so nobody else's
// activity has an address, and it writes no audit row.
func (s *Server) handleOwnActivity(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok || !requireConsole(w, p) {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	since := s.now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 1-activityDays)
	rows, err := s.Store.OwnActions(r.Context(), p.User.ID, since)
	if err != nil {
		s.fail(w, err)
		return
	}
	// Read now, not when the action happened: someone who left a project does
	// not learn its new name here.
	open, err := s.Store.ListAllProjects(r.Context(), p.User.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeOK(w, http.StatusOK, map[string]any{"days": foldOwnDays(rows, open)})
}
