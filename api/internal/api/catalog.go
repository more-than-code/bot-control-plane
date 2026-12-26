package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

type catalogBody struct {
	Name           string            `json:"name"`
	Kind           string            `json:"kind"`
	Command        string            `json:"command"`
	Shell          bool              `json:"shell"`
	Dir            string            `json:"dir"`
	RunAs          string            `json:"run_as"`
	Env            map[string]string `json:"env"`
	EnvSets        []string          `json:"env_sets"`
	SecretEnv      json.RawMessage   `json:"secret_env"`
	Port           *int              `json:"port"`
	Restart        string            `json:"restart"`
	Spec           json.RawMessage   `json:"spec"`
	IdempotencyKey string            `json:"idempotency_key"`
}

type catalogReplaceBody struct {
	Kind           string            `json:"kind"`
	Command        string            `json:"command"`
	Shell          bool              `json:"shell"`
	Dir            string            `json:"dir"`
	RunAs          string            `json:"run_as"`
	Env            map[string]string `json:"env"`
	EnvSets        []string          `json:"env_sets"`
	SecretEnv      json.RawMessage   `json:"secret_env"`
	Port           *int              `json:"port"`
	Restart        string            `json:"restart"`
	Spec           json.RawMessage   `json:"spec"`
	IdempotencyKey string            `json:"idempotency_key"`
}

func (s *Server) handleCatalogList(w http.ResponseWriter, r *http.Request) {
	p, id, ok := s.catalogProject(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapRead); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, "", err)
		return
	}
	role, err := s.callerRole(r.Context(), id, p.User.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	entries, err := s.Store.ListCatalogEntries(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	items := []store.CatalogEntry{}
	for _, entry := range entries {
		grants, err := s.Store.ListCatalogGrants(r.Context(), entry.ID)
		if err != nil {
			s.fail(w, err)
			return
		}
		held := heldActions(entry.Kind, role, p.User.ID, grants)
		if len(held) == 0 {
			continue
		}
		entry.MyActions = myActions(held)
		items = append(items, entry)
	}
	if err := s.fillLastDeployed(r, id, items); err != nil {
		s.fail(w, err)
		return
	}
	writeOK(w, http.StatusOK, map[string]any{"items": items})
}

// fillLastDeployed sets last_deployed_at (api-v1 v1.21) on the visible
// entries with one store call for the whole list.
func (s *Server) fillLastDeployed(r *http.Request, projectID uuid.UUID, items []store.CatalogEntry) error {
	if len(items) == 0 {
		return nil
	}
	last, err := s.Store.CatalogLastDeployed(r.Context(), projectID, items)
	if err != nil {
		return err
	}
	for i := range items {
		if at, ok := last[items[i].ID]; ok {
			items[i].LastDeployedAt = &at
		}
	}
	return nil
}

// replacedLastDeployed fills last_deployed_at on a replace response. The
// replace has already committed and been audited, so a failed read is logged
// and the field stays null (api-v1 v1.21 item 1).
func (s *Server) replacedLastDeployed(r *http.Request, projectID uuid.UUID, entry store.CatalogEntry) store.CatalogEntry {
	filled, err := s.withLastDeployed(r, projectID, entry)
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "://") {
			msg = "redacted"
		}
		s.logger().Error("last_deployed_at read failed on replace", "err", msg)
		return entry
	}
	return filled
}

// withLastDeployed is fillLastDeployed for one entry (GET). A create
// response keeps null (api-v1 v1.21).
func (s *Server) withLastDeployed(r *http.Request, projectID uuid.UUID, entry store.CatalogEntry) (store.CatalogEntry, error) {
	one := []store.CatalogEntry{entry}
	if err := s.fillLastDeployed(r, projectID, one); err != nil {
		return store.CatalogEntry{}, err
	}
	return one[0], nil
}

