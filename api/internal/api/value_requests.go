package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Value requests (api-v1 v1.28): an agent asks for an env value, and the
// user who asked fills it on the console page /fill/<id>. No route here
// returns a value, and no audit row or log line holds one or the reason.

// valueRequestView is the ValueRequest object (item 1).
type valueRequestView struct {
	RequestID string    `json:"request_id"`
	ProjectID uuid.UUID `json:"project_id"`
	Set       string    `json:"set"`
	Key       string    `json:"key"`
	State     string    `json:"state"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
	// Generate is the kind the fill page opens on (api-v1 v1.78), null
	// when the request did not ask for a generated value.
	Generate *catalog.Generate `json:"generate"`
	// Plain asks for a value saved as readable text (api-v1 v1.128). With
	// Entry, that entry's own env gets it and Set is "".
	Plain bool   `json:"plain"`
	Entry string `json:"entry,omitempty"`
}

func viewValueRequest(id string, req store.ValueRequest, at time.Time) valueRequestView {
	return valueRequestView{
		RequestID: id,
		ProjectID: req.ProjectID,
		Set:       req.Set,
		Key:       req.Key,
		State:     req.StateAt(at),
		ExpiresAt: req.ExpiresAt.UTC(),
		CreatedAt: req.CreatedAt.UTC(),
		Generate:  req.Generate,
		Plain:     req.Plain,
		Entry:     req.Entry,
	}
}

func keyHasValueMsg(key string) string {
	return fmt.Sprintf("%s already has a value; edit it in the console", key)
}

// The refusals of a plain request (api-v1 v1.128). None holds the value.
const (
	msgPlainGenerate = "a generated value is secret; leave out plain or generate"
	msgPlainProgram  = "edit the program's environment in the console"
	msgSecretValue   = "this looks like a secret, so it was not saved as plain; decline and ask the agent for a secret link"
	msgEntryChanged  = "the entry changed; save again"
)

func keyIsSecretMsg(key string) string {
	return fmt.Sprintf("%s is a secret; ask for it without plain", key)
}

// valueRequestAudit is the detail that names a request in every audit row:
// its place and key, never the value or the reason.
func valueRequestAudit(req store.ValueRequest, hash []byte) map[string]any {
	detail := map[string]any{"key": req.Key, "request": auditRequestRef(hash)}
	if req.EntryID != uuid.Nil {
		detail["entry"] = req.Entry
	} else {
		detail["set"] = req.Set
	}
	if req.Plain {
		detail["plain"] = true
	}
	return detail
}

// handleValueRequestCreate is item 2. It decides in its handler (v1.12.1
// item 3): a delegated session may call it, and it writes no env value.
func (s *Server) handleValueRequestCreate(w http.ResponseWriter, r *http.Request) {
	p, id, ok := s.catalogProject(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapMembers); err != nil {
		s.writeAuth(w, err)
		return
	}
	name, ok := envSetName(w, r)
	if !ok {
		return
	}
	var body valueRequestBody
	if !decodeJSON(w, r, &body) {
		return
	}
	set, err := s.Store.GetEnvSet(r.Context(), id, name)
	if errors.Is(err, store.ErrNotFound) {
		writeCode(w, "not_found", fmt.Sprintf("no env set %s", name))
		return
	}
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	if !envKeyOK(w, body.Key) {
		return
	}
	if body.Plain && !plainAskOK(w, body) {
		return
	}
	s.createValueRequest(w, r, p, id, store.ValueRequest{Set: set.Name}, set.Keys, body)
}

// plainAskOK is the part of a plain request that does not depend on where
// the value goes (api-v1 v1.128 rules 1 and 3).
func plainAskOK(w http.ResponseWriter, body valueRequestBody) bool {
	if body.Generate != nil {
		writeCode(w, "bad_request", msgPlainGenerate)
		return false
	}
	if catalog.LooksSecretNotPath(body.Key) {
		writeCode(w, "bad_request", fmt.Sprintf("%s looks like a secret; ask for it without plain", body.Key))
		return false
	}
	return true
}

type valueRequestBody struct {
	Key    string  `json:"key"`
	Reason *string `json:"reason"`
	// Generate asks the fill page to open on Generate (api-v1 v1.78).
	// {} is the default kind hex.
	Generate *catalog.Generate `json:"generate"`
	// Plain asks for a value that is not a secret (api-v1 v1.128).
	Plain bool `json:"plain"`
}

// defaultRequestKind is the kind of "generate": {} (api-v1 v1.78): 64 hex
// characters, which webhook and signing-secret consumers accept.
const defaultRequestKind = catalog.GenHex

// handleEntryValueRequestCreate is api-v1 v1.33 item 6: a value request for
// a key of the entry's private set "@<entry>". The key must be one the
// entry's secret_env takes from that set. A plain request (v1.128) is for the
// entry's own env instead.
func (s *Server) handleEntryValueRequestCreate(w http.ResponseWriter, r *http.Request) {
	p, id, ok := s.catalogProject(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapMembers); err != nil {
		s.writeAuth(w, err)
		return
	}
	entry, err := s.catalogByName(r, id, r.PathValue("name"))
	if err != nil {
		s.fail(w, err)
		return
	}
	var body valueRequestBody
	if !decodeJSON(w, r, &body) {
		return
	}
	if !envKeyOK(w, body.Key) {
		return
	}
	if body.Plain {
		if !plainAskOK(w, body) {
			return
		}
		if entry.Kind != "image" {
			writeCode(w, "bad_request", msgPlainProgram)
			return
		}
		if _, ok := s.entryWithEnv(w, entry, body.Key, ""); !ok {
			return
		}
		s.createValueRequest(w, r, p, id, store.ValueRequest{EntryID: entry.ID, Entry: entry.Name}, nil, body)
		return
	}
	set, err := s.Store.GetEnvSet(r.Context(), id, catalog.PrivateSet(entry.Name))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.writeErr(w, err, false)
		return
	}
	found := false
	for _, k := range set.Keys {
		found = found || k.Key == body.Key
	}
	if !found {
		writeCode(w, "not_found", fmt.Sprintf(`entry %s has no private key %s; add it to secret_env as {"fill": true} first`, entry.Name, body.Key))
		return
	}
	s.createValueRequest(w, r, p, id, store.ValueRequest{Set: set.Name}, set.Keys, body)
}

// entryWithEnv is the image of entry with one plain env value set, under the
// rules of an entry edit. A key that is one of the entry's secrets is
// refused (api-v1 v1.128 rule 2).
func (s *Server) entryWithEnv(w http.ResponseWriter, entry store.CatalogEntry, key, value string) (catalog.Image, bool) {
	img, err := catalog.ParseStored(entry.ImageRaw)
	if err != nil {
		s.fail(w, err)
		return catalog.Image{}, false
	}
	if _, secret := img.SecretEnv[key]; secret {
		writeCode(w, "conflict", keyIsSecretMsg(key))
		return catalog.Image{}, false
	}
	img, err = catalog.WithEnv(img, key, value)
	if err != nil {
		s.writeField(w, err)
		return catalog.Image{}, false
	}
	return img, true
}

// createValueRequest is v1.28 item 2 after the place is found: the reason
// rule, the key state, the open limit, and the stored request. req names the
// place, keys are the keys of its set.
func (s *Server) createValueRequest(w http.ResponseWriter, r *http.Request, p principal, id uuid.UUID, req store.ValueRequest, keys []store.EnvKey, body valueRequestBody) {
	reason := ""
	if body.Reason != nil {
		reason = *body.Reason
	}
	if !reasonOK(reason) {
		writeCode(w, "bad_request", msgReason)
		return
	}
	if gen := body.Generate; gen != nil {
		if gen.Kind == "" && gen.Length == nil {
			gen.Kind = defaultRequestKind
		}
		if err := gen.Validate(); err != nil {
			s.writeField(w, err)
			return
		}
	}
	// A secret key with a value may be replaced (api-v1 v1.33 item 3); a
	// plain key with a value is changed with update_env_set, or with a plain
	// request (v1.128), which refuses a secret key instead.
	if msg := keyTaken(keys, body.Key, body.Plain); msg != "" {
		writeCode(w, "conflict", msg)
		return
	}
	// A request that could never be filled is not handed out.
	if s.Secrets == nil && !body.Plain {
		s.logger().Error("no encryption key configured (BOT_SECRETS_KEY_FILE)")
		writeCode(w, "unavailable", errSecretsKey.Error())
		return
	}
	prefix, ok := consolePagePrefix(s.ConsoleOrigin, "/fill/")
	if !ok {
		s.logger().Error("console origin is not configured")
		writeCode(w, "error", "internal error")
		return
	}
	plain, hash, err := secret.NewToken()
	if err != nil {
		s.logger().Error("value request id failed")
		writeCode(w, "error", "internal error")
		return
	}
	now := s.now()
	expires := now.Add(store.RequestTTL)
	req.RequestMeta = store.RequestMeta{UserID: p.User.ID, ProjectID: id, Reason: reason, CreatedAt: now, ExpiresAt: expires}
	req.Key, req.Generate, req.Plain = body.Key, body.Generate, body.Plain
	err = s.Store.CreateValueRequest(r.Context(), hash, req)
	switch {
	case errors.Is(err, store.ErrNotFound) && req.EntryID != uuid.Nil:
		writeCode(w, "not_found", "not found")
		return
	case errors.Is(err, store.ErrNotFound):
		writeCode(w, "not_found", fmt.Sprintf("no env set %s", req.Set))
		return
	case errors.Is(err, store.ErrKeySecret):
		writeCode(w, "conflict", keyIsSecretMsg(body.Key))
		return
	case errors.Is(err, store.ErrKeyExists):
		writeCode(w, "conflict", keyHasValueMsg(body.Key))
		return
	case errors.Is(err, store.ErrTooManyRequests):
		writeCode(w, "conflict", err.Error())
		return
	case err != nil:
		s.writeErr(w, err, false)
		return
	}
	detail := valueRequestAudit(req, hash)
	if body.Generate != nil {
		detail["generate"] = body.Generate.Kind
	}
	s.auditOK(context.WithoutCancel(r.Context()), p, store.AuditRow{
		ProjectID: idPtr(id),
		Action:    audit.ActionEnvSetValueRequested,
		Detail:    detail,
	})
	writeOK(w, http.StatusCreated, map[string]any{
		"request_id": plain,
		"url":        prefix + plain,
		"expires_at": expires.UTC(),
	})
}

// handleValueRequestGet is item 3: the requester's view, console or delegated.
func (s *Server) handleValueRequestGet(w http.ResponseWriter, r *http.Request) {
	own, ok := loadOwnRequest(s, w, r, s.Store.GetValueRequest, authz.CapRead, false)
	if !ok {
		return
	}
	writeOK(w, http.StatusOK, viewValueRequest(own.id, own.req, s.now()))
}

// handleValueRequestFillPage is item 4: the data of the console fill page.
// The route refuses delegated sessions before this runs.
func (s *Server) handleValueRequestFillPage(w http.ResponseWriter, r *http.Request) {
	own, ok := loadOwnRequest(s, w, r, s.Store.GetValueRequest, authz.CapMembers, true)
	if !ok {
		return
	}
	id, req := own.id, own.req
	proj, err := s.Store.GetProject(r.Context(), req.ProjectID)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	replace, err := s.replacesValue(r.Context(), req)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	// writeJSON sends Cache-Control: no-store on every answer. replace and
	// entry are api-v1 v1.33 items 3 and 6: the page says "Replace the value
	// of KEY", and names "entry <name>" for a private set. A plain request
	// for an entry (v1.128) names the entry itself.
	entry := req.Entry
	if entry == "" {
		entry = catalog.PrivateEntry(req.Set)
	}
	writeOK(w, http.StatusOK, struct {
		valueRequestView
		ProjectName string `json:"project_name"`
		Reason      string `json:"reason"`
		Replace     bool   `json:"replace"`
		Entry       string `json:"entry,omitempty"`
	}{viewValueRequest(id, req, s.now()), proj.Name, req.Reason, replace, entry})
}

// handleValueRequestFill is item 5. The route refuses delegated sessions.
func (s *Server) handleValueRequestFill(w http.ResponseWriter, r *http.Request) {
	// The creator must still be owner or admin of the project.
	own, ok := loadOwnRequest(s, w, r, s.Store.GetValueRequest, authz.CapMembers, true)
	if !ok {
		return
	}
	p, hash, req := own.p, own.hash, own.req
	if !s.requestOpen(w, req.RequestMeta) || !s.keyStillOpen(w, r, req) {
		return
	}
	action := audit.ActionEnvSetKeyPut
	if req.EntryID != uuid.Nil {
		action = audit.ActionCatalogUpdate
	}
	if !s.projectChangeAllowed(w, r, p, action, req.ProjectID) {
		return
	}
	var body struct {
		Value    *string           `json:"value"`
		Generate *catalog.Generate `json:"generate"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if req.Plain && body.Generate != nil {
		writeCode(w, "bad_request", "a generated value is secret; send value")
		return
	}
	if (body.Value == nil) == (body.Generate == nil) {
		writeCode(w, "bad_request", "send value or generate, not both")
		return
	}
	plain, _, ok := s.keyPutValue(w, body.Value, body.Generate, nil)
	if !ok {
		return
	}
	if plain == "" {
		writeCode(w, "bad_request", "value must not be empty")
		return
	}
	if req.Plain {
		s.fillPlainValue(w, r, p, hash, req, plain)
		return
	}
	if s.Secrets == nil {
		s.logger().Error("no encryption key configured (BOT_SECRETS_KEY_FILE)")
		writeCode(w, "unavailable", errSecretsKey.Error())
		return
	}
	sealed, err := s.sealValue(r.Context(), req.ProjectID, req.Set, req.Key, plain)
	if err != nil {
		s.secretWriteErr(w, err)
		return
	}
	stored, err := s.Store.FillValueRequest(r.Context(), hash, p.User.ID, s.now(), store.EnvKeyPut{
		Key:        req.Key,
		Nonce:      sealed.Nonce,
		Ciphertext: sealed.Ciphertext,
		KeyVersion: sealed.KeyVersion,
		Generated:  body.Generate != nil,
	})
	if !s.requestWriteErr(w, err, keyHasValueMsg(req.Key)) {
		return
	}
	detail := valueRequestAudit(req, hash)
	detail["via"] = "value_request"
	if body.Generate != nil {
		detail["generated"] = body.Generate.Kind
	}
	if stored.Replaced {
		// A rotation: the request replaced a stored secret value.
		detail["replaced"] = true
	}
	// The value is committed: a client disconnect must not drop the row.
	s.auditOK(context.WithoutCancel(r.Context()), p, store.AuditRow{
		ProjectID: idPtr(req.ProjectID),
		Action:    audit.ActionEnvSetKeyPut,
		Detail:    detail,
	})
	out := map[string]any{"state": store.RequestFilled}
	if stored.RevealPending {
		out["reveal_pending"] = true
	}
	writeOK(w, http.StatusOK, out)
}

