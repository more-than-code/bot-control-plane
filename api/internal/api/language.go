package api

import (
	"net/http"
	"slices"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// languageView is the language of the emails to a person (api-v1 v1.106),
// null while the console has not saved one.
func languageView(language string) any {
	if language == "" {
		return nil
	}
	return language
}

// handleLanguagePut is PUT /v1/me/language: the console saves the language
// it shows. Console session only, not audited, like the bell's read marks.
func (s *Server) handleLanguagePut(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok || !requireConsole(w, p) {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	var body struct {
		Language string `json:"language"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if !slices.Contains(store.Languages, body.Language) {
		writeCode(w, "bad_request", "unknown language")
		return
	}
	if err := s.Store.SetUserLanguage(r.Context(), p.User.ID, body.Language); err != nil {
		s.fail(w, err)
		return
	}
	writeOK(w, http.StatusOK, map[string]any{"language": body.Language})
}
