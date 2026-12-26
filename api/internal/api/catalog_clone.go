package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Clone a catalog entry (api-v1 v1.66, spec docs/spec-catalog-clone.md).
// The new entry gets the source's kind and spec in the same project, with
// volumes renamed "<new>-<name>", private secret_env refs pointing at its
// own private set, and that set copied from the source's (values re-sealed
// on the server, never returned). Routes, grants, health checks and deploy
// history are not copied.

// maxVolumeName is the volume name limit of v1.8 rule 8.
const maxVolumeName = 48

const cloneNotCopied = "routes, permissions and health checks are not copied"

// cloneBuild is a clone ready to store, and what the answer and plan say.
type cloneBuild struct {
	write    store.CatalogWrite
	image    *catalog.Image
	volumes  [][2]string // old, new
	keys     []string    // private keys copied, names only
	warnings []string
}

func cloneConflict(source string) string {
	return source + " changed since the plan; ask for a new one"
}

func clonePlanBody(source string) []byte {
	body, _ := json.Marshal(map[string]string{"source": source})
	return body
}

func (s *Server) handleCatalogClone(w http.ResponseWriter, r *http.Request) {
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
	var body struct {
		Name string `json:"name"`
		Key  string `json:"idempotency_key"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	source, err := s.catalogByName(r, id, r.PathValue("name"))
	if err != nil {
		s.fail(w, err)
		return
	}
	delegated := p.Session.Kind == store.KindDelegated
	if delegated && source.Kind != "image" {
		s.forbidProgram(w, r, p, id, audit.ActionCatalogCreate)
		return
	}
	if !catalog.ValidName(body.Name) || (source.Kind == "image" && !catalog.ValidImageName(body.Name)) {
		writeCode(w, "bad_request", "invalid name")
		return
	}
	if reserved, err := s.reservedEntry(r.Context(), id, body.Name); err != nil {
		s.fail(w, err)
		return
	} else if reserved {
		writeCode(w, "bad_request", reservedEntryMsg(body.Name))
		return
	}
	planBody := clonePlanBody(source.Name)
	reqHash := catalogWriteRequestHash("clone", id, body.Name, planBody)
	if _, err := s.Store.GetCatalogEntry(r.Context(), id, body.Name); err == nil {
		// A confirmed clone replays its stored answer for the same key.
		if delegated && s.replayStoredIdempotency(w, r, p.User.ID, body.Key, reqHash) {
			return
		}
		writeCode(w, "conflict", "conflict")
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	if delegated && !catalog.ValidIdempotencyKey(body.Key) {
		writeCode(w, "bad_request", "invalid idempotency_key")
		return
	}
	built, err := s.buildClone(r.Context(), id, source, body.Name, p.User.ID)
	if err != nil {
		s.cloneErr(w, err)
		return
	}
	if delegated {
		project, err := s.Store.GetProject(r.Context(), id)
		if err != nil {
			s.fail(w, err)
			return
		}
		if !s.claimOrReplay(w, r, p.User.ID, body.Key, reqHash) {
			return
		}
		plan := clonePlan(project.Name, source.Name, body.Name, built)
		s.storeCatalogWritePlan(w, r, p, id, "clone", body.Name, source.SpecHash, planBody, body.Key, reqHash, plan)
		return
	}
	entry, err := s.Store.CreateCatalogEntry(r.Context(), id, built.write)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{ProjectID: idPtr(id), Action: audit.ActionCatalogCreate, Detail: cloneAudit(entry, source.Name, built)})
	actions, err := s.callerActions(r, id, p.User.ID, entry)
	if err != nil {
		s.fail(w, err)
		return
	}
	entry.MyActions = actions
	payload, err := cloneAnswer(entry, source.Name, built.warnings)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeOK(w, http.StatusCreated, payload)
}

func (s *Server) cloneErr(w http.ResponseWriter, err error) {
	if errors.Is(err, errSecretsKey) || errors.Is(err, errDecrypt) {
		s.secretWriteErr(w, err)
		return
	}
	s.writeField(w, err)
}

func cloneAudit(entry store.CatalogEntry, source string, b cloneBuild) map[string]any {
	detail := withPrivateAudit(map[string]any{"name": entry.Name, "spec_hash": entry.SpecHash}, entry.Name, b.write.Private)
	detail["cloned_from"] = source
	return detail
}

// cloneAnswer is the CatalogEntry with "cloned_from" and "warnings".
func cloneAnswer(entry store.CatalogEntry, source string, warnings []string) (map[string]json.RawMessage, error) {
	raw, err := json.Marshal(entry)
	if err != nil {
		return nil, err
	}
	out := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if warnings == nil {
		warnings = []string{}
	}
	out["cloned_from"], _ = json.Marshal(source)
	out["warnings"], _ = json.Marshal(warnings)
	return out, nil
}

// confirmCatalogClone builds the clone again from the source as it is now.
// The source must still have the plan's spec_hash; the store checks it
// again in the commit transaction.
func (s *Server) confirmCatalogClone(ctx context.Context, c store.CatalogWriteConfirmation, actor uuid.UUID) (cloneBuild, string, error) {
	name := store.CloneSource(c.Body)
	source, err := s.Store.GetCatalogEntry(ctx, c.ProjectID, name)
	if errors.Is(err, store.ErrNotFound) || (err == nil && source.SpecHash != c.BaseSpecHash) {
		return cloneBuild{}, name, &catalog.FieldError{Code: "conflict", Msg: cloneConflict(name)}
	}
	if err != nil {
		return cloneBuild{}, name, err
	}
	built, err := s.buildClone(ctx, c.ProjectID, source, c.EntryName, actor)
	if err != nil {
		return cloneBuild{}, name, err
	}
	built.write.PlanBody = c.Body
	return built, name, nil
}

// buildClone validates the copied spec as a create would and copies the
// source's private keys.
func (s *Server) buildClone(ctx context.Context, projectID uuid.UUID, source store.CatalogEntry, name string, actor uuid.UUID) (cloneBuild, error) {
	names, err := s.Store.ListEnvKeyNames(ctx, projectID)
	if err != nil {
		return cloneBuild{}, err
	}
	if names == nil {
		names = map[string][]string{}
	}
	oldSet, newSet := catalog.PrivateSet(source.Name), catalog.PrivateSet(name)
	// The clone's private set will hold the source's keys. A leftover
	// name for the new set (none is expected) is replaced.
	delete(names, newSet)
	if keys := names[oldSet]; len(keys) > 0 {
		names[newSet] = append([]string(nil), keys...)
	}
	var b cloneBuild
	if source.Kind == "image" {
		err = s.cloneImage(ctx, projectID, source, name, names, &b)
	} else {
		err = s.cloneProgram(ctx, projectID, source, name, names, &b)
	}
	if err != nil {
		return cloneBuild{}, err
	}
	private, err := s.clonePrivate(ctx, projectID, source.Name, name, b.keys)
	if err != nil {
		return cloneBuild{}, err
	}
	b.write.Private = private
	b.write.Actor = actor
	b.write.At = s.now()
	return b, nil
}

// rewritePrivateRefs points "@<source>.KEY" refs at "@<name>.KEY" and
// returns the private keys used, sorted.
func rewritePrivateRefs(secretEnv map[string]string, source, name string) (map[string]string, []string) {
	oldPrefix := catalog.PrivateSet(source) + "."
	out := make(map[string]string, len(secretEnv))
	used := map[string]bool{}
	for k, ref := range secretEnv {
		if key, ok := strings.CutPrefix(ref, oldPrefix); ok {
			out[k] = catalog.PrivateSet(name) + "." + key
			used[key] = true
			continue
		}
		out[k] = ref
	}
	keys := make([]string, 0, len(used))
	for k := range used {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return out, keys
}

func (s *Server) cloneImage(ctx context.Context, projectID uuid.UUID, source store.CatalogEntry, name string, names map[string][]string, b *cloneBuild) error {
	src, err := catalog.ParseStored(source.ImageRaw)
	if err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(catalog.SpecJSON(src)), &fields); err != nil {
		return err
	}
	vols := make([]catalog.Volume, len(src.Volumes))
	for i, v := range src.Volumes {
		renamed := name + "-" + v.Name
		if len(renamed) > maxVolumeName {
			return &catalog.FieldError{Code: "bad_request", Msg: fmt.Sprintf("volume %s becomes %s, longer than %d characters; pick a shorter name", v.Name, renamed, maxVolumeName)}
		}
		v.Name = renamed
		vols[i] = v
		b.volumes = append(b.volumes, [2]string{src.Volumes[i].Name, renamed})
	}
	if fields["volumes"], err = json.Marshal(vols); err != nil {
		return err
	}
	secretEnv, keys := rewritePrivateRefs(src.SecretEnv, source.Name, name)
	if fields["secret_env"], err = json.Marshal(secretEnv); err != nil {
		return err
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	known, err := s.projectFileNames(ctx, projectID)
	if err != nil {
		return err
	}
	img, err := catalog.BuildImage(name, raw, names, known)
	if err != nil {
		return err
	}
	b.image = &img
	b.keys = keys
	for _, port := range img.Ports {
		b.warnings = append(b.warnings, fmt.Sprintf("host port %d is also published by %s; change it before deploying both on one host", port.Host, source.Name))
	}
	b.write = store.CatalogWrite{
		Name: name, Kind: "image", ImageRaw: json.RawMessage(catalog.SpecJSON(img)),
		SpecHash: catalog.ImageHash(img, digestMap(names, img)), CommandDisplay: img.Image,
	}
	return nil
}

func (s *Server) cloneProgram(ctx context.Context, projectID uuid.UUID, source store.CatalogEntry, name string, names map[string][]string, b *cloneBuild) error {
	spec := source.Spec
	spec.Norm()
	secretEnv, keys := rewritePrivateRefs(spec.SecretEnv, source.Name, name)
	prog, err := catalog.BuildProgram(catalog.ProgramInput{
		Command: source.CommandDisplay, Shell: spec.Shell, Dir: spec.Dir, RunAs: spec.RunAs,
		Env: spec.Env, Port: spec.Port, Restart: spec.Restart, EnvSets: spec.EnvSets,
		SecretEnv: secretEnv, Sets: names, Entry: name,
	})
	if err != nil {
		return err
	}
	sets, err := s.programSetState(ctx, projectID, prog.EnvRefs())
	if err != nil {
		return err
	}
	if sets.Keys == nil {
		sets.Keys = map[string][]string{}
	}
	delete(sets.Keys, catalog.PrivateSet(name))
	if len(keys) > 0 {
		sets.Keys[catalog.PrivateSet(name)] = names[catalog.PrivateSet(name)]
	}
	b.keys = keys
	if prog.Port != nil {
		b.warnings = append(b.warnings, fmt.Sprintf("port %d is also used by %s; change it before running both on one host", *prog.Port, source.Name))
	}
	b.write = store.CatalogWrite{
		Name: name, Spec: specOf(prog), SpecHash: catalog.ProgramHash(prog, sets), CommandDisplay: prog.Display,
	}
	return nil
}

// clonePrivate copies keys of the source's private set into the new
// entry's: each value is opened and sealed again for the new set name (the
// seal binds the set name), keeping generated and needs_value. nil when
// there are no keys.
func (s *Server) clonePrivate(ctx context.Context, projectID uuid.UUID, source, name string, keys []string) (*store.PrivateEnv, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	oldSet, newSet := catalog.PrivateSet(source), catalog.PrivateSet(name)
	mats, err := s.Store.ListEnvMaterial(ctx, projectID, oldSet)
	if err != nil {
		return nil, err
	}
	byKey := make(map[string]store.EnvMaterial, len(mats))
	for _, m := range mats {
		byKey[m.Key] = m
	}
	out := &store.PrivateEnv{Keys: keys}
	for _, k := range keys {
		m, ok := byKey[k]
		if !ok {
			return nil, &catalog.FieldError{Code: "conflict", Msg: cloneConflict(source)}
		}
		plain := ""
		if !m.IsSecret || len(m.Ciphertext) > 0 {
			plain, err = s.openEnv(projectID, oldSet, m)
			if err != nil {
				return nil, err
			}
		}
		sealed, err := s.sealValue(projectID, newSet, k, plain)
		if err != nil {
			return nil, err
		}
		out.Add = append(out.Add, store.EnvKeyCreate{
			Key: k, Secret: true, Generated: m.Generated, NeedsValue: m.NeedsValue, Copied: true,
			Nonce: sealed.Nonce, Ciphertext: sealed.Ciphertext, KeyVersion: sealed.KeyVersion,
		})
	}
	return out, nil
}

// clonePlan is the delegated plan text: names, kinds and refs only.
func clonePlan(project, source, name string, b cloneBuild) string {
	head := "will clone " + planText(source) + " as " + planText(name) + " in " + planText(project)
	if b.image != nil {
		head += " (" + b.image.Kind + ", image " + planText(b.image.Image) + ")"
	}
	parts := []string{head}
	if len(b.keys) > 0 {
		refs := make([]string, len(b.keys))
		for i, k := range b.keys {
			refs[i] = catalog.PrivateSet(name) + "." + k
		}
		parts = append(parts, "private keys copied with their values: "+strings.Join(refs, ", "))
	}
	if len(b.volumes) > 0 {
		vols := make([]string, len(b.volumes))
		for i, v := range b.volumes {
			vols[i] = v[0] + " → " + v[1]
		}
		parts = append(parts, "volumes start empty: "+strings.Join(vols, ", "))
	}
	parts = append(parts, b.warnings...)
	parts = append(parts, cloneNotCopied)
	return strings.Join(parts, "; ")
}