func (s *Server) handleCatalogParse(w http.ResponseWriter, r *http.Request) {
	p, id, ok := s.catalogProject(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapProjectWrite); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, "", err)
		return
	}
	var body struct {
		Command string `json:"command"`
		Shell   bool   `json:"shell"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	split, err := catalog.Preview(body.Command, body.Shell)
	if err != nil {
		s.writeField(w, err)
		return
	}
	writeOK(w, http.StatusOK, map[string]any{
		"exec":            split.Exec,
		"args":            split.Args,
		"env":             split.Env,
		"command_display": split.Display,
	})
}

func (s *Server) handleCatalogCreate(w http.ResponseWriter, r *http.Request) {
	p, id, ok := s.catalogProject(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapProjectWrite); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, audit.ActionCatalogCreate, err)
		return
	}
	if !s.projectChangeAllowed(w, r, p, audit.ActionCatalogCreate, id) {
		return
	}
	raw, ok := readLimited(w, r)
	if !ok {
		return
	}
	if s.rejectUnimplemented(w, raw) {
		return
	}
	var body catalogBody
	if !decodeRaw(w, raw, &body) {
		return
	}
	if p.Session.Kind == store.KindDelegated && body.Kind != "image" {
		s.forbidProgram(w, r, p, id, audit.ActionCatalogCreate)
		return
	}
	if reserved, err := s.reservedEntry(r.Context(), id, body.Name); err != nil {
		s.fail(w, err)
		return
	} else if reserved {
		writeCode(w, "bad_request", reservedEntryMsg(body.Name))
		return
	}
	if body.Kind == "image" {
		if programFieldsSet(body.Command, body.Dir, body.RunAs, body.Restart, body.Shell, body.Env, body.Port) || body.EnvSets != nil || specPresent(body.SecretEnv) {
			writeCode(w, "bad_request", "invalid json")
			return
		}
		s.writeImage(w, r, p, id, body.Name, body.Spec, body.IdempotencyKey, false)
		return
	}
	if specPresent(body.Spec) {
		writeCode(w, "bad_request", "invalid json")
		return
	}
	if body.Kind != "program" {
		writeCode(w, "bad_request", "kind must be program")
		return
	}
	if !catalog.ValidName(body.Name) {
		writeCode(w, "bad_request", "invalid name")
		return
	}
	prog, hash, private, ok := s.buildProgram(w, r, id, body.Name, body.SecretEnv, catalog.ProgramInput{
		Command: body.Command, Shell: body.Shell, Dir: body.Dir, RunAs: body.RunAs, Env: body.Env,
		Port: body.Port, Restart: body.Restart, EnvSets: body.EnvSets,
	})
	if !ok {
		return
	}
	entry, err := s.Store.CreateCatalogEntry(r.Context(), id, store.CatalogWrite{
		Name:           body.Name,
		Spec:           specOf(prog),
		SpecHash:       hash,
		CommandDisplay: prog.Display,
		Actor:          p.User.ID,
		At:             s.now(),
		Private:        private,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	entry.MyActions = myActions(heldActions(entry.Kind, authz.RoleOwner, p.User.ID, nil))
	s.auditOK(r.Context(), p, store.AuditRow{
		ProjectID: idPtr(id),
		Action:    audit.ActionCatalogCreate,
		Detail:    withPrivateAudit(map[string]any{"name": entry.Name, "spec_hash": entry.SpecHash}, entry.Name, private),
	})
	writeOK(w, http.StatusCreated, entry)
}

func (s *Server) handleCatalogGet(w http.ResponseWriter, r *http.Request) {
	p, id, ok := s.catalogProject(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapRead); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, "", err)
		return
	}
	entry, _, ok := s.visibleEntry(w, r, p, id, r.PathValue("name"))
	if !ok {
		return
	}
	entry, err := s.withLastDeployed(r, id, entry)
	if err != nil {
		s.fail(w, err)
		return
	}
	// api-v1 v1.33 item 6: the entry's private keys, names and flags only.
	keys, err := s.privateKeys(r.Context(), id, entry.Name)
	if err != nil {
		s.fail(w, err)
		return
	}
	if rights := s.revealRightsFor(r.Context(), p, id); rights.console {
		for i := range keys {
			keys[i].CanReveal = rights.flag(keys[i].IsSecret, keys[i].NeedsValue, keys[i].RevealPending)
		}
	}
	body, err := withField(entry, "private_keys", keys)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeOK(w, http.StatusOK, body)
}

// withField is v marshalled as a JSON object with one more member.
func withField(v any, name string, value any) (map[string]json.RawMessage, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	extra, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	out[name] = extra
	return out, nil
}

func (s *Server) handleCatalogPut(w http.ResponseWriter, r *http.Request) {
	p, id, ok := s.catalogProject(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapCatalogEdit); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, audit.ActionCatalogUpdate, err)
		return
	}
	if !s.projectChangeAllowed(w, r, p, audit.ActionCatalogUpdate, id) {
		return
	}
	name := r.PathValue("name")
	if !catalog.ValidName(name) {
		writeCode(w, "not_found", "not found")
		return
	}
	raw, ok := readLimited(w, r)
	if !ok {
		return
	}
	if s.rejectUnimplemented(w, raw) {
		return
	}
	var body catalogReplaceBody
	if !decodeRaw(w, raw, &body) {
		return
	}
	existing, err := s.Store.GetCatalogEntry(r.Context(), id, name)
	if err != nil {
		s.fail(w, err)
		return
	}
	if p.Session.Kind == store.KindDelegated && (body.Kind != "image" || existing.Kind != "image") {
		s.forbidProgram(w, r, p, id, audit.ActionCatalogUpdate)
		return
	}
	if body.Kind != existing.Kind {
		writeCode(w, "bad_request", "kind must be "+existing.Kind)
		return
	}
	if existing.Kind == "image" {
		if programFieldsSet(body.Command, body.Dir, body.RunAs, body.Restart, body.Shell, body.Env, body.Port) || body.EnvSets != nil || specPresent(body.SecretEnv) {
			writeCode(w, "bad_request", "invalid json")
			return
		}
		s.writeImage(w, r, p, id, name, body.Spec, body.IdempotencyKey, true)
		return
	}
	if specPresent(body.Spec) {
		writeCode(w, "bad_request", "invalid json")
		return
	}
	prog, hash, private, ok := s.buildProgram(w, r, id, name, body.SecretEnv, catalog.ProgramInput{
		Command: body.Command, Shell: body.Shell, Dir: body.Dir, RunAs: body.RunAs, Env: body.Env,
		Port: body.Port, Restart: body.Restart, EnvSets: body.EnvSets,
	})
	if !ok {
		return
	}
	old, entry, err := s.Store.ReplaceCatalogEntry(r.Context(), id, name, store.CatalogWrite{
		Spec:           specOf(prog),
		SpecHash:       hash,
		CommandDisplay: prog.Display,
		Actor:          p.User.ID,
		At:             s.now(),
		Private:        private,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{
		ProjectID: idPtr(id),
		Action:    audit.ActionCatalogUpdate,
		Detail:    withPrivateAudit(map[string]any{"name": entry.Name, "old_spec_hash": old, "spec_hash": entry.SpecHash}, entry.Name, private),
	})
	entry.MyActions = myActions(heldActions(entry.Kind, authz.RoleOwner, p.User.ID, nil))
	writeOK(w, http.StatusOK, s.replacedLastDeployed(r, id, entry))
}

func (s *Server) handleCatalogDelete(w http.ResponseWriter, r *http.Request) {
	p, id, ok := s.catalogProject(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapProjectWrite); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, audit.ActionCatalogDelete, err)
		return
	}
	if !s.projectChangeAllowed(w, r, p, audit.ActionCatalogDelete, id) {
		return
	}
	name := r.PathValue("name")
	if !catalog.ValidName(name) {
		writeCode(w, "not_found", "not found")
		return
	}
	if p.Session.Kind == store.KindDelegated {
		s.issueCatalogDelete(w, r, p, id, name)
		return
	}
	body, ok := readDeleteBody(w, r, false)
	if !ok {
		return
	}
	// api-v1 v1.79: remove_containers asks each host first; a host that
	// cannot remove the container keeps the entry.
	var removed []containerRemoved
	if body.RemoveContainers {
		current, err := s.Store.GetCatalogEntry(r.Context(), id, name)
		if err != nil {
			s.fail(w, err)
			return
		}
		if current.Kind != "image" {
			writeCode(w, "bad_request", "remove_containers is for image entries")
			return
		}
		var refused []containerRefused
		removed, refused, err = s.removeEntryContainers(r.Context(), p, id, current)
		if err != nil {
			s.fail(w, err)
			return
		}
		if len(refused) > 0 {
			status, raw := refusedRemoval(name, removed, refused)
			writeJSON(w, status, raw)
			return
		}
	}
	entry, err := s.Store.DeleteCatalogEntry(r.Context(), id, name)
	if err != nil {
		s.fail(w, err)
		return
	}
	detail := map[string]any{"name": entry.Name, "spec_hash": entry.SpecHash}
	var payload any
	if removed != nil {
		detail["containers_removed"] = removedNames(removed)
		payload = map[string]any{"deleted": true, "containers_removed": removed}
	}
	s.auditOK(r.Context(), p, store.AuditRow{
		ProjectID: idPtr(id),
		Action:    audit.ActionCatalogDelete,
		Detail:    detail,
	})
	writeOK(w, http.StatusOK, payload)
}

func (s *Server) handleCatalogPermGet(w http.ResponseWriter, r *http.Request) {
	p, id, ok := s.catalogProject(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapProjectWrite); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, "", err)
		return
	}
	entry, err := s.catalogByName(r, id, r.PathValue("name"))
	if err != nil {
		s.fail(w, err)
		return
	}
	grants, err := s.Store.ListCatalogGrants(r.Context(), entry.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeOK(w, http.StatusOK, map[string]any{"grants": grants})
}

func (s *Server) handleCatalogPermPut(w http.ResponseWriter, r *http.Request) {
	p, id, ok := s.catalogProject(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapProjectWrite); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, audit.ActionCatalogPermissions, err)
		return
	}
	if !s.projectChangeAllowed(w, r, p, audit.ActionCatalogPermissions, id) {
		return
	}
	if s.refuseDelegated(w, r, p, idPtr(id), nil, audit.ActionCatalogPermissions) {
		return
	}
	name := r.PathValue("name")
	entry, err := s.catalogByName(r, id, name)
	if err != nil {
		s.fail(w, err)
		return
	}
	var body struct {
		Grants []store.CatalogGrant `json:"grants"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	grants, msg, err := s.normalizeGrants(r, id, body.Grants)
	if err != nil {
		s.fail(w, err)
		return
	}
	if msg != "" {
		writeCode(w, "bad_request", msg)
		return
	}
	if err := s.Store.ReplaceCatalogGrants(r.Context(), id, name, grants); err != nil {
		s.fail(w, err)
		return
	}
	stored, err := s.Store.ListCatalogGrants(r.Context(), entry.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{
		ProjectID: idPtr(id),
		Action:    audit.ActionCatalogPermissions,
		Detail:    map[string]any{"name": name},
	})
	writeOK(w, http.StatusOK, map[string]any{"grants": stored})
}

