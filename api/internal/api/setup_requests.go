package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/hostpolicy"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Setup requests (api-v1 v1.76, spec docs/spec-setup-requests.md): an agent
// proposes the steps that put a project on a host, and the person who asked
// approves them on the console page /setup/<id>. The proposal only adds:
// create the project, give it host access, assign it a domain name, add it
// and its images to the host's policy. Approve runs each ticked step
// through the step's own console route handler, as the approver, so the
// authorization, checks, refusals and audit rows are those of the route.
// Nothing stored is trusted because it was stored.

const (
	// maxSetupImages is the most image patterns one request may add.
	maxSetupImages = 8

	msgSetupNothing   = "nothing to set up: give at least one of project name, access, policy or domain"
	msgSetupProject   = "project needs exactly one of id or name"
	msgSetupNeedsHost = "access and policy need host_id"
	msgSetupImages    = "policy.images takes at most 8 image patterns"
	msgSetupUnverfied = "the domain is not verified; verify it on the Domains page first"
	msgSetupRunning   = "this request is being approved right now; reload in a minute"
	msgSetupNoProject = "the project was not created, so this step was skipped"
	msgSetupBadStep   = "steps must name steps of this request"
)

// setupRuns is the approvals in flight, by request hash, so one request
// is never approved twice at once (the API runs as one process, as for
// hostPolicyRuns).
type setupRuns struct {
	mu   sync.Mutex
	runs map[string]bool
}

func (s *setupRuns) begin(hash []byte) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := string(hash)
	if s.runs[key] {
		return false
	}
	if s.runs == nil {
		s.runs = map[string]bool{}
	}
	s.runs[key] = true
	return true
}

func (s *setupRuns) end(hash []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.runs, string(hash))
}

// setupStepView is one step of the SetupRequest object.
type setupStepView struct {
	Step      string         `json:"step"`
	State     string         `json:"state"`
	ErrorCode *string        `json:"error_code"`
	Message   *string        `json:"message"`
	Detail    map[string]any `json:"detail"`
	// Now is the state right now, on the page data only.
	Now map[string]any `json:"now,omitempty"`
}

// setupRequestView is the SetupRequest object.
type setupRequestView struct {
	State       string          `json:"state"`
	OrgID       uuid.UUID       `json:"org_id"`
	ProjectID   *uuid.UUID      `json:"project_id"`
	ProjectName string          `json:"project_name"`
	HostID      *uuid.UUID      `json:"host_id"`
	Reason      string          `json:"reason"`
	CreatedAt   time.Time       `json:"created_at"`
	ExpiresAt   time.Time       `json:"expires_at"`
	DoneAt      *time.Time      `json:"done_at"`
	Steps       []setupStepView `json:"steps"`
}

func (s *Server) viewSetupRequest(req store.SetupRequest) setupRequestView {
	v := setupRequestView{
		State: req.StateAt(s.now()), OrgID: req.OrgID, ProjectName: req.ProjectName, HostID: req.HostID,
		Reason: req.Reason, CreatedAt: req.CreatedAt.UTC(), ExpiresAt: req.ExpiresAt.UTC(),
		Steps: setupStepViews(req.Steps, req.ProjectSlug),
	}
	if req.ProjectID != uuid.Nil {
		v.ProjectID = idPtr(req.ProjectID)
	}
	if req.DoneAt != nil {
		t := req.DoneAt.UTC()
		v.DoneAt = &t
	}
	return v
}

func setupStepViews(steps []store.SetupStep, slug string) []setupStepView {
	out := make([]setupStepView, 0, len(steps))
	for _, st := range steps {
		v := setupStepView{Step: st.Step, State: st.State, Detail: setupStepDetail(st, slug)}
		if st.ErrorCode != "" {
			code := st.ErrorCode
			v.ErrorCode = &code
		}
		if st.Message != "" {
			msg := st.Message
			v.Message = &msg
		}
		out = append(out, v)
	}
	return out
}