// fillPlainValue saves the answer to a plain request (api-v1 v1.128): as a
// plain key of the set, or in the entry's own env. A value that is clearly a
// secret is refused and named nowhere, and the request stays open.
func (s *Server) fillPlainValue(w http.ResponseWriter, r *http.Request, p principal, hash []byte, req store.ValueRequest, value string) {
	if catalog.SecretValue(value) {
		writeCode(w, "bad_request", msgSecretValue)
		return
	}
	action := audit.ActionEnvSetKeyPut
	detail := valueRequestAudit(req, hash)
	detail["via"] = "value_request"
	if req.EntryID != uuid.Nil {
		entry, err := s.Store.GetCatalogEntry(r.Context(), req.ProjectID, req.Entry)
		if err != nil {
			s.fail(w, err)
			return
		}
		img, ok := s.entryWithEnv(w, entry, req.Key, value)
		if !ok {
			return
		}
		names, err := s.Store.ListEnvKeyNames(r.Context(), req.ProjectID)
		if err != nil {
			s.fail(w, err)
			return
		}
		old, saved, err := s.Store.FillEntryValueRequest(r.Context(), hash, p.User.ID, entry.SpecHash, store.CatalogWrite{
			Name: entry.Name, Kind: "image", ImageRaw: json.RawMessage(catalog.SpecJSON(img)),
			SpecHash: catalog.ImageHash(img, digestMap(names, img)), CommandDisplay: img.Image,
			Actor: p.User.ID, At: s.now(),
		})
		if errors.Is(err, store.ErrConflict) {
			writeCode(w, "conflict", msgEntryChanged)
			return
		}
		if errors.Is(err, store.ErrKeySecret) {
			writeCode(w, "conflict", keyIsSecretMsg(req.Key))
			return
		}
		if !s.requestWriteErr(w, err, "") {
			return
		}
		action = audit.ActionCatalogUpdate
		detail["name"], detail["old_spec_hash"], detail["spec_hash"] = saved.Name, old, saved.SpecHash
		delete(detail, "entry")
	} else {
		notSecret := false
		stored, err := s.Store.FillValueRequest(r.Context(), hash, p.User.ID, s.now(), store.EnvKeyPut{Key: req.Key, Plain: value, Secret: &notSecret})
		if errors.Is(err, store.ErrKeySecret) {
			writeCode(w, "conflict", keyIsSecretMsg(req.Key))
			return
		}
		if !s.requestWriteErr(w, err, "") {
			return
		}
		if stored.Replaced {
			detail["replaced"] = true
		}
	}
	// The value is committed: a client disconnect must not drop the row.
	s.auditOK(context.WithoutCancel(r.Context()), p, store.AuditRow{ProjectID: idPtr(req.ProjectID), Action: action, Detail: detail})
	writeOK(w, http.StatusOK, map[string]any{"state": store.RequestFilled})
}