func (s *Server) handleCatalogRun(w http.ResponseWriter, r *http.Request) {
	p, id, ok := s.catalogProject(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapRead); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, audit.ActionProgramRun, err)
		return
	}
	s.catalogAct(w, r, p, id, "run")
}

func (s *Server) handleCatalogStop(w http.ResponseWriter, r *http.Request) {
	p, id, ok := s.catalogProject(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapRead); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, audit.ActionProgramStop, err)
		return
	}
	s.catalogAct(w, r, p, id, "stop")
}

func (s *Server) handleCatalogRestart(w http.ResponseWriter, r *http.Request) {
	p, id, ok := s.catalogProject(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapRead); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, audit.ActionProgramRestart, err)
		return
	}
	s.catalogAct(w, r, p, id, "restart")
}

func (s *Server) handleCatalogLogs(w http.ResponseWriter, r *http.Request) {
	p, id, ok := s.catalogProject(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapRead); err != nil {
		s.writeAuth(w, err)
		return
	}
	s.catalogAct(w, r, p, id, "logs")
}

func (s *Server) handleCatalogStatus(w http.ResponseWriter, r *http.Request) {
	p, id, ok := s.catalogProject(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapRead); err != nil {
		s.writeAuth(w, err)
		return
	}
	s.catalogAct(w, r, p, id, "status")
}