// setupStepDetail repeats what the step asks for, and the snippet of a
// needs_root step. It never holds a secret: no step has one.
func setupStepDetail(st store.SetupStep, slug string) map[string]any {
	switch st.Step {
	case store.StepCreateProject:
		return map[string]any{"slug": slug}
	case store.StepHostAccess:
		return map[string]any{"level": st.Level}
	case store.StepDomain:
		return map[string]any{"domain_id": st.DomainID, "pattern": st.Pattern}
	case store.StepHostPolicy:
		d := map[string]any{"project": nil, "images": nonNilStrings(st.Images), "edge": st.Edge}
		if st.Project {
			d["project"] = slug
		}
		if st.Snippet != "" {
			d["snippet"] = st.Snippet
		}
		return d
	}
	return map[string]any{}
}

// setupBody is the create body.
type setupBody struct {
	Project *struct {
		ID   *string `json:"id"`
		Name *string `json:"name"`
	} `json:"project"`
	HostID *string `json:"host_id"`
	Access *string `json:"access"`
	Policy *struct {
		Project bool     `json:"project"`
		Images  []string `json:"images"`
		Edge    bool     `json:"edge"`
	} `json:"policy"`
	Domain *struct {
		DomainID string `json:"domain_id"`
		Pattern  string `json:"pattern"`
	} `json:"domain"`
	Reason *string `json:"reason"`
}

// handleSetupRequestCreate is POST /v1/orgs/{id}/setup-requests. It decides
// in its handler: a delegated session may call it, since it only stores a
// proposal and changes nothing else.
func (s *Server) handleSetupRequestCreate(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	orgID, _, ok := s.orgGate(w, r, p, orgNeedAdmin, audit.ActionSetupRequestCreate)
	if !ok {
		return
	}
	prefix, ok := consolePagePrefix(s.ConsoleOrigin, "/setup/")
	if !ok {
		writeCode(w, "unavailable", "the console address is not configured, so a setup link cannot be made")
		return
	}
	var body setupBody
	if !decodeJSON(w, r, &body) {
		return
	}
	req, ok := s.setupFromBody(w, r, p, orgID, body)
	if !ok {
		return
	}
	// Steps already true are returned as already; with nothing left, no
	// request is stored.
	s.markSetupAlready(r.Context(), &req)
	if !slices.ContainsFunc(req.Steps, func(st store.SetupStep) bool { return st.State == store.StepProposed }) {
		writeOK(w, http.StatusOK, map[string]any{
			"request_id": nil, "url": nil, "expires_at": nil, "steps": setupStepViews(req.Steps, req.ProjectSlug),
		})
		return
	}
	plain, hash, err := secret.NewToken()
	if err != nil {
		s.logger().Error("setup request id failed")
		writeCode(w, "error", "internal error")
		return
	}
	now := s.now()
	req.UserID, req.CreatedAt, req.ExpiresAt = p.User.ID, now, now.Add(store.SetupRequestTTL)
	switch err := s.Store.CreateSetupRequest(r.Context(), hash, req); {
	case errors.Is(err, store.ErrTooManySetupRequests):
		writeCode(w, "conflict", err.Error())
		return
	case err != nil:
		s.writeErr(w, err, false)
		return
	}
	names := make([]string, 0, len(req.Steps))
	for _, st := range req.Steps {
		if st.State == store.StepProposed {
			names = append(names, st.Step)
		}
	}
	row := store.AuditRow{
		OrgID:  idPtr(orgID),
		Action: audit.ActionSetupRequestCreate,
		Detail: map[string]any{"request": auditRequestRef(hash), "steps": names, "via": viaKind(p.Session.Kind)},
	}
	if req.ProjectID != uuid.Nil {
		row.ProjectID = idPtr(req.ProjectID)
	}
	row.HostID = req.HostID
	s.auditOK(context.WithoutCancel(r.Context()), p, row)
	writeOK(w, http.StatusCreated, map[string]any{
		"request_id": plain,
		"url":        prefix + plain,
		"expires_at": req.ExpiresAt.UTC(),
		"steps":      setupStepViews(req.Steps, req.ProjectSlug),
	})
}

