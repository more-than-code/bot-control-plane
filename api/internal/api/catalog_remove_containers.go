package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/agentws"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// api-v1 v1.79 (spec docs/spec-remove-entry-containers.md, DD f76v): a
// catalog delete can first remove the entry's containers, and a deleted
// entry's leftover container can be removed from one host.

// removeContainersBody is the plan body of a delete that removes the
// entry's containers first. Migration 0050 allows exactly this value.
var removeContainersBody = []byte(`{"remove_containers": true}`)

// containerRemoved is one host whose container of the entry was removed.
type containerRemoved struct {
	HostID   uuid.UUID `json:"host_id"`
	HostName string    `json:"host_name"`
}

// containerRefused is one host that could not remove the container.
type containerRefused struct {
	HostID   uuid.UUID `json:"host_id"`
	HostName string    `json:"host_name"`
	Code     string    `json:"code"`
	Reason   string    `json:"reason"`
}

// entryDeleteBody is the catalog DELETE body. A console delete may send none.
type entryDeleteBody struct {
	Key              string `json:"idempotency_key"`
	RemoveContainers bool   `json:"remove_containers"`
}

// readDeleteBody reads an optional delete body. Empty is the zero body.
// quiet reports a bad body as false without writing a response.
func readDeleteBody(w http.ResponseWriter, r *http.Request, quiet bool) (entryDeleteBody, bool) {
	var body entryDeleteBody
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		if !quiet {
			writeCode(w, "bad_request", "invalid json")
		}
		return body, false
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return body, true
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var extra struct{}
	if dec.Decode(&body) != nil || dec.Decode(&extra) != io.EOF {
		if !quiet {
			writeCode(w, "bad_request", "invalid json")
		}
		return entryDeleteBody{}, false
	}
	return body, true
}

// containerHostNames lists the hosts as "a, b".
func containerHostNames(hosts []store.Host) string {
	names := make([]string, len(hosts))
	for i, h := range hosts {
		names[i] = h.Name
	}
	return strings.Join(names, ", ")
}

// deleteContainersPlan is the delete plan's sentence about containers.
func deleteContainersPlan(hosts []store.Host, remove bool) string {
	switch {
	case len(hosts) == 0 && remove:
		return "; no host reports a container of it, so none is removed"
	case len(hosts) == 0:
		return ""
	case remove:
		return "; first its container is stopped and removed on " + containerHostNames(hosts) +
			" (volumes are kept)" + prevCopyPlan(hosts) + "; if a host cannot remove it, the entry is not deleted"
	default:
		return "; its container is still on " + containerHostNames(hosts) +
			" and is not stopped or removed (ask with remove_containers to remove it first)"
	}
}

// removesPrev reports that image_remove on this host also removes the
// entry's kept previous container (hello programs.remove_prev, api-v1 v1.86).
func removesPrev(host store.Host) bool {
	return host.Programs != nil && host.Programs.RemovePrev
}

// prevCopyPlan names the hosts whose agent also removes the previous copy.
func prevCopyPlan(hosts []store.Host) string {
	var with []store.Host
	for _, h := range hosts {
		if removesPrev(h) {
			with = append(with, h)
		}
	}
	if len(with) == 0 {
		return ""
	}
	return "; its previous copy is removed too on " + containerHostNames(with)
}

// removeEntryContainers runs image_remove of entry on every host that
// still reports its container. Each host is tried. It writes no response.
func (s *Server) removeEntryContainers(ctx context.Context, p principal, projectID uuid.UUID, entry store.CatalogEntry) ([]containerRemoved, []containerRefused, error) {
	hosts, err := s.Store.EntryContainerHosts(ctx, projectID, entry.Name, "")
	if err != nil {
		return nil, nil, err
	}
	removed := []containerRemoved{}
	var refused []containerRefused
	for _, host := range hosts {
		call, err := s.removeContainer(ctx, p, projectID, host, entry)
		if err != nil {
			return removed, refused, err
		}
		if call != nil {
			refused = append(refused, containerRefused{HostID: host.ID, HostName: host.Name, Code: call.Code, Reason: call.Msg})
			continue
		}
		removed = append(removed, containerRemoved{HostID: host.ID, HostName: host.Name})
	}
	return removed, refused, nil
}

// refusedRemoval answers a delete that kept the entry because a host could
// not remove its container. The first refusal sets the code.
func refusedRemoval(name string, removed []containerRemoved, refused []containerRefused) (int, []byte) {
	parts := make([]string, len(refused))
	for i, f := range refused {
		parts[i] = f.HostName + ": " + strings.TrimRight(f.Reason, ".")
	}
	msg := fmt.Sprintf("%s was not deleted, because its container could not be removed on %s. Fix that host, then delete again.", name, strings.Join(parts, "; "))
	code := refused[0].Code
	body := envelopeRaw(code, msg, map[string]any{"containers_removed": removed, "containers_not_removed": refused})
	return statusFor(code), body
}