func (s *Server) catalogProject(w http.ResponseWriter, r *http.Request) (principal, uuid.UUID, bool) {
	p, ok := s.require(w, r)
	if !ok {
		return principal{}, uuid.Nil, false
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return principal{}, uuid.Nil, false
	}
	return p, id, true
}

func (s *Server) loadCatalogHost(w http.ResponseWriter, r *http.Request) (principal, store.Host, bool) {
	p, ok := s.require(w, r)
	if !ok {
		return principal{}, store.Host{}, false
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return principal{}, store.Host{}, false
	}
	host, err := s.Store.GetHost(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return principal{}, store.Host{}, false
	}
	return p, host, true
}

func (s *Server) visibleEntry(w http.ResponseWriter, r *http.Request, p principal, projectID uuid.UUID, name string) (store.CatalogEntry, string, bool) {
	role, err := s.callerRole(r.Context(), projectID, p.User.ID)
	if err != nil {
		s.fail(w, err)
		return store.CatalogEntry{}, "", false
	}
	entry, err := s.catalogByName(r, projectID, name)
	if err != nil {
		s.fail(w, err)
		return store.CatalogEntry{}, "", false
	}
	grants, err := s.Store.ListCatalogGrants(r.Context(), entry.ID)
	if err != nil {
		s.fail(w, err)
		return store.CatalogEntry{}, "", false
	}
	held := heldActions(entry.Kind, role, p.User.ID, grants)
	if len(held) == 0 {
		writeCode(w, "forbidden", "forbidden")
		return store.CatalogEntry{}, "", false
	}
	entry.MyActions = myActions(held)
	return entry, role, true
}