// setupFromBody checks the body against the org and builds the proposal,
// every step proposed. ok is false when it has answered.
func (s *Server) setupFromBody(w http.ResponseWriter, r *http.Request, p principal, orgID uuid.UUID, body setupBody) (store.SetupRequest, bool) {
	ctx := r.Context()
	req := store.SetupRequest{OrgID: orgID}
	if body.Project == nil || (body.Project.ID == nil) == (body.Project.Name == nil) {
		writeCode(w, "bad_request", msgSetupProject)
		return req, false
	}
	create := body.Project.Name != nil
	if create {
		name, ok := cleanName(w, *body.Project.Name)
		if !ok {
			return req, false
		}
		slug := store.Slug(name)
		if slug == reservedProjectSlug {
			writeCode(w, "bad_request", msgReservedProject)
			return req, false
		}
		taken, err := s.orgHasSlug(ctx, orgID, p.User.ID, slug)
		if err != nil {
			s.fail(w, err)
			return req, false
		}
		if taken {
			writeCode(w, "conflict", "the org already has a project "+slug+"; propose it by id")
			return req, false
		}
		req.ProjectName, req.ProjectSlug = name, slug
		req.Steps = append(req.Steps, store.SetupStep{Step: store.StepCreateProject})
	} else {
		id, err := uuid.Parse(*body.Project.ID)
		if err != nil {
			writeCode(w, "bad_request", "invalid project id")
			return req, false
		}
		proj, err := s.Store.GetProject(ctx, id)
		if errors.Is(err, store.ErrNotFound) || (err == nil && proj.OrgID != orgID) {
			writeCode(w, "not_found", "not found")
			return req, false
		}
		if err != nil {
			s.fail(w, err)
			return req, false
		}
		req.ProjectID, req.ProjectName, req.ProjectSlug = proj.ID, proj.Name, proj.Slug
	}
	if body.HostID != nil {
		id, err := uuid.Parse(*body.HostID)
		if err != nil {
			writeCode(w, "bad_request", "invalid host_id")
			return req, false
		}
		host, err := s.Store.GetHost(ctx, id)
		if errors.Is(err, store.ErrNotFound) || (err == nil && (host.OrgID != orgID || host.RevokedAt != nil)) {
			writeCode(w, "not_found", "not found")
			return req, false
		}
		if err != nil {
			s.fail(w, err)
			return req, false
		}
		req.HostID = idPtr(host.ID)
	}
	if (body.Access != nil || body.Policy != nil) && req.HostID == nil {
		writeCode(w, "bad_request", msgSetupNeedsHost)
		return req, false
	}
	if body.Access != nil {
		if !store.ValidAccessLevel(*body.Access) {
			writeCode(w, "bad_request", "invalid access; use deploy or metrics")
			return req, false
		}
		req.Steps = append(req.Steps, store.SetupStep{Step: store.StepHostAccess, Level: *body.Access})
	}
	if body.Domain != nil {
		id, err := uuid.Parse(body.Domain.DomainID)
		if err != nil {
			writeCode(w, "bad_request", "invalid domain_id")
			return req, false
		}
		d, err := s.Store.GetOrgDomain(ctx, orgID, id)
		if err != nil {
			s.fail(w, err)
			return req, false
		}
		if d.Status != store.DomainVerified {
			writeCode(w, "bad_request", msgSetupUnverfied)
			return req, false
		}
		if !store.ValidPattern(d.Name, body.Domain.Pattern) {
			writeCode(w, "bad_request", msgAssignShape)
			return req, false
		}
		req.Steps = append(req.Steps, store.SetupStep{Step: store.StepDomain, DomainID: idPtr(d.ID), Pattern: body.Domain.Pattern})
	}
	if body.Policy != nil {
		pol := body.Policy
		if len(pol.Images) > maxSetupImages {
			writeCode(w, "bad_request", msgSetupImages)
			return req, false
		}
		images := append([]string{}, pol.Images...)
		if msg := hostpolicy.Check(hostpolicy.Policy{Images: images, Projects: []string{}}); msg != "" {
			writeCode(w, "bad_request", msg)
			return req, false
		}
		if pol.Project && !hostpolicy.ValidProject(req.ProjectSlug) {
			writeCode(w, "bad_request", "the project slug "+req.ProjectSlug+" cannot be named in a host policy")
			return req, false
		}
		if pol.Project || pol.Edge || len(images) > 0 {
			req.Steps = append(req.Steps, store.SetupStep{Step: store.StepHostPolicy, Project: pol.Project, Images: images, Edge: pol.Edge})
		}
	}
	reason := ""
	if body.Reason != nil {
		reason = *body.Reason
	}
	if !reasonOK(reason) {
		writeCode(w, "bad_request", msgReason)
		return req, false
	}
	req.Reason = reason
	// Creating a project alone is a step too; a project by id needs another.
	if len(req.Steps) == 0 {
		writeCode(w, "bad_request", msgSetupNothing)
		return req, false
	}
	for i := range req.Steps {
		req.Steps[i].State = store.StepProposed
	}
	return req, true
}