// handleValueRequestDecline is item 6. The route refuses delegated sessions.
func (s *Server) handleValueRequestDecline(w http.ResponseWriter, r *http.Request) {
	// The creator must still be owner or admin of the project.
	own, ok := loadOwnRequest(s, w, r, s.Store.GetValueRequest, authz.CapMembers, true)
	if !ok {
		return
	}
	p, hash, req := own.p, own.hash, own.req
	if !s.requestOpen(w, req.RequestMeta) {
		return
	}
	err := s.Store.DeclineValueRequest(r.Context(), hash, p.User.ID, s.now())
	if !s.requestWriteErr(w, err, keyHasValueMsg(req.Key)) {
		return
	}
	s.auditOK(context.WithoutCancel(r.Context()), p, store.AuditRow{
		ProjectID: idPtr(req.ProjectID),
		Action:    audit.ActionEnvSetValueRequestDeclined,
		Detail:    valueRequestAudit(req, hash),
	})
	writeOK(w, http.StatusOK, map[string]any{"state": store.RequestDeclined})
}

// keyStillOpen answers a key that got a value since the request was made
// (api-v1 v1.28 item 5 checks it before the value rules), and for a plain
// request a key that became a secret. The store checks again under its lock.
func (s *Server) keyStillOpen(w http.ResponseWriter, r *http.Request, req store.ValueRequest) bool {
	if req.EntryID != uuid.Nil {
		// entryWithEnv checks the entry's secrets with the value.
		return true
	}
	set, err := s.Store.GetEnvSet(r.Context(), req.ProjectID, req.Set)
	if errors.Is(err, store.ErrNotFound) {
		writeCode(w, "not_found", "not found")
		return false
	}
	if err != nil {
		s.writeErr(w, err, false)
		return false
	}
	if msg := keyTaken(set.Keys, req.Key, req.Plain); msg != "" {
		writeCode(w, "conflict", msg)
		return false
	}
	return true
}

// keyTaken is why a request may not write key, or "": a secret request never
// overwrites a plain value, and a plain one never a secret key.
func keyTaken(keys []store.EnvKey, key string, plain bool) string {
	for _, k := range keys {
		switch {
		case k.Key != key:
		case plain && k.IsSecret:
			return keyIsSecretMsg(key)
		case !plain && !k.NeedsValue && !k.IsSecret:
			return keyHasValueMsg(key)
		}
	}
	return ""
}

// replacesValue reports whether filling the request replaces a stored value
// (api-v1 v1.33 item 3, a plain one since v1.128), for the fill page's
// wording.
func (s *Server) replacesValue(ctx context.Context, req store.ValueRequest) (bool, error) {
	if req.EntryID != uuid.Nil {
		entry, err := s.Store.GetCatalogEntry(ctx, req.ProjectID, req.Entry)
		if errors.Is(err, store.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		img, err := catalog.ParseStored(entry.ImageRaw)
		_, has := img.Env[req.Key]
		return has, err
	}
	set, err := s.Store.GetEnvSet(ctx, req.ProjectID, req.Set)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, k := range set.Keys {
		if k.Key == req.Key {
			return k.IsSecret == !req.Plain && !k.NeedsValue, nil
		}
	}
	return false, nil
}