func (s *Server) catalogByName(r *http.Request, projectID uuid.UUID, name string) (store.CatalogEntry, error) {
	if !catalog.ValidName(name) {
		return store.CatalogEntry{}, store.ErrNotFound
	}
	return s.Store.GetCatalogEntry(r.Context(), projectID, name)
}

// buildProgram validates a program body against the project's env sets and
// returns the spec, its spec_hash (api-v1 v1.22 items 1 and 2) and the
// private set write of the entry (api-v1 v1.33 item 6). secretRaw is the
// body's secret_env: "<set>.<KEY>" strings or private key objects.
func (s *Server) buildProgram(w http.ResponseWriter, r *http.Request, projectID uuid.UUID, entry string, secretRaw json.RawMessage, in catalog.ProgramInput) (catalog.Program, string, *store.PrivateEnv, bool) {
	names, err := s.Store.ListEnvKeyNames(r.Context(), projectID)
	if err != nil {
		s.fail(w, err)
		return catalog.Program{}, "", nil, false
	}
	if names == nil {
		names = map[string][]string{}
	}
	draft, err := draftPrivate(entry, secretRaw, names)
	if err != nil {
		s.writeField(w, err)
		return catalog.Program{}, "", nil, false
	}
	in.SecretEnv = draft.refs
	in.Entry = entry
	in.Sets = names
	prog, err := catalog.BuildProgram(in)
	if err != nil {
		s.writeField(w, err)
		return catalog.Program{}, "", nil, false
	}
	final := draft.finish(prog.SecretEnv, names)
	sets, err := s.programSetState(r.Context(), projectID, prog.EnvRefs())
	if err != nil {
		s.fail(w, err)
		return catalog.Program{}, "", nil, false
	}
	// The private set's key names as they will be stored.
	if sets.Keys == nil {
		sets.Keys = map[string][]string{}
	}
	sets.Keys[catalog.PrivateSet(entry)] = names[catalog.PrivateSet(entry)]
	if len(final) == 0 {
		delete(sets.Keys, catalog.PrivateSet(entry))
	}
	private, err := s.privateWrite(projectID, draft, final)
	if err != nil {
		s.secretWriteErr(w, err)
		return catalog.Program{}, "", nil, false
	}
	return prog, catalog.ProgramHash(prog, sets), private, true
}

