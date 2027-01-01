package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

const programEntriesConsole = "program entries are edited in the console"

func digestMap(names map[string][]string, img catalog.Image) map[string]string {
	return catalog.KeyDigests(catalog.ReferencedSets(img), names)
}

// catalogWriteRequestHash binds the action, project, entry name, and
// normalized spec. Delete uses spec null, or the remove_containers body
// (api-v1 v1.79). The idempotency key and the base spec hash are not part
// of the hash.
func catalogWriteRequestHash(action string, projectID uuid.UUID, name string, spec []byte) []byte {
	specJSON := "null"
	if len(spec) > 0 {
		specJSON = string(spec)
	}
	raw := `{"action":` + jsonQuote(action) +
		`,"name":` + jsonQuote(name) +
		`,"project_id":` + jsonQuote(projectID.String()) +
		`,"spec":` + specJSON + `}`
	sum := sha256.Sum256([]byte(raw))
	return sum[:]
}

func (s *Server) refuseDelegated(w http.ResponseWriter, r *http.Request, p principal, projectID, hostID *uuid.UUID, action string) bool {
	if !p.agent() {
		return false
	}
	s.auditDelegatedDenial(r, p, projectID, hostID, action)
	writeCode(w, "forbidden", "forbidden")
	return true
}

func (s *Server) forbidProgram(w http.ResponseWriter, r *http.Request, p principal, projectID uuid.UUID, action string) {
	s.auditDelegatedDenial(r, p, idPtr(projectID), nil, action)
	writeCode(w, "forbidden", programEntriesConsole)
}

func (s *Server) auditDelegatedDenial(r *http.Request, p principal, projectID, hostID *uuid.UUID, action string) {
	code := "forbidden"
	s.Audit.Record(r.Context(), store.AuditRow{
		ActorUserID: idPtr(p.User.ID),
		Via:         audit.ViaMCP,
		ProjectID:   projectID,
		HostID:      hostID,
		Action:      action,
		Decision:    audit.DecisionDenied,
		ErrorCode:   &code,
	})
}

// issueCatalogImage validates the idempotency key and stores a plan.
// The image was already built. Nothing is written to the catalog.
func (s *Server) issueCatalogImage(w http.ResponseWriter, r *http.Request, p principal, projectID uuid.UUID, name string, img catalog.Image, draft privateDraft, final []string, key string, replace bool) {
	action := "create"
	var base string
	var oldImg catalog.Image
	if replace {
		action = "update"
		existing, err := s.Store.GetCatalogEntry(r.Context(), projectID, name)
		if err != nil {
			s.fail(w, err)
			return
		}
		if existing.Kind != "image" {
			s.forbidProgram(w, r, p, projectID, audit.ActionCatalogUpdate)
			return
		}
		parsed, err := catalog.ParseStored(existing.ImageRaw)
		if err != nil {
			s.fail(w, err)
			return
		}
		oldImg = parsed
		base = existing.SpecHash
	} else {
		_, err := s.Store.GetCatalogEntry(r.Context(), projectID, name)
		if err == nil {
			// Confirm already created the entry. The same key replays the
			// stored response. A key that was never claimed stays free.
			body, err := draft.planBody([]byte(catalog.SpecJSON(img)))
			if err != nil {
				s.fail(w, err)
				return
			}
			reqHash := catalogWriteRequestHash("create", projectID, name, body)
			if s.replayStoredIdempotency(w, r, p.User.ID, key, reqHash) {
				return
			}
			writeCode(w, "conflict", "conflict")
			return
		}
		if !errors.Is(err, store.ErrNotFound) {
			s.fail(w, err)
			return
		}
	}
	if !catalog.ValidIdempotencyKey(key) {
		writeCode(w, "bad_request", "invalid idempotency_key")
		return
	}
	spec, err := draft.planBody([]byte(catalog.SpecJSON(img)))
	if err != nil {
		s.fail(w, err)
		return
	}
	var plan string
	if replace {
		plan = catalogUpdatePlan(name, oldImg, img)
	} else {
		project, err := s.Store.GetProject(r.Context(), projectID)
		if err != nil {
			s.fail(w, err)
			return
		}
		plan = catalogCreatePlan(project.Name, name, img)
	}
	if phrase := draft.privatePlanPhrase(final); phrase != "" {
		plan += "; " + phrase
	}
	reqHash := catalogWriteRequestHash(action, projectID, name, spec)
	if !s.claimOrReplay(w, r, p.User.ID, key, reqHash) {
		return
	}
	s.storeCatalogWritePlan(w, r, p, projectID, action, name, base, spec, key, reqHash, plan)
}