// removeContainer runs image_remove of entry.Name on host and writes no
// response. entry.ID is uuid.Nil for a deleted entry's leftover: no image
// operation row is held and no deploy problem is resolved for it. A
// refusal, an unavailable host or a timeout is the returned CallError;
// err is an internal failure.
func (s *Server) removeContainer(ctx context.Context, p principal, projectID uuid.UUID, host store.Host, entry store.CatalogEntry) (*agentws.CallError, error) {
	const action = "remove"
	// As for the catalog remove route: only a host the project may deploy to.
	level, err := s.Store.HostProjectAccess(ctx, projectID, host.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if level != "deploy" {
		s.recordImageDeny(ctx, p, projectID, host, entry.Name, action, "forbidden", reasonNoDeployAccess, "", nil, true)
		return &agentws.CallError{Code: "forbidden", Msg: reasonNoDeployAccess}, nil
	}
	if !containersReady(host) {
		s.recordImageDeny(ctx, p, projectID, host, entry.Name, action, "bad_request", reasonNoContainers, "", nil, true)
		return &agentws.CallError{Code: "bad_request", Msg: reasonNoContainers}, nil
	}
	if s.hostStatus(host) != "online" {
		s.recordImageDeny(ctx, p, projectID, host, entry.Name, action, "unavailable", "host unavailable", "", nil, true)
		return &agentws.CallError{Code: "unavailable", Msg: "host unavailable"}, nil
	}
	if s.Hub == nil {
		return nil, errors.New("no agent hub")
	}
	timeout := catalog.ShortTimeoutSec()
	if s.imageBudget > 0 {
		timeout = s.imageBudget
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Duration(timeout)*time.Second)
	defer cancel()
	var forms []secretForm
	if entry.ID != uuid.Nil {
		at := s.now()
		until := at.Add(time.Duration(timeout+staleGraceSec) * time.Second)
		row, err := s.Store.BeginImageOp(ctx, entry.ID, host.ID, entry.SpecHash, p.User.ID, viaKind(p.Session.Kind), at, until)
		var running *store.ImageOpRunning
		if errors.As(err, &running) || errors.Is(err, store.ErrConflict) {
			return &agentws.CallError{Code: "conflict", Msg: fmt.Sprintf(msgJustStarted, entry.Name, host.Name)}, nil
		}
		if err != nil {
			return nil, err
		}
		defer func() {
			_ = s.settle(func(c context.Context) error {
				return s.Store.ReleaseImageOp(c, row.ID)
			})
		}()
		if img, err := catalog.ParseStored(entry.ImageRaw); err == nil {
			forms = s.redactValues(ctx, projectID, entry.ID, img)
		}
	}
	project, err := s.Store.GetProject(ctx, projectID)
	if err != nil {
		return nil, err
	}
	spec := map[string]any{"project": project.Slug, "entry": entry.Name}
	res, callErr := s.Hub.ImageWithID(ctx, host, imageKind(action), spec, timeout, uuid.New())
	got := takeStatus(true, res, callErr, forms)
	if got.request {
		if got.code == "timeout" {
			s.auditImageOK(ctx, p, projectID, host, entry.Name, action, "timeout", nil, forms)
		} else {
			reason := got.reason
			if reason == "" {
				reason = got.msg
			}
			s.recordImageDeny(ctx, p, projectID, host, entry.Name, action, got.code, reason, got.cause, forms, true)
		}
		return &agentws.CallError{Code: got.code, Msg: got.msg}, nil
	}
	s.auditImageOK(ctx, p, projectID, host, entry.Name, action, got.outcome, nil, forms)
	if got.outcome != "succeeded" {
		return &agentws.CallError{Code: "error", Msg: "the host answered " + got.outcome}, nil
	}
	if entry.ID != uuid.Nil {
		s.entryRemoved(ctx, entry, host)
	}
	return nil, nil
}

// handleServiceRemove is POST /v1/projects/{id}/hosts/{host_id}/services/{entry}/remove
// (api-v1 v1.79): remove a deleted entry's leftover container from one host.
func (s *Server) handleServiceRemove(w http.ResponseWriter, r *http.Request) {
	p, projectID, ok := s.catalogProject(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, projectID, authz.CapProjectWrite); err != nil {
		s.deny(w, r, p, idPtr(projectID), nil, nil, audit.ActionCatalogRemove, err)
		return
	}
	if !s.projectChangeAllowed(w, r, p, audit.ActionCatalogRemove, projectID) {
		return
	}
	hostID, err := uuid.Parse(r.PathValue("host_id"))
	name := r.PathValue("entry")
	if err != nil || !catalog.ValidName(name) || strings.HasPrefix(name, store.BackupEntryPrefix) {
		writeCode(w, "not_found", "not found")
		return
	}
	var body struct {
		Key string `json:"idempotency_key"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if !catalog.ValidIdempotencyKey(body.Key) {
		writeCode(w, "bad_request", "invalid idempotency_key")
		return
	}
	host, prevOnly, code, msg, err := s.leftoverHost(r.Context(), projectID, hostID, name)
	if err != nil {
		s.fail(w, err)
		return
	}
	if code != "" {
		writeCode(w, code, msg)
		return
	}
	hash := leftoverRequestHash(projectID, host.ID, name)
	if !s.claimOrReplay(w, r, p.User.ID, body.Key, hash) {
		return
	}
	if p.Session.Kind == store.KindDelegated {
		what := "the container"
		if prevOnly {
			what = "the previous copy"
		}
		plan := "will stop and remove " + what + " of deleted entry " + planText(name) + " on " + planText(host.Name)
		if !prevOnly && removesPrev(host) {
			plan += "; its previous copy is removed too"
		}
		plan += "; its volumes are kept"
		s.storeLeftoverPlan(w, r, p, projectID, host.ID, name, body.Key, hash, plan)
		return
	}
	s.finishLeftover(w, r, p, projectID, host, name, body.Key)
}

// leftoverHost checks that name is a deleted entry whose container the
// host still reports, and that the project may deploy there. code is the
// refusal; host is set when code is "". After the entry is deleted the
// host reports the container as discovered, under the name Deploybot gave
// it (<project slug>-<entry>); the agent removes it only when its labels
// name this project and entry. prevOnly is a host that has only the entry's
// kept previous container, <project slug>-<entry>-prev (api-v1 v1.86): an
// agent without programs.remove_prev would answer success and leave it, so
// that is a refusal.
func (s *Server) leftoverHost(ctx context.Context, projectID, hostID uuid.UUID, name string) (host store.Host, prevOnly bool, code, msg string, err error) {
	refuse := func(code, msg string) (store.Host, bool, string, string, error) {
		return store.Host{}, false, code, msg, nil
	}
	fail := func(err error) (store.Host, bool, string, string, error) {
		return store.Host{}, false, "", "", err
	}
	_, err = s.Store.GetCatalogEntry(ctx, projectID, name)
	if err == nil {
		return refuse("conflict", "catalog entry "+name+" exists: remove its container with the catalog remove route (MCP remove_entry)")
	}
	if !errors.Is(err, store.ErrNotFound) {
		return fail(err)
	}
	notFound := "that host reports no Deploybot container of " + name + " in this project"
	level, err := s.Store.HostProjectAccess(ctx, projectID, hostID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && level != "deploy") {
		return refuse("not_found", notFound)
	}
	if err != nil {
		return fail(err)
	}
	project, err := s.Store.GetProject(ctx, projectID)
	if err != nil {
		return fail(err)
	}
	current := project.Slug + "-" + name
	for _, container := range []string{current, current + "-prev"} {
		hosts, err := s.Store.EntryContainerHosts(ctx, projectID, name, container)
		if err != nil {
			return fail(err)
		}
		for _, h := range hosts {
			if h.ID != hostID {
				continue
			}
			prevOnly := container != current
			if !prevOnly {
				if prevOnly, err = s.ownedPrev(ctx, projectID, hostID, name, current+"-prev"); err != nil {
					return fail(err)
				}
			}
			if prevOnly && !removesPrev(h) {
				return refuse("unsupported_agent", reasonNoRemovePrev)
			}
			return h, prevOnly, "", "", nil
		}
	}
	return refuse("not_found", notFound)
}

// ownedPrev reports that the entry's owned row on the host is its previous
// container. The agent reports that one only when the current container is
// gone, and the row stays owned until the first report after the delete.
func (s *Server) ownedPrev(ctx context.Context, projectID, hostID uuid.UUID, name, container string) (bool, error) {
	rows, err := s.Store.ListServices(ctx, hostID, []uuid.UUID{projectID}, s.now())
	if err != nil {
		return false, err
	}
	for _, r := range rows {
		if r.Source == "owned" && r.GoneAt == nil && r.CatalogEntry != nil && *r.CatalogEntry == name &&
			r.ContainerName != nil && *r.ContainerName == container {
			return true, nil
		}
	}
	return false, nil
}

func leftoverRequestHash(projectID, hostID uuid.UUID, name string) []byte {
	raw := `{"action":"remove_leftover"` +
		`,"entry":` + jsonQuote(name) +
		`,"host_id":` + jsonQuote(hostID.String()) +
		`,"project_id":` + jsonQuote(projectID.String()) + `}`
	return hashBytes(raw)
}

func (s *Server) storeLeftoverPlan(w http.ResponseWriter, r *http.Request, p principal, projectID, hostID uuid.UUID, name, key string, reqHash []byte, plan string) {
	plain, tokenHash, err := secret.NewToken()
	if err != nil {
		s.failClaimed(w, r, p.User.ID, key, err)
		return
	}
	now := s.now().UTC()
	expires := now.Add(store.ConfirmationTTL)
	row := store.CatalogWriteConfirmation{
		UserID: p.User.ID, ProjectID: projectID, Action: "remove_leftover", EntryName: name,
		RequestHash: reqHash, IdempotencyKey: key, CreatedAt: now, ExpiresAt: expires, HostID: &hostID,
	}
	if err := s.Store.PutCatalogWriteConfirmation(r.Context(), tokenHash, row); err != nil {
		s.failClaimed(w, r, p.User.ID, key, err)
		return
	}
	body := envelopeRaw("ok", "ok", map[string]any{
		"confirmation_id": plain,
		"plan":            plan,
		"expires_at":      expires.Format(time.RFC3339),
	})
	s.finishIdempotency(r.Context(), p.User.ID, key, http.StatusAccepted, body)
	s.auditOK(r.Context(), p, store.AuditRow{
		ProjectID: idPtr(projectID),
		HostID:    idPtr(hostID),
		Action:    audit.ActionCatalogWriteConfirmation,
		Detail:    map[string]any{"action": "remove_leftover", "name": name},
	})
	writeJSON(w, http.StatusAccepted, body)
}

// confirmLeftover runs a remove_leftover plan. The checks run again; a
// refusal before the host is asked leaves the plan unused.
func (s *Server) confirmLeftover(w http.ResponseWriter, r *http.Request, p principal, hash []byte, c store.CatalogWriteConfirmation) {
	if err := authz.Authorize(r.Context(), p.User.ID, c.ProjectID, authz.CapProjectWrite); err != nil {
		s.deny(w, r, p, idPtr(c.ProjectID), c.HostID, nil, audit.ActionCatalogRemove, err)
		return
	}
	if !s.projectChangeAllowed(w, r, p, audit.ActionCatalogRemove, c.ProjectID) {
		return
	}
	if c.HostID == nil {
		s.fail(w, errors.New("remove_leftover plan without host"))
		return
	}
	host, _, code, msg, err := s.leftoverHost(r.Context(), c.ProjectID, *c.HostID, c.EntryName)
	if err != nil {
		s.fail(w, err)
		return
	}
	if code == "" && !containersReady(host) {
		code, msg = "bad_request", reasonNoContainers
	}
	if code == "" && s.hostStatus(host) != "online" {
		code, msg = "unavailable", "host unavailable"
	}
	if code != "" {
		writeCode(w, code, msg)
		return
	}
	if err := s.Store.MarkCatalogWriteConfirmationUsed(r.Context(), hash, p.User.ID, s.now()); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.confirmationLost(w, p, func() (uuid.UUID, *time.Time, time.Time, error) {
				c, err := s.Store.GetCatalogWriteConfirmation(r.Context(), hash)
				return c.UserID, c.UsedAt, c.ExpiresAt, err
			})
			return
		}
		s.fail(w, err)
		return
	}
	s.finishLeftover(w, r, p, c.ProjectID, host, c.EntryName, c.IdempotencyKey)
}

// finishLeftover asks the host and stores the answer under the key.
func (s *Server) finishLeftover(w http.ResponseWriter, r *http.Request, p principal, projectID uuid.UUID, host store.Host, name, key string) {
	call, err := s.removeContainer(r.Context(), p, projectID, host, store.CatalogEntry{Name: name})
	if err != nil {
		s.imageFail(r.Context(), w, p.User.ID, key, err, nil)
		return
	}
	if call != nil {
		s.imageFail(r.Context(), w, p.User.ID, key, call, nil)
		return
	}
	s.imageDone(w, p.User.ID, key, map[string]any{"containers_removed": []containerRemoved{{HostID: host.ID, HostName: host.Name}}})
}

// removedNames is the audit detail: the host names, in order.
func removedNames(removed []containerRemoved) []string {
	names := make([]string, len(removed))
	for i, h := range removed {
		names[i] = h.HostName
	}
	return names
}