func (s *Server) writeField(w http.ResponseWriter, err error) {
	var fe *catalog.FieldError
	if errors.As(err, &fe) {
		writeCode(w, fe.Code, fe.Msg)
		return
	}
	s.fail(w, err)
}

func (s *Server) writeAuth(w http.ResponseWriter, err error) {
	var denied *authz.Denied
	if errors.As(err, &denied) {
		writeCode(w, denied.Code, denied.Msg)
		return
	}
	s.fail(w, err)
}

func (s *Server) rejectUnimplemented(w http.ResponseWriter, raw []byte) bool {
	err := peekUnimplemented(raw)
	if err == nil {
		return false
	}
	s.writeField(w, err)
	return true
}

func peekUnimplemented(raw []byte) error {
	var peek map[string]json.RawMessage
	if err := json.Unmarshal(raw, &peek); err != nil {
		return nil
	}
	_, secretEnv := peek["secret_env"]
	kind := ""
	if v, ok := peek["kind"]; ok {
		_ = json.Unmarshal(v, &kind)
	}
	return catalog.RejectKind(kind, secretEnv)
}

func readLimited(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	return readLimitedN(w, r, 1<<20)
}

func readLimitedN(w http.ResponseWriter, r *http.Request, n int64) ([]byte, bool) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, n))
	if err != nil {
		writeCode(w, "bad_request", "invalid json")
		return nil, false
	}
	return raw, true
}

func decodeRaw(w http.ResponseWriter, raw []byte, dst any) bool {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeCode(w, "bad_request", "invalid json")
		return false
	}
	var extra struct{}
	if err := dec.Decode(&extra); err != io.EOF {
		writeCode(w, "bad_request", "invalid json")
		return false
	}
	return true
}

func specOf(p catalog.Program) store.ProgramSpec {
	args := p.Args
	if args == nil {
		args = []string{}
	}
	env := p.Env
	if env == nil {
		env = map[string]string{}
	}
	spec := store.ProgramSpec{
		Dir: p.Dir, Exec: p.Exec, Args: args, Shell: p.Shell,
		RunAs: p.RunAs, Env: env, EnvSets: p.EnvSets, SecretEnv: p.SecretEnv,
		Port: p.Port, Restart: p.Restart,
	}
	spec.Norm()
	return spec
}

var grantActionOrder = []string{"run", "stop", "restart", "logs", "deploy"}

func heldActions(kind, role string, userID uuid.UUID, grants []store.CatalogGrant) map[string]bool {
	held := map[string]bool{}
	if role == authz.RoleOwner {
		admin, _ := store.DefaultGrantActions(kind)
		for _, action := range admin {
			held[action] = true
		}
		return held
	}
	for _, g := range grants {
		if g.Subject != "role:"+role && g.Subject != "user:"+userID.String() {
			continue
		}
		for _, action := range g.Actions {
			held[action] = true
		}
	}
	return held
}

