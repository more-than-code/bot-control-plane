package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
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
	// Values are the keys of the request, one or several (api-v1 v1.147).
	// With several, Key is "", Plain false and Generate null.
	Values []valueItemView `json:"values"`
}

// valueItemView is one key of a request. Replace is on the fill page only.
type valueItemView struct {
	Key      string            `json:"key"`
	Plain    bool              `json:"plain"`
	Generate *catalog.Generate `json:"generate"`
	Replace  *bool             `json:"replace,omitempty"`
}

func viewValueRequest(id string, req store.ValueRequest, at time.Time) valueRequestView {
	values := []valueItemView{}
	for _, v := range req.Values() {
		values = append(values, valueItemView{Key: v.Key, Plain: v.Plain, Generate: v.Generate})
	}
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
		Values:    values,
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

// refusal is a refusal text a helper returns for its caller to write.
func refusal(code, msg string) error { return &catalog.FieldError{Code: code, Msg: msg} }

// writeKeyErr writes the refusal of one key of a value request. When the
// request has several keys (api-v1 v1.147), the message starts with the key
// and the payload names it, so that the page can mark its field.
func (s *Server) writeKeyErr(w http.ResponseWriter, err error, key string, several bool) {
	var fe *catalog.FieldError
	if !several || !errors.As(err, &fe) {
		s.writeField(w, err)
		return
	}
	msg := fe.Msg
	if !strings.HasPrefix(msg, key+" ") {
		msg = key + ": " + msg
	}
	write(w, statusFor(fe.Code), fe.Code, msg, map[string]any{"key": key})
}

func keyIsSecretMsg(key string) string {
	return fmt.Sprintf("%s is a secret; ask for it without plain", key)
}

// valueRequestAudit is the detail that names a request in its own audit
// rows: its place and its key or keys, never a value or the reason.
func valueRequestAudit(req store.ValueRequest, hash []byte) map[string]any {
	if len(req.Items) == 0 {
		return valueKeyAudit(req, req.Values()[0], hash)
	}
	keys := []string{}
	for _, v := range req.Items {
		keys = append(keys, v.Key)
	}
	detail := map[string]any{"keys": keys, "request": auditRequestRef(hash)}
	if req.EntryID != uuid.Nil {
		detail["entry"] = req.Entry
	} else {
		detail["set"] = req.Set
	}
	return detail
}

// valueKeyAudit names one key of a request and where it is saved.
func valueKeyAudit(req store.ValueRequest, v store.ValueItem, hash []byte) map[string]any {
	detail := map[string]any{"key": v.Key, "request": auditRequestRef(hash)}
	switch {
	case req.EntryID == uuid.Nil:
		detail["set"] = req.Set
	case v.Plain:
		detail["entry"] = req.Entry
	default:
		detail["set"] = catalog.PrivateSet(req.Entry)
	}
	if v.Plain {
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
	items, ok := s.askedValues(w, body)
	if !ok {
		return
	}
	s.createValueRequest(w, r, p, id, store.ValueRequest{Set: set.Name}, set.Keys, items, body.Reason)
}

// valueRequestBody asks for one key, or for several with Values (api-v1
// v1.147).
type valueRequestBody struct {
	Key    string  `json:"key"`
	Reason *string `json:"reason"`
	// Generate asks the fill page to open on Generate (api-v1 v1.78).
	// {} is the default kind hex.
	Generate *catalog.Generate `json:"generate"`
	// Plain asks for a value that is not a secret (api-v1 v1.128).
	Plain bool `json:"plain"`
	// Values takes the place of the three above.
	Values []valueAsk `json:"values"`
}

type valueAsk struct {
	Key      string            `json:"key"`
	Generate *catalog.Generate `json:"generate"`
	Plain    bool              `json:"plain"`
}

// askedValues is the keys the body asks for, after the rules that do not
// depend on where the values go: the key itself, and the rules of a plain
// value (api-v1 v1.128 rules 1 and 3). ok is false when it wrote a refusal.
func (s *Server) askedValues(w http.ResponseWriter, body valueRequestBody) ([]store.ValueItem, bool) {
	asks := body.Values
	if asks == nil {
		asks = []valueAsk{{Key: body.Key, Generate: body.Generate, Plain: body.Plain}}
	} else if body.Key != "" || body.Generate != nil || body.Plain {
		writeCode(w, "bad_request", "send values, or key with generate or plain, not both")
		return nil, false
	}
	// The limit of keys in one env set change.
	if len(asks) == 0 || len(asks) > maxCreateKeys {
		writeCode(w, "bad_request", fmt.Sprintf("values must have 1 to %d keys", maxCreateKeys))
		return nil, false
	}
	items := []store.ValueItem{}
	seen := map[string]bool{}
	for _, a := range asks {
		err := catalog.ValidateEnvKey(a.Key)
		switch {
		case err != nil:
		case seen[a.Key]:
			err = refusal("bad_request", a.Key+" is in values twice")
		case a.Plain && a.Generate != nil:
			err = refusal("bad_request", msgPlainGenerate)
		case a.Plain && catalog.LooksSecretNotPath(a.Key):
			err = refusal("bad_request", a.Key+" looks like a secret; ask for it without plain")
		}
		if err != nil {
			s.writeKeyErr(w, err, a.Key, len(asks) > 1)
			return nil, false
		}
		seen[a.Key] = true
		items = append(items, store.ValueItem{Key: a.Key, Plain: a.Plain, Generate: a.Generate})
	}
	return items, true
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
	items, ok := s.askedValues(w, body)
	if !ok {
		return
	}
	set, err := s.Store.GetEnvSet(r.Context(), id, catalog.PrivateSet(entry.Name))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.writeErr(w, err, false)
		return
	}
	if _, bad := entryWithValues(entry, set.Keys, items, nil); bad != nil {
		s.writeKeyErr(w, bad.err, bad.key, len(items) > 1 && bad.key != "")
		return
	}
	// With a plain value the place is the entry, whose private set takes the
	// secrets beside it (v1.147); without one it is the private set.
	req := store.ValueRequest{Set: set.Name}
	if hasPlain(items) {
		req = store.ValueRequest{EntryID: entry.ID, Entry: entry.Name}
	}
	s.createValueRequest(w, r, p, id, req, set.Keys, items, body.Reason)
}

func hasPlain(items []store.ValueItem) bool {
	return slices.ContainsFunc(items, func(v store.ValueItem) bool { return v.Plain })
}

// entryWithValues is the image of entry with the plain values set, under the
// rules of an entry edit. A plain key that is one of the entry's secrets is
// refused (api-v1 v1.128 rule 2), and so is a secret one the private set does
// not have. On a refusal it returns the key it is about.
func entryWithValues(entry store.CatalogEntry, private []store.EnvKey, items []store.ValueItem, values map[string]string) (catalog.Image, *keyRefusal) {
	var img catalog.Image
	if hasPlain(items) && entry.Kind == "image" {
		var err error
		if img, err = catalog.ParseStored(entry.ImageRaw); err != nil {
			return img, &keyRefusal{err: err}
		}
	}
	for _, v := range items {
		if !v.Plain {
			if !slices.ContainsFunc(private, func(k store.EnvKey) bool { return k.Key == v.Key }) {
				return img, &keyRefusal{v.Key, refusal("not_found", fmt.Sprintf(`entry %s has no private key %s; add it to secret_env as {"fill": true} first`, entry.Name, v.Key))}
			}
			continue
		}
		if entry.Kind != "image" {
			return img, &keyRefusal{v.Key, refusal("bad_request", msgPlainProgram)}
		}
		if _, secret := img.SecretEnv[v.Key]; secret {
			return img, &keyRefusal{v.Key, refusal("conflict", keyIsSecretMsg(v.Key))}
		}
		next, err := catalog.WithEnv(img, v.Key, values[v.Key])
		if err != nil {
			return img, &keyRefusal{v.Key, err}
		}
		img = next
	}
	return img, nil
}

// createValueRequest is v1.28 item 2 after the place is found: the reason
// rule, the key states, the open limit, and the stored request. req names the
// place, keys are the keys of its set.
func (s *Server) createValueRequest(w http.ResponseWriter, r *http.Request, p principal, id uuid.UUID, req store.ValueRequest, keys []store.EnvKey, items []store.ValueItem, why *string) {
	several := len(items) > 1
	reason := ""
	if why != nil {
		reason = *why
	}
	if !reasonOK(reason) {
		writeCode(w, "bad_request", msgReason)
		return
	}
	secrets := false
	for _, v := range items {
		secrets = secrets || !v.Plain
		if gen := v.Generate; gen != nil {
			if gen.Kind == "" && gen.Length == nil {
				gen.Kind = defaultRequestKind
			}
			if err := gen.Validate(); err != nil {
				s.writeKeyErr(w, err, v.Key, several)
				return
			}
		}
		// A secret key with a value may be replaced (api-v1 v1.33 item 3); a
		// plain key with a value is changed with update_env_set, or with a
		// plain request (v1.128), which refuses a secret key instead.
		if msg := keyTaken(keys, v.Key, v.Plain); msg != "" {
			s.writeKeyErr(w, refusal("conflict", msg), v.Key, several)
			return
		}
	}
	// A request that could never be filled is not handed out.
	if s.Secrets == nil && secrets {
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
	if several {
		req.Items = items
	} else {
		req.Key, req.Generate, req.Plain = items[0].Key, items[0].Generate, items[0].Plain
	}
	err = s.Store.CreateValueRequest(r.Context(), hash, req)
	badKey := ""
	if ke := (*store.ValueKeyError)(nil); errors.As(err, &ke) {
		badKey = ke.Key
	}
	switch {
	case errors.Is(err, store.ErrNotFound) && req.EntryID != uuid.Nil:
		writeCode(w, "not_found", "not found")
		return
	case errors.Is(err, store.ErrNotFound):
		writeCode(w, "not_found", fmt.Sprintf("no env set %s", req.Set))
		return
	case errors.Is(err, store.ErrKeySecret):
		s.writeKeyErr(w, refusal("conflict", keyIsSecretMsg(badKey)), badKey, several)
		return
	case errors.Is(err, store.ErrKeyExists):
		s.writeKeyErr(w, refusal("conflict", keyHasValueMsg(badKey)), badKey, several)
		return
	case errors.Is(err, store.ErrTooManyRequests):
		writeCode(w, "conflict", err.Error())
		return
	case err != nil:
		s.writeErr(w, err, false)
		return
	}
	detail := valueRequestAudit(req, hash)
	if req.Generate != nil {
		detail["generate"] = req.Generate.Kind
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
	replaces, err := s.replacedValues(r.Context(), req)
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
	view := viewValueRequest(id, req, s.now())
	for i, v := range view.Values {
		has := replaces[v.Key]
		view.Values[i].Replace = &has
	}
	writeOK(w, http.StatusOK, struct {
		valueRequestView
		ProjectName string `json:"project_name"`
		Reason      string `json:"reason"`
		Replace     bool   `json:"replace"`
		Entry       string `json:"entry,omitempty"`
	}{view, proj.Name, req.Reason, replaces[req.Key], entry})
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
	var body valueFillBody
	if !decodeJSON(w, r, &body) {
		return
	}
	if len(req.Items) > 0 {
		s.fillSeveral(w, r, own, body)
		return
	}
	if body.Values != nil {
		writeCode(w, "bad_request", "this request has one key; send value or generate")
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
		write, bad := s.entryWrite(r.Context(), p, entry, nil, req.Values(), map[string]string{req.Key: value})
		if bad != nil {
			s.writeField(w, bad.err)
			return
		}
		old, saved, err := s.Store.FillEntryValueRequest(r.Context(), hash, p.User.ID, entry.SpecHash, write)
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

// valueFillBody answers a request for one key, or for several with Values
// (api-v1 v1.147).
type valueFillBody struct {
	Value    *string           `json:"value"`
	Generate *catalog.Generate `json:"generate"`
	Values   []valueAnswer     `json:"values"`
}

type valueAnswer struct {
	Key      string            `json:"key"`
	Value    *string           `json:"value"`
	Generate *catalog.Generate `json:"generate"`
}

// answersFor matches the answers to the request: every key exactly once.
// They come back in the order of the request.
func answersFor(req store.ValueRequest, body valueFillBody) ([]valueAnswer, string, error) {
	if body.Value != nil || body.Generate != nil || body.Values == nil {
		return nil, "", refusal("bad_request", "this request has several keys; send values with each of them")
	}
	byKey := map[string]valueAnswer{}
	for _, a := range body.Values {
		if !req.HasKey(a.Key) {
			return nil, "", refusal("bad_request", "values has a key this request does not ask for")
		}
		if _, twice := byKey[a.Key]; twice {
			return nil, a.Key, refusal("bad_request", a.Key+" is in values twice")
		}
		byKey[a.Key] = a
	}
	out := []valueAnswer{}
	for _, v := range req.Items {
		a, ok := byKey[v.Key]
		if !ok {
			return nil, v.Key, refusal("bad_request", v.Key+" is missing in values")
		}
		out = append(out, a)
	}
	return out, "", nil
}

// answeredValue is the value to store for one key: typed or generated, by the
// rules of a fill of one key. No refusal holds it.
func (s *Server) answeredValue(v store.ValueItem, a valueAnswer) (string, error) {
	if v.Plain && a.Generate != nil {
		return "", refusal("bad_request", "a generated value is secret; send value")
	}
	if (a.Value == nil) == (a.Generate == nil) {
		return "", refusal("bad_request", "send value or generate, not both")
	}
	value, _, err := s.resolveKeyPut(a.Value, a.Generate, nil)
	switch {
	case err != nil:
		return "", err
	case value == "":
		return "", refusal("bad_request", "value must not be empty")
	case v.Plain && catalog.SecretValue(value):
		return "", refusal("bad_request", msgSecretValue)
	}
	return value, nil
}

// sameText is the plain and the secret key that got the same text, or "":
// a secret pasted into both fields would be saved readable. Spaces around it
// don't count. A plain value with the secret inside it is the same mistake,
// unless the secret is so short that it can be there by chance.
func sameText(items []store.ValueItem, values map[string]string) (plain, hidden string) {
	for _, a := range items {
		for _, b := range items {
			if !a.Plain || b.Plain {
				continue
			}
			plain, hidden := strings.TrimSpace(values[a.Key]), strings.TrimSpace(values[b.Key])
			if plain == hidden || len(hidden) >= secretRedactMin && strings.Contains(plain, hidden) {
				return a.Key, b.Key
			}
		}
	}
	return "", ""
}

// fillSeveral saves the answers to a request for several values (api-v1
// v1.147): all of them in one write, or none. The caller checked the request,
// the person and the project's protection.
func (s *Server) fillSeveral(w http.ResponseWriter, r *http.Request, own ownedRequest[store.ValueRequest], body valueFillBody) {
	p, hash, req := own.p, own.hash, own.req
	answers, key, err := answersFor(req, body)
	if err != nil {
		s.writeKeyErr(w, err, key, key != "")
		return
	}
	values := map[string]string{}
	for i, v := range req.Items {
		if values[v.Key], err = s.answeredValue(v, answers[i]); err != nil {
			s.writeKeyErr(w, err, v.Key, true)
			return
		}
	}
	if plain, hidden := sameText(req.Items, values); plain != "" {
		s.writeKeyErr(w, refusal("bad_request", fmt.Sprintf("%s and %s hold the same text, and %s is not hidden; check which value belongs where", plain, hidden, plain)), plain, true)
		return
	}
	fill := store.ValuesFill{}
	set := req.Set
	if req.EntryID != uuid.Nil {
		entry, err := s.Store.GetCatalogEntry(r.Context(), req.ProjectID, req.Entry)
		if err != nil {
			s.fail(w, err)
			return
		}
		set = catalog.PrivateSet(entry.Name)
		private, err := s.Store.GetEnvSet(r.Context(), req.ProjectID, set)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.writeErr(w, err, false)
			return
		}
		write, bad := s.entryWrite(r.Context(), p, entry, private.Keys, req.Items, values)
		if bad != nil {
			s.writeKeyErr(w, bad.err, bad.key, bad.key != "")
			return
		}
		fill.Entry, fill.Base = &write, entry.SpecHash
	}
	for i, v := range req.Items {
		put := store.EnvKeyPut{Key: v.Key}
		if v.Plain {
			notSecret := false
			put.Plain, put.Secret = values[v.Key], &notSecret
		} else {
			if s.Secrets == nil {
				s.logger().Error("no encryption key configured (BOT_SECRETS_KEY_FILE)")
				writeCode(w, "unavailable", errSecretsKey.Error())
				return
			}
			sealed, err := s.sealValue(r.Context(), req.ProjectID, set, v.Key, values[v.Key])
			if err != nil {
				s.secretWriteErr(w, err)
				return
			}
			put.Nonce, put.Ciphertext, put.KeyVersion = sealed.Nonce, sealed.Ciphertext, sealed.KeyVersion
			put.Generated = answers[i].Generate != nil
		}
		fill.Values = append(fill.Values, put)
	}
	done, err := s.Store.FillValuesRequest(r.Context(), hash, p.User.ID, s.now(), fill)
	var bad *store.ValueKeyError
	switch {
	case errors.Is(err, store.ErrConflict):
		writeCode(w, "conflict", msgEntryChanged)
		return
	case errors.As(err, &bad) && errors.Is(err, store.ErrKeySecret):
		s.writeKeyErr(w, refusal("conflict", keyIsSecretMsg(bad.Key)), bad.Key, true)
		return
	case errors.As(err, &bad) && errors.Is(err, store.ErrKeyExists):
		s.writeKeyErr(w, refusal("conflict", keyHasValueMsg(bad.Key)), bad.Key, true)
		return
	case !s.requestWriteErr(w, err, ""):
		return
	}
	// The values are committed: a client disconnect must not drop a row. Each
	// key gets the row a request for it alone writes.
	ctx := context.WithoutCancel(r.Context())
	reveal := []string{}
	for i, v := range req.Items {
		action := audit.ActionEnvSetKeyPut
		detail := valueKeyAudit(req, v, hash)
		detail["via"] = "value_request"
		if gen := answers[i].Generate; gen != nil {
			detail["generated"] = gen.Kind
		}
		if done.Keys[i].Replaced {
			detail["replaced"] = true
		}
		if v.Plain && req.EntryID != uuid.Nil {
			action = audit.ActionCatalogUpdate
			detail["name"], detail["old_spec_hash"], detail["spec_hash"] = done.Entry.Name, done.OldSpecHash, done.Entry.SpecHash
			delete(detail, "entry")
		}
		s.auditOK(ctx, p, store.AuditRow{ProjectID: idPtr(req.ProjectID), Action: action, Detail: detail})
		if done.Keys[i].RevealPending {
			reveal = append(reveal, v.Key)
		}
	}
	writeOK(w, http.StatusOK, map[string]any{"state": store.RequestFilled, "reveal_pending": reveal})
}

// keyRefusal is a refusal and the key it is about, "" for none.
type keyRefusal struct {
	key string
	err error
}

// entryWrite is the entry with the plain values set, ready to store. private
// are the keys of its private set.
func (s *Server) entryWrite(ctx context.Context, p principal, entry store.CatalogEntry, private []store.EnvKey, items []store.ValueItem, values map[string]string) (store.CatalogWrite, *keyRefusal) {
	img, bad := entryWithValues(entry, private, items, values)
	if bad != nil {
		return store.CatalogWrite{}, bad
	}
	names, err := s.Store.ListEnvKeyNames(ctx, entry.ProjectID)
	if err != nil {
		return store.CatalogWrite{}, &keyRefusal{err: err}
	}
	return store.CatalogWrite{
		Name: entry.Name, Kind: "image", ImageRaw: json.RawMessage(catalog.SpecJSON(img)),
		SpecHash: catalog.ImageHash(img, digestMap(names, img)), CommandDisplay: img.Image,
		Actor: p.User.ID, At: s.now(),
	}, nil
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
		// entryWithValues checks the entry's keys with the values.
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
	for _, v := range req.Values() {
		if msg := keyTaken(set.Keys, v.Key, v.Plain); msg != "" {
			s.writeKeyErr(w, refusal("conflict", msg), v.Key, len(req.Items) > 0)
			return false
		}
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

// replacedValues names the keys whose stored value a fill replaces (api-v1
// v1.33 item 3, a plain one since v1.128), for the fill page's wording.
func (s *Server) replacedValues(ctx context.Context, req store.ValueRequest) (map[string]bool, error) {
	out := map[string]bool{}
	setName := req.Set
	if req.EntryID != uuid.Nil {
		entry, err := s.Store.GetCatalogEntry(ctx, req.ProjectID, req.Entry)
		if errors.Is(err, store.ErrNotFound) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		img, err := catalog.ParseStored(entry.ImageRaw)
		if err != nil {
			return nil, err
		}
		for _, v := range req.Values() {
			if _, has := img.Env[v.Key]; has && v.Plain {
				out[v.Key] = true
			}
		}
		setName = catalog.PrivateSet(entry.Name)
	}
	set, err := s.Store.GetEnvSet(ctx, req.ProjectID, setName)
	if errors.Is(err, store.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, v := range req.Values() {
		if v.Plain && req.EntryID != uuid.Nil {
			continue
		}
		for _, k := range set.Keys {
			if k.Key == v.Key && k.IsSecret == !v.Plain && !k.NeedsValue {
				out[v.Key] = true
			}
		}
	}
	return out, nil
}