func (s *Server) issueCatalogDelete(w http.ResponseWriter, r *http.Request, p principal, projectID uuid.UUID, name string) {
	entry, err := s.Store.GetCatalogEntry(r.Context(), projectID, name)
	if errors.Is(err, store.ErrNotFound) {
		// Confirm already removed the entry. Replay only when this key
		// already holds the delete. An unknown name claims nothing, and a
		// missing or invalid body stays not_found.
		if s.replayDeletedCatalogWrite(w, r, p.User.ID, projectID, name) {
			return
		}
		s.fail(w, err)
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	if entry.Kind != "image" {
		s.forbidProgram(w, r, p, projectID, audit.ActionCatalogDelete)
		return
	}
	var body entryDeleteBody
	if !decodeJSON(w, r, &body) {
		return
	}
	if !catalog.ValidIdempotencyKey(body.Key) {
		writeCode(w, "bad_request", "invalid idempotency_key")
		return
	}
	plan := catalogDeletePlan(entry.Name, body.RemoveContainers)
	if keys, err := s.privateKeys(r.Context(), projectID, entry.Name); err != nil {
		s.fail(w, err)
		return
	} else if len(keys) > 0 {
		plan += "; its private env set " + catalog.PrivateSet(entry.Name) + " (" + keyCount(len(keys)) + ") is deleted"
	}
	routes, err := s.entryRoutes(r.Context(), projectID, entry.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	plan += deleteRoutesPlan(routes)
	hosts, err := s.Store.EntryContainerHosts(r.Context(), projectID, entry.Name, "")
	if err != nil {
		s.fail(w, err)
		return
	}
	plan += deleteContainersPlan(hosts, body.RemoveContainers)
	spec := deleteSpec(body.RemoveContainers)
	reqHash := catalogWriteRequestHash("delete", projectID, name, spec)
	if !s.claimOrReplay(w, r, p.User.ID, body.Key, reqHash) {
		return
	}
	s.storeCatalogWritePlan(w, r, p, projectID, "delete", entry.Name, entry.SpecHash, spec, body.Key, reqHash, plan)
}

// deleteSpec is the stored plan body of a delete: nil, or the
// remove_containers body (api-v1 v1.79).
func deleteSpec(removeContainers bool) []byte {
	if removeContainers {
		return removeContainersBody
	}
	return nil
}

// replayStoredIdempotency writes a response that this key already stored.
// It does not claim. false means the key is invalid or has no record, so
// the caller keeps its own status and still does not claim.
func (s *Server) replayStoredIdempotency(w http.ResponseWriter, r *http.Request, userID uuid.UUID, key string, hash []byte) bool {
	if !catalog.ValidIdempotencyKey(key) {
		return false
	}
	rec, err := s.Store.GetIdempotency(r.Context(), userID, key, s.now().UTC())
	if errors.Is(err, store.ErrNotFound) {
		return false
	}
	if err != nil {
		s.fail(w, err)
		return true
	}
	if rec.Pending {
		writeCode(w, "conflict", reasonInProgress)
		return true
	}
	if !secret.Equal(rec.RequestHash, hash) {
		writeCode(w, "conflict", "conflict")
		return true
	}
	writeJSON(w, rec.Status, rec.Body)
	return true
}

// replayDeletedCatalogWrite reads a delete body without reporting a decode
// error. A bad body on a missing name is not_found, not bad_request.
func (s *Server) replayDeletedCatalogWrite(w http.ResponseWriter, r *http.Request, userID, projectID uuid.UUID, name string) bool {
	body, ok := readDeleteBody(w, r, true)
	if !ok || !catalog.ValidIdempotencyKey(body.Key) {
		return false
	}
	return s.replayStoredIdempotency(w, r, userID, body.Key, catalogWriteRequestHash("delete", projectID, name, deleteSpec(body.RemoveContainers)))
}

func idempotencyKeyQuiet(r *http.Request) (string, bool) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil || len(bytes.TrimSpace(raw)) == 0 {
		return "", false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var body struct {
		Key string `json:"idempotency_key"`
	}
	if err := dec.Decode(&body); err != nil {
		return "", false
	}
	var extra struct{}
	if err := dec.Decode(&extra); err != io.EOF {
		return "", false
	}
	if !catalog.ValidIdempotencyKey(body.Key) {
		return "", false
	}
	return body.Key, true
}

func (s *Server) storeCatalogWritePlan(w http.ResponseWriter, r *http.Request, p principal, projectID uuid.UUID, action, name, base string, spec []byte, key string, reqHash []byte, plan string) {
	plain, tokenHash, err := secret.NewToken()
	if err != nil {
		s.failClaimed(w, r, p.User.ID, key, err)
		return
	}
	now := s.now().UTC()
	expires := now.Add(store.ConfirmationTTL)
	row := store.CatalogWriteConfirmation{
		UserID: p.User.ID, ProjectID: projectID, Action: action, EntryName: name,
		BaseSpecHash: base, Body: spec, RequestHash: reqHash, IdempotencyKey: key,
		CreatedAt: now, ExpiresAt: expires, Via: audit.Via(r.Context(), audit.ViaMCP),
	}
	if err := s.Store.PutCatalogWriteConfirmation(r.Context(), tokenHash, row); err != nil {
		s.failClaimed(w, r, p.User.ID, key, err)
		return
	}
	body := planAnswer(r.Context(), store.PlanCatalogWrite, tokenHash, plain, plan, expires)
	s.finishIdempotency(r.Context(), p.User.ID, key, http.StatusAccepted, body)
	s.auditOK(r.Context(), p, store.AuditRow{
		ProjectID: idPtr(projectID),
		Action:    audit.ActionCatalogWriteConfirmation,
		Detail:    map[string]any{"action": action, "name": name},
	})
	writeJSON(w, http.StatusAccepted, body)
}

// confirmCatalogWrite runs when the id is neither a catalog action nor a
// health-check confirmation. The name or spec_hash check, the mark, and
// the catalog write commit together. A conflict leaves the plan unused.
func (s *Server) confirmCatalogWrite(w http.ResponseWriter, r *http.Request, p principal, hash []byte, key string) {
	c, err := s.Store.GetCatalogWriteConfirmation(r.Context(), hash)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			// Last table: an env set create plan (api-v1 v1.27 item 4).
			s.confirmEnvSetCreate(w, r, p, hash, key)
			return
		}
		s.fail(w, err)
		return
	}
	now := s.now()
	if planHidden(w, r, c.Via) || confirmationUnusable(w, c.UserID, p.User.ID, c.UsedAt, c.ExpiresAt, now) {
		return
	}
	if key != c.IdempotencyKey {
		writeCode(w, "conflict", "idempotency_key does not match the request that issued this confirmation")
		return
	}
	if c.Action == "remove_leftover" {
		s.confirmLeftover(w, r, p, hash, c)
		return
	}
	auditAction := audit.ActionCatalogCreate
	switch c.Action {
	case "update":
		auditAction = audit.ActionCatalogUpdate
	case "delete":
		auditAction = audit.ActionCatalogDelete
	}
	capability := authz.CapProjectWrite
	if c.Action == "update" {
		capability = authz.CapCatalogEdit
	}
	if err := authz.Authorize(r.Context(), p.User.ID, c.ProjectID, capability); err != nil {
		s.deny(w, r, p, idPtr(c.ProjectID), nil, nil, auditAction, err)
		return
	}
	if !s.projectChangeAllowed(w, r, p, auditAction, c.ProjectID) {
		return
	}
	in := store.CatalogWrite{Name: c.EntryName, Actor: p.User.ID, At: now}
	var clone cloneBuild
	var cloneSource string
	if c.Action == "clone" {
		built, source, err := s.confirmCatalogClone(r.Context(), c, p.User.ID)
		if err != nil {
			s.cloneErr(w, err)
			return
		}
		clone, cloneSource, in = built, source, built.write
	} else if c.Action != "delete" {
		built, err := s.rebuildCatalogWrite(r.Context(), c.ProjectID, c.EntryName, c.Body, p.User.ID, now)
		if keysDown(err) != "" {
			s.secretWriteErr(w, err)
			return
		}
		if err != nil {
			s.writeField(w, err)
			return
		}
		in = built
	}
	if c.Action == "delete" {
		// The entry's routes go with it. The plan named those it had.
		if entry, err := s.Store.GetCatalogEntry(r.Context(), c.ProjectID, c.EntryName); err == nil {
			routes, err := s.entryRoutes(r.Context(), c.ProjectID, entry.ID)
			if err != nil {
				s.fail(w, err)
				return
			}
			if slices.ContainsFunc(routes, func(r store.Route) bool { return r.CreatedAt.After(c.CreatedAt) }) {
				writeCode(w, "conflict", "the routes of "+c.EntryName+" changed since the plan; ask for a new one")
				return
			}
		} else if !errors.Is(err, store.ErrNotFound) {
			s.fail(w, err)
			return
		}
	}
	// api-v1 v1.79: a delete that removes containers asks each host first.
	// A host that cannot remove its container keeps the entry and the plan.
	var removed []containerRemoved
	if c.Action == "delete" && len(c.Body) > 0 {
		current, err := s.Store.GetCatalogEntry(r.Context(), c.ProjectID, c.EntryName)
		if errors.Is(err, store.ErrNotFound) || (err == nil && current.SpecHash != c.BaseSpecHash) {
			writeCode(w, "conflict", "conflict")
			return
		}
		if err != nil {
			s.fail(w, err)
			return
		}
		var refused []containerRefused
		removed, refused, err = s.removeEntryContainers(r.Context(), p, c.ProjectID, current)
		if err != nil {
			s.fail(w, err)
			return
		}
		if len(refused) > 0 {
			status, body := refusedRemoval(c.EntryName, removed, refused)
			writeJSON(w, status, body)
			return
		}
	}
	old, entry, err := s.Store.CommitCatalogWrite(r.Context(), hash, p.User.ID, now, in)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrConflict):
			writeCode(w, "conflict", "conflict")
		case errors.Is(err, store.ErrNotFound):
			s.confirmationLost(w, p, func() (uuid.UUID, *time.Time, time.Time, error) {
				c, err := s.Store.GetCatalogWriteConfirmation(r.Context(), hash)
				return c.UserID, c.UsedAt, c.ExpiresAt, err
			})
		default:
			s.fail(w, err)
		}
		return
	}
	status := http.StatusOK
	var payload any
	detail := withPrivateAudit(map[string]any{"name": entry.Name, "spec_hash": entry.SpecHash}, entry.Name, in.Private)
	if c.Action == "clone" {
		detail = cloneAudit(entry, cloneSource, clone)
	}
	if c.Action == "create" || c.Action == "update" || c.Action == "clone" {
		actions, aerr := s.callerActions(r, c.ProjectID, p.User.ID, entry)
		if aerr != nil {
			s.fail(w, aerr)
			return
		}
		entry.MyActions = actions
	}
	switch c.Action {
	case "create":
		status = http.StatusCreated
		payload = entry
	case "clone":
		status = http.StatusCreated
		answer, aerr := cloneAnswer(entry, cloneSource, clone.warnings)
		if aerr != nil {
			s.fail(w, aerr)
			return
		}
		payload = answer
	case "update":
		payload = entry
		detail["old_spec_hash"] = old
	default:
		if removed != nil {
			payload = map[string]any{"deleted": true, "containers_removed": removed}
			detail["containers_removed"] = removedNames(removed)
		}
	}
	s.auditOK(r.Context(), p, store.AuditRow{
		ProjectID: idPtr(c.ProjectID), Action: auditAction, Via: audit.ViaMCP, Detail: detail,
	})
	body := envelopeRaw("ok", "ok", payload)
	s.finishIdempotency(r.Context(), p.User.ID, c.IdempotencyKey, status, body)
	writeJSON(w, status, body)
}