func myActions(held map[string]bool) []string {
	if len(held) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(grantActionOrder)+1)
	for _, action := range grantActionOrder {
		if held[action] {
			out = append(out, action)
		}
	}
	out = append(out, "status")
	return out
}

func (s *Server) callerActions(r *http.Request, projectID, userID uuid.UUID, entry store.CatalogEntry) ([]string, error) {
	role, err := s.callerRole(r.Context(), projectID, userID)
	if err != nil {
		return nil, err
	}
	grants, err := s.Store.ListCatalogGrants(r.Context(), entry.ID)
	if err != nil {
		return nil, err
	}
	return myActions(heldActions(entry.Kind, role, userID, grants)), nil
}

func allowsAction(held map[string]bool, action string) bool {
	if action == "status" {
		return len(held) > 0
	}
	return held[action]
}

func (s *Server) normalizeGrants(r *http.Request, projectID uuid.UUID, grants []store.CatalogGrant) ([]store.CatalogGrant, string, error) {
	if grants == nil {
		return nil, "grants required", nil
	}
	if len(grants) > 100 {
		return nil, "too many grants", nil
	}
	seen := map[string]bool{}
	out := make([]store.CatalogGrant, 0, len(grants))
	for _, g := range grants {
		subject, msg, err := s.grantSubject(r, projectID, g.Subject)
		if err != nil || msg != "" {
			return nil, msg, err
		}
		if seen[subject] {
			return nil, "duplicate subject", nil
		}
		seen[subject] = true
		actions, msg := canonicalActions(g.Actions)
		if msg != "" {
			return nil, msg, nil
		}
		out = append(out, store.CatalogGrant{Subject: subject, Actions: actions})
	}
	return out, "", nil
}

func (s *Server) grantSubject(r *http.Request, projectID uuid.UUID, subject string) (string, string, error) {
	switch subject {
	case "role:admin", "role:viewer":
		return subject, "", nil
	}
	if !strings.HasPrefix(subject, "user:") {
		return "", "invalid subject", nil
	}
	id, err := uuid.Parse(strings.TrimPrefix(subject, "user:"))
	if err != nil {
		return "", "invalid subject", nil
	}
	role, err := s.Store.Role(r.Context(), projectID, id)
	if errors.Is(err, store.ErrNotFound) {
		return "", "subject is not a member", nil
	}
	if err != nil {
		return "", "", err
	}
	if role == authz.RoleOwner {
		return "", "owner cannot be a subject", nil
	}
	return "user:" + id.String(), "", nil
}

func canonicalActions(in []string) ([]string, string) {
	if len(in) == 0 || len(in) > 5 {
		return nil, "invalid actions"
	}
	have := map[string]bool{}
	for _, action := range in {
		if have[action] {
			return nil, "invalid actions"
		}
		switch action {
		case "run", "stop", "restart", "logs", "deploy":
			have[action] = true
		default:
			return nil, "invalid actions"
		}
	}
	out := make([]string, 0, len(have))
	for _, action := range grantActionOrder {
		if have[action] {
			out = append(out, action)
		}
	}
	return out, ""
}

func programFieldsSet(command, dir, runAs, restart string, shell bool, env map[string]string, port *int) bool {
	return command != "" || dir != "" || runAs != "" || restart != "" || shell || port != nil || len(env) > 0
}

func specPresent(raw json.RawMessage) bool {
	s := bytes.TrimSpace(raw)
	return len(s) > 0 && string(s) != "null"
}

func programAction(action string) string {
	switch action {
	case "run":
		return audit.ActionProgramRun
	case "stop":
		return audit.ActionProgramStop
	case "restart":
		return audit.ActionProgramRestart
	default:
		return ""
	}
}