// orgHasSlug reports whether a live project of the org has slug.
func (s *Server) orgHasSlug(ctx context.Context, orgID, userID uuid.UUID, slug string) (bool, error) {
	projects, err := s.Store.ListOrgProjects(ctx, orgID, userID)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(projects, func(p store.Project) bool { return p.Slug == slug }), nil
}

// markSetupAlready turns proposed steps that are already true into already.
// A step it cannot read stays proposed; approve reads it again.
func (s *Server) markSetupAlready(ctx context.Context, req *store.SetupRequest) {
	if req.ProjectID == uuid.Nil {
		return
	}
	var host store.Host
	if req.HostID != nil {
		h, err := s.Store.GetHost(ctx, *req.HostID)
		if err != nil {
			return
		}
		host = h
	}
	for i := range req.Steps {
		st := &req.Steps[i]
		if st.State != store.StepProposed {
			continue
		}
		switch st.Step {
		case store.StepHostAccess:
			if level, err := s.currentAccess(ctx, host.ID, req.ProjectID); err == nil && accessCovers(level, st.Level) {
				st.State = store.StepAlready
			}
		case store.StepDomain:
			if d, err := s.Store.GetOrgDomain(ctx, req.OrgID, *st.DomainID); err == nil && hasAssignment(d, req.ProjectID, st.Pattern) {
				st.State = store.StepAlready
			}
		case store.StepHostPolicy:
			if cur, managed := currentPolicy(host); managed && policyAdd(cur, *st, req.ProjectSlug).Empty() {
				st.State = store.StepAlready
			}
		}
	}
}

// currentAccess is the project's access level on the host, or "".
func (s *Server) currentAccess(ctx context.Context, hostID, projectID uuid.UUID) (string, error) {
	rows, err := s.Store.ListHostAccess(ctx, hostID)
	if err != nil {
		return "", err
	}
	for _, a := range rows {
		if a.ProjectID == projectID {
			return a.Level, nil
		}
	}
	return "", nil
}

// accessCovers: deploy covers metrics, so a request never lowers access.
func accessCovers(current, want string) bool {
	return current == "deploy" || (current != "" && current == want)
}

func hasAssignment(d store.OrgDomain, projectID uuid.UUID, pattern string) bool {
	return slices.ContainsFunc(d.Assignments, func(a store.DomainAssignment) bool {
		return a.ProjectID == projectID && a.Pattern == pattern
	})
}

// policyNext is the host's policy with what the step adds; it removes
// nothing and never turns the edge off.
func policyNext(cur hostpolicy.Policy, st store.SetupStep, slug string) hostpolicy.Policy {
	next := hostpolicy.Policy{
		Edge:     cur.Edge || st.Edge,
		Images:   append([]string{}, cur.Images...),
		Projects: append([]string{}, cur.Projects...),
	}
	for _, img := range st.Images {
		if !slices.Contains(next.Images, img) {
			next.Images = append(next.Images, img)
		}
	}
	if st.Project && slug != "" && !slices.Contains(next.Projects, slug) {
		next.Projects = append(next.Projects, slug)
	}
	return next
}

// policyAdd is the change the step would make to cur.
func policyAdd(cur hostpolicy.Policy, st store.SetupStep, slug string) hostpolicy.Change {
	return hostpolicy.Diff(cur, policyNext(cur, st, slug))
}

// setupSnippet is the runner.toml lines the host's root adds when the
// console may not change the host's policy (needs_root).
func setupSnippet(st store.SetupStep, slug string) string {
	var b strings.Builder
	b.WriteString("# Add to /etc/bot-agent/runner.toml, keeping the entries already there, then restart bot-agent.\n")
	if len(st.Images) > 0 {
		quoted := make([]string, len(st.Images))
		for i, img := range st.Images {
			quoted[i] = fmt.Sprintf("%q", img)
		}
		fmt.Fprintf(&b, "images = [%s]\n", strings.Join(quoted, ", "))
	}
	if st.Project {
		fmt.Fprintf(&b, "projects = [%q]\n", slug)
	}
	if st.Edge {
		b.WriteString("edge = true\n")
	}
	return b.String()
}