func (s *Server) rebuildCatalogWrite(ctx context.Context, projectID uuid.UUID, name string, body []byte, actor uuid.UUID, at time.Time) (store.CatalogWrite, error) {
	names, err := s.Store.ListEnvKeyNames(ctx, projectID)
	if err != nil {
		return store.CatalogWrite{}, err
	}
	if names == nil {
		names = map[string][]string{}
	}
	known, err := s.projectFileNames(ctx, projectID)
	if err != nil {
		return store.CatalogWrite{}, err
	}
	draft, err := draftPrivate(name, catalog.SecretEnvField(body), names)
	if err != nil {
		return store.CatalogWrite{}, err
	}
	img, err := catalog.BuildImage(name, draft.spec(body), names, known)
	if err != nil {
		return store.CatalogWrite{}, err
	}
	final := draft.finish(img.SecretEnv, names)
	private, err := s.privateWrite(ctx, projectID, draft, final)
	if err != nil {
		return store.CatalogWrite{}, err
	}
	return store.CatalogWrite{
		Name: name, Kind: "image", ImageRaw: json.RawMessage(catalog.SpecJSON(img)),
		SpecHash: catalog.ImageHash(img, digestMap(names, img)), CommandDisplay: img.Image,
		Actor: actor, At: at, Private: private, PlanBody: body,
	}, nil
}