// widePattern is an image pattern with a wildcard or with no owner below
// the registry (ghcr.io/app): the page warns about it.
func widePattern(p string) bool {
	_, rest, _ := strings.Cut(p, "/")
	return strings.Contains(p, "*") || !strings.Contains(rest, "/")
}

// ownSetup is the caller's own setup request.
type ownSetup struct {
	p    principal
	hash []byte
	req  store.SetupRequest
}

// loadOwnSetup reads the caller's own request ({request_id} route), while
// the caller is still owner or admin of its org. consoleOnly routes also
// take a handle. An unknown or malformed id, another user's request, or a
// creator who lost the role all get not_found.
func (s *Server) loadOwnSetup(w http.ResponseWriter, r *http.Request, consoleOnly bool) (ownSetup, bool) {
	var out ownSetup
	p, ok := s.require(w, r)
	if !ok || (consoleOnly && !requireConsole(w, p)) {
		return out, false
	}
	hash, ok := requestHash(r.PathValue("request_id"), consoleOnly)
	if !ok {
		writeCode(w, "not_found", "not found")
		return out, false
	}
	req, err := s.Store.GetSetupRequest(r.Context(), hash)
	if errors.Is(err, store.ErrNotFound) || (err == nil && req.UserID != p.User.ID) {
		writeCode(w, "not_found", "not found")
		return out, false
	}
	if err != nil {
		s.writeErr(w, err, false)
		return out, false
	}
	role, err := s.Store.OrgRole(r.Context(), req.OrgID, p.User.ID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !store.OrgAdmin(role)) {
		writeCode(w, "not_found", "not found")
		return out, false
	}
	if err != nil {
		s.fail(w, err)
		return out, false
	}
	return ownSetup{p: p, hash: hash, req: req}, true
}

// handleSetupRequestGet is GET /v1/setup-requests/{request_id}: the stored
// request, console or delegated. It contacts no host.
func (s *Server) handleSetupRequestGet(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnSetup(w, r, false)
	if !ok {
		return
	}
	writeOK(w, http.StatusOK, s.viewSetupRequest(own.req))
}

// setupHostView is the host on the page data.
type setupHostView struct {
	ID           uuid.UUID `json:"id"`
	Name         string    `json:"name"`
	Status       string    `json:"status"`
	AgentVersion string    `json:"agent_version"`
}

// handleSetupRequestPage is GET /v1/setup-requests/{request_id}/page: the
// request with, per step, the state right now. Console only.
func (s *Server) handleSetupRequestPage(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnSetup(w, r, true)
	if !ok {
		return
	}
	ctx, req := r.Context(), own.req
	org, err := s.Store.GetOrg(ctx, req.OrgID)
	if err != nil {
		s.fail(w, err)
		return
	}
	view := s.viewSetupRequest(req)
	var host *store.Host
	var hostView *setupHostView
	if req.HostID != nil {
		h, err := s.Store.GetHost(ctx, *req.HostID)
		if err != nil {
			s.fail(w, err)
			return
		}
		host = &h
		hostView = &setupHostView{ID: h.ID, Name: h.Name, Status: s.hostStatus(h), AgentVersion: h.AgentVersion}
	}
	for i, st := range req.Steps {
		now, err := s.setupNow(ctx, own.p, req, st, host)
		if err != nil {
			s.fail(w, err)
			return
		}
		view.Steps[i].Now = now
	}
	writeOK(w, http.StatusOK, struct {
		setupRequestView
		OrgName     string         `json:"org_name"`
		ProjectSlug string         `json:"project_slug"`
		Host        *setupHostView `json:"host"`
	}{view, org.Name, req.ProjectSlug, hostView})
}

// setupNow is one step against the state right now, for the page: can_run
// (false with a reason when the step cannot run now) and what it changes.
func (s *Server) setupNow(ctx context.Context, p principal, req store.SetupRequest, st store.SetupStep, host *store.Host) (map[string]any, error) {
	now := map[string]any{"can_run": true}
	cannot := func(reason string) { now["can_run"], now["reason"] = false, reason }
	switch st.Step {
	case store.StepCreateProject:
		if req.ProjectID == uuid.Nil {
			taken, err := s.orgHasSlug(ctx, req.OrgID, p.User.ID, req.ProjectSlug)
			if err != nil {
				return nil, err
			}
			if taken {
				cannot("the org already has a project " + req.ProjectSlug)
			}
		}
	case store.StepHostAccess:
		level := ""
		if req.ProjectID != uuid.Nil {
			l, err := s.currentAccess(ctx, host.ID, req.ProjectID)
			if err != nil {
				return nil, err
			}
			level = l
		}
		now["current_level"] = nilIfEmpty(level)
		if host.RevokedAt != nil {
			cannot(host.Name + " was removed")
		}
	case store.StepDomain:
		d, err := s.Store.GetOrgDomain(ctx, req.OrgID, *st.DomainID)
		if errors.Is(err, store.ErrNotFound) {
			cannot("the domain was removed")
			break
		}
		if err != nil {
			return nil, err
		}
		rows := make([]map[string]string, 0, len(d.Assignments))
		for _, a := range d.Assignments {
			rows = append(rows, map[string]string{"project_name": a.ProjectName, "pattern": a.Pattern})
		}
		now["domain"] = d.Name
		now["name"] = store.PatternName(d.Name, st.Pattern)
		now["rows"] = rows
		if d.Status != store.DomainVerified {
			cannot("the domain is not verified")
		}
	case store.StepHostPolicy:
		cur, managed := currentPolicy(*host)
		next := policyNext(cur, st, req.ProjectSlug)
		change := hostpolicy.Diff(cur, next)
		wide := []string{}
		for _, img := range st.Images {
			if widePattern(img) {
				wide = append(wide, img)
			}
		}
		now["managed"] = managed
		now["current"] = cur
		now["adds"] = map[string]any{
			"images": nonNilStrings(change.ImagesAdded), "projects": nonNilStrings(change.ProjectsAdded),
			"edge": !change.EdgeFrom && change.EdgeTo,
		}
		now["wide"] = wide
		switch run, running := s.hostPolicies.get(host.ID); {
		case s.hostStatus(*host) != "online" || host.RevokedAt != nil:
			cannot(host.Name + " is offline")
		case !managed:
			now["snippet"] = setupSnippet(st, req.ProjectSlug)
			cannot("the host's root has not let the console change its policy")
		case running && run.State == policyRunning:
			cannot("a policy change on " + host.Name + " is running; try again in a few minutes")
		}
	}
	return now, nil
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// handleSetupRequestApprove is POST /v1/setup-requests/{request_id}/approve
// {"steps":[...]}: run the ticked steps in order, as the caller. A failed
// step stops the run and the request stays pending for another try; steps
// done are never run twice. Console only.
func (s *Server) handleSetupRequestApprove(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnSetup(w, r, true)
	if !ok {
		return
	}
	if !s.requestOpen(w, own.req.RequestMeta) {
		return
	}
	var body struct {
		Steps []string `json:"steps"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	ticked := map[string]bool{}
	for _, name := range body.Steps {
		if !slices.ContainsFunc(own.req.Steps, func(st store.SetupStep) bool { return st.Step == name }) {
			writeCode(w, "bad_request", msgSetupBadStep)
			return
		}
		ticked[name] = true
	}
	if !s.setupRuns.begin(own.hash) {
		writeCode(w, "conflict", msgSetupRunning)
		return
	}
	defer s.setupRuns.end(own.hash)
	// Read again under the run guard: an approval that just finished may
	// have moved it on.
	req, err := s.Store.GetSetupRequest(r.Context(), own.hash)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	if !s.requestOpen(w, req.RequestMeta) {
		return
	}
	ref := auditRequestRef(own.hash)
	ctx := audit.WithSetupRequest(context.WithoutCancel(r.Context()), ref)
	stopped := false
	for i := range req.Steps {
		st := &req.Steps[i]
		if st.State != store.StepProposed && st.State != store.StepFailed {
			continue
		}
		if stopped {
			continue
		}
		switch {
		case !ticked[st.Step]:
			st.State, st.ErrorCode, st.Message = store.StepSkipped, "", ""
		case st.Step != store.StepCreateProject && req.ProjectID == uuid.Nil:
			st.State, st.ErrorCode, st.Message = store.StepSkipped, "", msgSetupNoProject
		default:
			s.runSetupStep(ctx, &req, st)
			if st.State == store.StepFailed {
				stopped = true
				break
			}
			// Keep each step's result as soon as it has run: a save that
			// fails later must not lose a created project (a retry would
			// then fail on the taken slug). If it cannot be kept, stop.
			if err := s.Store.SaveSetupRequest(ctx, own.hash, own.p.User.ID, req.ProjectID, req.Steps, false, s.now()); err != nil {
				s.writeErr(w, err, false)
				return
			}
		}
	}
	approved := !slices.ContainsFunc(req.Steps, func(st store.SetupStep) bool {
		return st.State == store.StepProposed || st.State == store.StepFailed
	})
	at := s.now()
	if err := s.Store.SaveSetupRequest(ctx, own.hash, own.p.User.ID, req.ProjectID, req.Steps, approved, at); err != nil {
		s.writeErr(w, err, false)
		return
	}
	results := make([]map[string]string, 0, len(req.Steps))
	for _, st := range req.Steps {
		results = append(results, map[string]string{"step": st.Step, "state": st.State})
	}
	row := store.AuditRow{
		OrgID:  idPtr(req.OrgID),
		HostID: req.HostID,
		Action: audit.ActionSetupRequestApprove,
		Detail: map[string]any{"request": ref, "steps": results},
	}
	if req.ProjectID != uuid.Nil {
		row.ProjectID = idPtr(req.ProjectID)
	}
	s.auditOK(context.WithoutCancel(r.Context()), own.p, row)
	if approved {
		req.State, req.DoneAt = store.RequestApproved, &at
	}
	writeOK(w, http.StatusOK, s.viewSetupRequest(req))
}

// handleSetupRequestDecline is POST /v1/setup-requests/{request_id}/decline.
// Console only.
func (s *Server) handleSetupRequestDecline(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnSetup(w, r, true)
	if !ok {
		return
	}
	if !s.requestOpen(w, own.req.RequestMeta) {
		return
	}
	// Not while an approval of this request runs: its steps would still
	// run, and the request would read declined although they made changes.
	if !s.setupRuns.begin(own.hash) {
		writeCode(w, "conflict", msgSetupRunning)
		return
	}
	defer s.setupRuns.end(own.hash)
	err := s.Store.DeclineSetupRequest(r.Context(), own.hash, own.p.User.ID, s.now())
	if !s.requestWriteErr(w, err, "") {
		return
	}
	row := store.AuditRow{
		OrgID:  idPtr(own.req.OrgID),
		Action: audit.ActionSetupRequestDecline,
		Detail: map[string]any{"request": auditRequestRef(own.hash)},
	}
	if own.req.ProjectID != uuid.Nil {
		row.ProjectID = idPtr(own.req.ProjectID)
	}
	s.auditOK(context.WithoutCancel(r.Context()), own.p, row)
	writeOK(w, http.StatusOK, nil)
}

// runSetupStep runs one step and records its result on st. It reads the
// state now and calls the step's own console route handler.
func (s *Server) runSetupStep(ctx context.Context, req *store.SetupRequest, st *store.SetupStep) {
	st.ErrorCode, st.Message, st.Snippet = "", "", ""
	fail := func(code, msg string) { st.State, st.ErrorCode, st.Message = store.StepFailed, code, msg }
	readErr := func(err error) {
		if errors.Is(err, store.ErrNotFound) {
			fail("not_found", "not found")
			return
		}
		s.logErr(err)
		fail("error", "internal error")
	}
	switch st.Step {
	case store.StepCreateProject:
		p, _ := principalFrom(ctx)
		taken, err := s.orgHasSlug(ctx, req.OrgID, p.User.ID, req.ProjectSlug)
		if err != nil {
			readErr(err)
			return
		}
		if taken {
			fail("conflict", "the org already has a project "+req.ProjectSlug)
			return
		}
		var proj store.Project
		code, msg := s.callRoute(ctx, (*Server).handleOrgProjectCreate, http.MethodPost,
			map[string]string{"id": req.OrgID.String()}, map[string]any{"name": req.ProjectName}, &proj)
		if code != "ok" {
			fail(code, msg)
			return
		}
		req.ProjectID, req.ProjectSlug = proj.ID, proj.Slug
		st.State = store.StepDone
	case store.StepHostAccess:
		level, err := s.currentAccess(ctx, *req.HostID, req.ProjectID)
		if err != nil {
			readErr(err)
			return
		}
		if accessCovers(level, st.Level) {
			st.State = store.StepAlready
			return
		}
		code, msg := s.callRoute(ctx, (*Server).handleAccessPut, http.MethodPut,
			map[string]string{"id": req.HostID.String(), "project_id": req.ProjectID.String()},
			map[string]any{"level": st.Level}, nil)
		if code != "ok" {
			fail(code, msg)
			return
		}
		st.State = store.StepDone
	case store.StepDomain:
		d, err := s.Store.GetOrgDomain(ctx, req.OrgID, *st.DomainID)
		if err != nil {
			readErr(err)
			return
		}
		if hasAssignment(d, req.ProjectID, st.Pattern) {
			st.State = store.StepAlready
			return
		}
		if d.Status != store.DomainVerified {
			fail("bad_request", msgSetupUnverfied)
			return
		}
		rows := make([]map[string]string, 0, len(d.Assignments)+1)
		for _, a := range d.Assignments {
			rows = append(rows, map[string]string{"project_id": a.ProjectID.String(), "pattern": a.Pattern})
		}
		rows = append(rows, map[string]string{"project_id": req.ProjectID.String(), "pattern": st.Pattern})
		code, msg := s.callRoute(ctx, (*Server).handleDomainAssign, http.MethodPut,
			map[string]string{"id": req.OrgID.String(), "domain_id": d.ID.String()},
			map[string]any{"assignments": rows}, nil)
		if code != "ok" {
			fail(code, msg)
			return
		}
		st.State = store.StepDone
	case store.StepHostPolicy:
		host, err := s.Store.GetHost(ctx, *req.HostID)
		if err != nil {
			readErr(err)
			return
		}
		cur, managed := currentPolicy(host)
		switch {
		case host.RevokedAt != nil || s.hostStatus(host) != "online":
			fail("host_offline", host.Name+" is offline")
			return
		case !managed:
			st.State, st.Snippet = store.StepNeedsRoot, setupSnippet(*st, req.ProjectSlug)
			st.Message = msgPolicyNotManaged
			return
		}
		next := policyNext(cur, *st, req.ProjectSlug)
		if hostpolicy.Diff(cur, next).Empty() {
			st.State = store.StepAlready
			return
		}
		code, msg := s.callRoute(ctx, (*Server).handleHostPolicyApply, http.MethodPost,
			map[string]string{"id": req.OrgID.String(), "host_id": host.ID.String()},
			map[string]any{"base_hash": host.Programs.PolicyHash, "edge": next.Edge, "images": next.Images, "projects": next.Projects}, nil)
		if code != "ok" {
			fail(code, msg)
			return
		}
		st.State = store.StepDone
	}
}

// callRoute runs a console route handler in this process, as the principal
// on ctx, with the path values and JSON body given, and returns the answer
// envelope's code and message. A payload is decoded into out when out is
// not nil and the code is ok.
func (s *Server) callRoute(ctx context.Context, h func(*Server, http.ResponseWriter, *http.Request), method string, path map[string]string, body any, out any) (string, string) {
	raw, err := json.Marshal(body)
	if err != nil {
		return "error", "internal error"
	}
	r, err := http.NewRequestWithContext(ctx, method, "/", bytes.NewReader(raw))
	if err != nil {
		return "error", "internal error"
	}
	r.Header.Set("Content-Type", "application/json")
	for k, v := range path {
		r.SetPathValue(k, v)
	}
	w := &captureWriter{header: http.Header{}}
	h(s, w, r)
	var env struct {
		Code    string          `json:"code"`
		Msg     string          `json:"msg"`
		Payload json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(w.body.Bytes(), &env) != nil || env.Code == "" {
		return "error", "internal error"
	}
	if env.Code == "ok" && out != nil && json.Unmarshal(env.Payload, out) != nil {
		return "error", "internal error"
	}
	return env.Code, env.Msg
}

// captureWriter keeps a handler's answer for callRoute.
type captureWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (c *captureWriter) Header() http.Header { return c.header }

func (c *captureWriter) Write(b []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	return c.body.Write(b)
}

func (c *captureWriter) WriteHeader(status int) {
	if c.status == 0 {
		c.status = status
	}
}
