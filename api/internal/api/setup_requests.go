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
// Nothing stored is trusted because it was stored. Since api-v1 v1.100 one
// request can cover up to 16 projects (docs/spec-mcp-create-org-project.md):
// every project's own steps, then one policy change for all of them. Since
// v1.105 it can cover up to 16 hosts (docs/spec-setup-several-hosts.md): the
// access and the policy change are then steps of each host, and a step that
// fails holds back only its own host. Since v1.111 the last step of a host
// can turn its edge on (setup_edge.go).

const (
	// maxSetupImages is the most image patterns one request may add.
	maxSetupImages = 8

	msgSetupNothing   = "nothing to set up: give at least one of project name, access, policy or domain"
	msgSetupProject   = "project needs exactly one of id or name"
	msgSetupProjects  = "give either project or projects, a list of 1 to 16 projects"
	msgSetupPatterns  = "with projects, domain takes domain_id only and each project its own domain pattern; with project, the pattern goes in domain"
	msgSetupNoPattern = "with projects, domain needs a domain pattern on at least one project"
	msgSetupNeedsHost = "access, policy and edge_on need host_id or hosts"
	msgSetupHosts     = "give either host_id or hosts, a list of 1 to 16 host ids"
	msgSetupPairs     = "at most 32 project and host pairs in one request"
	msgSetupHostGone  = "this host was removed"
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
	// ID names the step in the approve body.
	ID   string `json:"id"`
	Step string `json:"step"`
	// Project is the key of the step's project, null for the policy step of
	// a request for several.
	Project *string `json:"project"`
	// Host is the id of the step's host, in a request for several hosts only.
	Host      *uuid.UUID     `json:"host,omitempty"`
	State     string         `json:"state"`
	ErrorCode *string        `json:"error_code"`
	Message   *string        `json:"message"`
	Detail    map[string]any `json:"detail"`
	// Now is the state right now, on the page data only.
	Now map[string]any `json:"now,omitempty"`
}

// setupProjectView is one project of the SetupRequest object. ProjectID is
// null until the project exists. Key is the slug that was proposed, as in the
// step ids; Slug is the one the project has or would get.
type setupProjectView struct {
	Key       string     `json:"key"`
	ProjectID *uuid.UUID `json:"project_id"`
	Name      string     `json:"name"`
	Slug      string     `json:"slug"`
}

// setupHostRef is one host of the SetupRequest object, with its name when the
// request was made.
type setupHostRef struct {
	HostID uuid.UUID `json:"host_id"`
	Name   string    `json:"name"`
}

// setupRequestView is the SetupRequest object. With several projects
// project_id is null and project_name is empty. With several hosts host_id is
// null, and only then are there hosts.
type setupRequestView struct {
	State       string             `json:"state"`
	OrgID       uuid.UUID          `json:"org_id"`
	ProjectID   *uuid.UUID         `json:"project_id"`
	ProjectName string             `json:"project_name"`
	Projects    []setupProjectView `json:"projects"`
	HostID      *uuid.UUID         `json:"host_id"`
	Hosts       []setupHostRef     `json:"hosts,omitempty"`
	Reason      string             `json:"reason"`
	CreatedAt   time.Time          `json:"created_at"`
	ExpiresAt   time.Time          `json:"expires_at"`
	DoneAt      *time.Time         `json:"done_at"`
	Steps       []setupStepView    `json:"steps"`
}

func (s *Server) viewSetupRequest(ctx context.Context, req store.SetupRequest) setupRequestView {
	v := setupRequestView{
		State: req.StateAt(s.now()), OrgID: req.OrgID, HostID: req.HostID,
		Reason: req.Reason, CreatedAt: req.CreatedAt.UTC(), ExpiresAt: req.ExpiresAt.UTC(),
		Steps: s.setupStepViews(ctx, &req),
	}
	for _, proj := range req.Projects {
		pv := setupProjectView{Key: proj.StepKey(), Name: proj.Name, Slug: proj.Slug}
		if proj.ID != uuid.Nil {
			pv.ProjectID = idPtr(proj.ID)
		}
		v.Projects = append(v.Projects, pv)
	}
	if len(v.Projects) == 1 {
		v.ProjectID, v.ProjectName = v.Projects[0].ProjectID, v.Projects[0].Name
	}
	for _, h := range req.Hosts {
		v.Hosts = append(v.Hosts, setupHostRef{HostID: h.ID, Name: h.Name})
	}
	if req.DoneAt != nil {
		t := req.DoneAt.UTC()
		v.DoneAt = &t
	}
	return v
}

func (s *Server) setupStepViews(ctx context.Context, req *store.SetupRequest) []setupStepView {
	out := make([]setupStepView, 0, len(req.Steps))
	for _, st := range req.Steps {
		v := setupStepView{ID: req.StepID(st), Step: st.Step, Host: st.HostID, State: st.State, Detail: setupStepDetail(req, st)}
		if st.Step == store.StepHostEdge {
			v.Detail["edge"] = s.setupEdgeState(ctx, req, st)
		}
		if proj := req.StepProject(st); proj != nil {
			key := proj.StepKey()
			v.Project = &key
		}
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
// needs_root step. It never holds a secret: no step has one. The policy
// step names its project, or its projects in a request for several.
func setupStepDetail(req *store.SetupRequest, st store.SetupStep) map[string]any {
	switch st.Step {
	case store.StepCreateProject:
		return map[string]any{"slug": req.StepProject(st).Slug}
	case store.StepHostAccess:
		return map[string]any{"level": st.Level}
	case store.StepDomain:
		return map[string]any{"domain_id": st.DomainID, "pattern": st.Pattern}
	case store.StepHostPolicy:
		d := map[string]any{"project": nil, "images": nonNilStrings(st.Images), "edge": st.Edge}
		slugs := policySlugs(req, st)
		if len(req.Projects) > 1 {
			d["projects"] = nonNilStrings(slugs)
		} else if len(slugs) == 1 {
			d["project"] = slugs[0]
		}
		if st.Snippet != "" {
			d["snippet"] = st.Snippet
		}
		return d
	}
	return map[string]any{}
}

// policySlugs is the project slugs a host_policy step adds: every project
// of the request, less those left out because their create step was
// unticked.
func policySlugs(req *store.SetupRequest, st store.SetupStep) []string {
	if !st.Project {
		return nil
	}
	skipped := map[int]bool{}
	for _, other := range req.Steps {
		if other.Step == store.StepCreateProject && other.State == store.StepSkipped {
			skipped[other.ProjectNo] = true
		}
	}
	var slugs []string
	for i, proj := range req.Projects {
		if !skipped[i+1] || len(req.Projects) == 1 {
			slugs = append(slugs, proj.Slug)
		}
	}
	return slugs
}

// setupProjectBody is one project of the create body: a project of the org
// by id, or one to create by name. Domain is its name on the shared domain,
// in projects only.
type setupProjectBody struct {
	ID     *string `json:"id"`
	Name   *string `json:"name"`
	Domain *struct {
		Pattern string `json:"pattern"`
	} `json:"domain"`
}

// setupPolicyBody is what the create body adds to the policy of its hosts.
type setupPolicyBody struct {
	Project bool     `json:"project"`
	Images  []string `json:"images"`
	Edge    bool     `json:"edge"`
}

// setupBody is the create body. It has project or projects, and host_id or
// hosts or neither.
type setupBody struct {
	Project  *setupProjectBody   `json:"project"`
	Projects *[]setupProjectBody `json:"projects"`
	HostID   *string             `json:"host_id"`
	Hosts    *[]string           `json:"hosts"`
	Access   *string             `json:"access"`
	Policy   *setupPolicyBody    `json:"policy"`
	// EdgeOn also asks for policy.edge: the edge cannot start without it.
	EdgeOn bool `json:"edge_on"`
	Domain *struct {
		DomainID string  `json:"domain_id"`
		Pattern  *string `json:"pattern"`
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
			"request_id": nil, "url": nil, "expires_at": nil, "steps": s.setupStepViews(r.Context(), &req),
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
	req.UserID, req.CreatedAt, req.ExpiresAt, req.Via = p.User.ID, now, now.Add(store.SetupRequestTTL), viaKind(p.Session.Kind)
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
			names = append(names, req.StepID(st))
		}
	}
	row := store.AuditRow{
		OrgID:  idPtr(orgID),
		Action: audit.ActionSetupRequestCreate,
		Detail: map[string]any{"request": auditRequestRef(hash), "steps": names, "via": viaKind(p.Session.Kind)},
	}
	row.ProjectID = setupAuditProject(req)
	setupAuditHosts(&row, req)
	s.auditOK(context.WithoutCancel(r.Context()), p, row)
	writeOK(w, http.StatusCreated, map[string]any{
		"request_id": plain,
		"url":        prefix + plain,
		"expires_at": req.ExpiresAt.UTC(),
		"steps":      s.setupStepViews(r.Context(), &req),
	})
}

// setupAuditProject is the project of a request for one, once it exists.
func setupAuditProject(req store.SetupRequest) *uuid.UUID {
	if len(req.Projects) != 1 || req.Projects[0].ID == uuid.Nil {
		return nil
	}
	return idPtr(req.Projects[0].ID)
}

// setupAuditHosts names the request's host on the row, or every host in its
// detail when there are several.
func setupAuditHosts(row *store.AuditRow, req store.SetupRequest) {
	row.HostID = req.HostID
	if len(req.Hosts) > 0 {
		row.Detail["hosts"] = req.SubjectHosts()
	}
}

// setupHosts checks the hosts of the body against the org: none, one or
// several live ones. ok is false when it has answered.
func (s *Server) setupHosts(w http.ResponseWriter, r *http.Request, orgID uuid.UUID, body setupBody) ([]store.Host, bool) {
	var ids []string
	switch {
	case body.HostID != nil && body.Hosts != nil,
		body.Hosts != nil && (len(*body.Hosts) < 1 || len(*body.Hosts) > store.MaxSetupHosts):
		writeCode(w, "bad_request", msgSetupHosts)
		return nil, false
	case body.HostID != nil:
		ids = []string{*body.HostID}
	case body.Hosts != nil:
		ids = *body.Hosts
	}
	out := make([]store.Host, 0, len(ids))
	for _, raw := range ids {
		id, err := uuid.Parse(raw)
		if err != nil {
			writeCode(w, "bad_request", "invalid host_id")
			return nil, false
		}
		host, err := s.Store.GetHost(r.Context(), id)
		if errors.Is(err, store.ErrNotFound) || (err == nil && (host.OrgID != orgID || host.RevokedAt != nil)) {
			writeCode(w, "not_found", "not found")
			return nil, false
		}
		if err != nil {
			s.fail(w, err)
			return nil, false
		}
		if slices.ContainsFunc(out, func(h store.Host) bool { return h.ID == id }) {
			writeCode(w, "bad_request", "host "+host.Name+" is listed twice")
			return nil, false
		}
		out = append(out, host)
	}
	return out, true
}

// setupProjects checks the projects of the body against the org. A project
// to create has no ID. ok is false when it has answered.
func (s *Server) setupProjects(w http.ResponseWriter, r *http.Request, p principal, orgID uuid.UUID, in []setupProjectBody) ([]store.SetupProject, bool) {
	live, err := s.Store.ListOrgProjects(r.Context(), orgID, p.User.ID)
	if err != nil {
		s.fail(w, err)
		return nil, false
	}
	out := make([]store.SetupProject, 0, len(in))
	seen := map[string]bool{}
	for _, item := range in {
		if (item.ID == nil) == (item.Name == nil) {
			writeCode(w, "bad_request", msgSetupProject)
			return nil, false
		}
		var proj store.SetupProject
		if item.Name != nil {
			name, ok := cleanName(w, *item.Name)
			if !ok {
				return nil, false
			}
			proj = store.SetupProject{Name: name, Slug: store.Slug(name)}
			if proj.Slug == reservedProjectSlug {
				writeCode(w, "bad_request", msgReservedProject)
				return nil, false
			}
			if slices.ContainsFunc(live, func(l store.Project) bool { return l.Slug == proj.Slug }) {
				writeCode(w, "conflict", "the org already has a project "+proj.Slug+"; propose it by id")
				return nil, false
			}
		} else {
			id, err := uuid.Parse(*item.ID)
			if err != nil {
				writeCode(w, "bad_request", "invalid project id")
				return nil, false
			}
			i := slices.IndexFunc(live, func(l store.Project) bool { return l.ID == id })
			if i < 0 {
				writeCode(w, "not_found", "not found")
				return nil, false
			}
			proj = store.SetupProject{ID: live[i].ID, Name: live[i].Name, Slug: live[i].Slug}
		}
		if seen[proj.Slug] {
			writeCode(w, "bad_request", "project "+proj.Slug+" is listed twice")
			return nil, false
		}
		seen[proj.Slug] = true
		if len(in) > 1 {
			proj.Key = proj.Slug
		}
		out = append(out, proj)
	}
	return out, true
}

// setupFromBody checks the body against the org and builds the proposal,
// every step proposed. ok is false when it has answered.
func (s *Server) setupFromBody(w http.ResponseWriter, r *http.Request, p principal, orgID uuid.UUID, body setupBody) (store.SetupRequest, bool) {
	ctx := r.Context()
	req := store.SetupRequest{OrgID: orgID}
	if (body.Project == nil) == (body.Projects == nil) {
		writeCode(w, "bad_request", msgSetupProjects)
		return req, false
	}
	var items []setupProjectBody
	if body.Project != nil {
		items = []setupProjectBody{*body.Project}
	} else {
		items = *body.Projects
	}
	if len(items) < 1 || len(items) > store.MaxSetupProjects {
		writeCode(w, "bad_request", msgSetupProjects)
		return req, false
	}
	patterns, ok := setupPatterns(w, body, items)
	if !ok {
		return req, false
	}
	if req.Projects, ok = s.setupProjects(w, r, p, orgID, items); !ok {
		return req, false
	}
	// projectNo numbers the steps of a request for several projects.
	projectNo := func(i int) int {
		if len(req.Projects) == 1 {
			return 0
		}
		return i + 1
	}
	for i, proj := range req.Projects {
		if proj.ID == uuid.Nil {
			req.Steps = append(req.Steps, store.SetupStep{Step: store.StepCreateProject, ProjectNo: projectNo(i)})
		}
	}
	hosts, ok := s.setupHosts(w, r, orgID, body)
	if !ok {
		return req, false
	}
	if len(hosts) == 1 {
		req.HostID = idPtr(hosts[0].ID)
	} else {
		for _, h := range hosts {
			req.Hosts = append(req.Hosts, store.SetupHost{ID: h.ID, Name: h.Name})
		}
	}
	if len(hosts) > 1 && len(hosts)*len(req.Projects) > store.MaxSetupPairs {
		writeCode(w, "bad_request", msgSetupPairs)
		return req, false
	}
	// stepHost names the host on the steps of a request for several hosts.
	stepHost := func(h store.Host) *uuid.UUID {
		if len(hosts) == 1 {
			return nil
		}
		return idPtr(h.ID)
	}
	if body.EdgeOn {
		if body.Policy == nil {
			body.Policy = &setupPolicyBody{}
		}
		body.Policy.Edge = true
	}
	if (body.Access != nil || body.Policy != nil) && len(hosts) == 0 {
		writeCode(w, "bad_request", msgSetupNeedsHost)
		return req, false
	}
	if body.Access != nil {
		if !store.ValidAccessLevel(*body.Access) {
			writeCode(w, "bad_request", "invalid access; use deploy or metrics")
			return req, false
		}
		for _, h := range hosts {
			for i := range req.Projects {
				req.Steps = append(req.Steps, store.SetupStep{Step: store.StepHostAccess, ProjectNo: projectNo(i), HostID: stepHost(h), Level: *body.Access})
			}
		}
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
		for i, pattern := range patterns {
			if pattern == nil {
				continue
			}
			if !store.ValidPattern(d.Name, *pattern) {
				writeCode(w, "bad_request", msgAssignShape)
				return req, false
			}
			req.Steps = append(req.Steps, store.SetupStep{Step: store.StepDomain, ProjectNo: projectNo(i), DomainID: idPtr(d.ID), Pattern: *pattern})
		}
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
		for _, proj := range req.Projects {
			if pol.Project && !hostpolicy.ValidProject(proj.Slug) {
				writeCode(w, "bad_request", "the project slug "+proj.Slug+" cannot be named in a host policy")
				return req, false
			}
		}
		if pol.Project || pol.Edge || len(images) > 0 {
			for _, h := range hosts {
				st := store.SetupStep{Step: store.StepHostPolicy, HostID: stepHost(h), Project: pol.Project, Images: images, Edge: pol.Edge}
				// The host's own limits (32 projects), now rather than at Approve.
				cur, _ := currentPolicy(h)
				if change := policyAdd(cur, st, policySlugs(&req, st)); len(change.ProjectsAdded) > 0 || len(change.ImagesAdded) > 0 {
					if msg := hostpolicy.Check(policyNext(cur, st, policySlugs(&req, st))); msg != "" {
						writeCode(w, "bad_request", h.Name+" would have "+msg)
						return req, false
					}
				}
				req.Steps = append(req.Steps, st)
			}
		}
	}
	if body.EdgeOn {
		for _, h := range hosts {
			req.Steps = append(req.Steps, store.SetupStep{Step: store.StepHostEdge, HostID: stepHost(h)})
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

// setupPatterns is each project's domain pattern, nil for none. ok is false
// when it has answered.
func setupPatterns(w http.ResponseWriter, body setupBody, items []setupProjectBody) ([]*string, bool) {
	out := make([]*string, len(items))
	some := false
	for i, item := range items {
		if item.Domain != nil {
			out[i], some = &item.Domain.Pattern, true
		}
	}
	switch {
	case body.Project != nil && some,
		body.Projects != nil && some && body.Domain == nil,
		body.Projects != nil && body.Domain != nil && body.Domain.Pattern != nil:
		writeCode(w, "bad_request", msgSetupPatterns)
		return nil, false
	case body.Projects != nil && body.Domain != nil && !some:
		writeCode(w, "bad_request", msgSetupNoPattern)
		return nil, false
	}
	if body.Project != nil && body.Domain != nil {
		pattern := ""
		if body.Domain.Pattern != nil {
			pattern = *body.Domain.Pattern
		}
		out[0] = &pattern
	}
	return out, true
}

// setupSlugTaken reports whether a live project of the org has slug. One that
// this request created does not count: its own slug was numbered to this one,
// and the project still to be created gets a number too.
func (s *Server) setupSlugTaken(ctx context.Context, req *store.SetupRequest, userID uuid.UUID, slug string) (bool, error) {
	projects, err := s.Store.ListOrgProjects(ctx, req.OrgID, userID)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(projects, func(p store.Project) bool {
		return p.Slug == slug && !slices.ContainsFunc(req.Projects, func(own store.SetupProject) bool { return own.ID == p.ID })
	}), nil
}

// markSetupAlready turns proposed steps that are already true into already.
// A step it cannot read stays proposed; approve reads it again.
func (s *Server) markSetupAlready(ctx context.Context, req *store.SetupRequest) {
	hosts, err := s.loadSetupHosts(ctx, req)
	if err != nil {
		return
	}
	for i := range req.Steps {
		st := &req.Steps[i]
		proj := req.StepProject(*st)
		if st.State != store.StepProposed || (proj != nil && proj.ID == uuid.Nil) {
			continue
		}
		var host store.Host
		if id := req.StepHost(*st); id != nil {
			if hosts[*id] == nil {
				continue
			}
			host = *hosts[*id]
		}
		switch st.Step {
		case store.StepHostAccess:
			if level, err := s.currentAccess(ctx, host.ID, proj.ID); err == nil && accessCovers(level, st.Level) {
				st.State = store.StepAlready
			}
		case store.StepDomain:
			if d, err := s.Store.GetOrgDomain(ctx, req.OrgID, *st.DomainID); err == nil && hasAssignment(d, proj.ID, st.Pattern) {
				st.State = store.StepAlready
			}
		case store.StepHostPolicy:
			// Not while a project is still to be created: its slug could be on
			// the host from an earlier one, and the step then stays visible.
			if slices.ContainsFunc(req.Projects, func(p store.SetupProject) bool { return p.ID == uuid.Nil }) {
				continue
			}
			cur, managed := currentPolicy(host)
			if policyHas(cur, managed, *st, policySlugs(req, *st)) {
				st.State = store.StepAlready
			}
		case store.StepHostEdge:
			if edge, err := s.Store.GetHostEdge(ctx, host.ID); err == nil && edge.Enabled {
				st.State = store.StepAlready
			}
		}
	}
}

// loadSetupHosts reads the request's hosts as they are now, by id. With
// several, one that is no longer a live host of the org is not in the map;
// the only host of a request is always there, removed or not.
func (s *Server) loadSetupHosts(ctx context.Context, req *store.SetupRequest) (map[uuid.UUID]*store.Host, error) {
	out := map[uuid.UUID]*store.Host{}
	if req.HostID != nil {
		h, err := s.Store.GetHost(ctx, *req.HostID)
		if err != nil {
			return nil, err
		}
		out[h.ID] = &h
	}
	for _, ref := range req.Hosts {
		h, err := s.Store.GetHost(ctx, ref.ID)
		if errors.Is(err, store.ErrNotFound) || (err == nil && (h.OrgID != req.OrgID || h.RevokedAt != nil)) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out[h.ID] = &h
	}
	return out, nil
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
// nothing and never turns the edge off. slugs is policySlugs.
func policyNext(cur hostpolicy.Policy, st store.SetupStep, slugs []string) hostpolicy.Policy {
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
	for _, slug := range slugs {
		if !slices.Contains(next.Projects, slug) {
			next.Projects = append(next.Projects, slug)
		}
	}
	return next
}

// policyAdd is the change the step would make to cur.
func policyAdd(cur hostpolicy.Policy, st store.SetupStep, slugs []string) hostpolicy.Change {
	return hostpolicy.Diff(cur, policyNext(cur, st, slugs))
}

// policyHas reports whether the host allows all the step asks for. A host the
// console may not change reports its edge line but not its image patterns.
func policyHas(cur hostpolicy.Policy, managed bool, st store.SetupStep, slugs []string) bool {
	edgeOnly := len(st.Images) == 0 && len(slugs) == 0
	return (managed || edgeOnly) && policyAdd(cur, st, slugs).Empty()
}

// setupSnippet is the runner.toml lines the host's root adds when the
// console may not change the host's policy (needs_root).
func setupSnippet(st store.SetupStep, slugs []string) string {
	var b strings.Builder
	b.WriteString("# Add to /etc/bot-agent/runner.toml, keeping the entries already there, then restart bot-agent.\n")
	if len(st.Images) > 0 {
		fmt.Fprintf(&b, "images = [%s]\n", quotedList(st.Images))
	}
	if len(slugs) > 0 {
		fmt.Fprintf(&b, "projects = [%s]\n", quotedList(slugs))
	}
	if st.Edge {
		b.WriteString("edge = true\n")
	}
	return b.String()
}

func quotedList(items []string) string {
	quoted := make([]string, len(items))
	for i, item := range items {
		quoted[i] = fmt.Sprintf("%q", item)
	}
	return strings.Join(quoted, ", ")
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
	writeOK(w, http.StatusOK, s.viewSetupRequest(r.Context(), own.req))
}

// setupHostView is the host on the page data.
type setupHostView struct {
	ID           uuid.UUID `json:"id"`
	Name         string    `json:"name"`
	Status       string    `json:"status"`
	AgentVersion string    `json:"agent_version"`
}

// setupSeveralHostView is one host on the page data of a request for several.
// Name is the host's name now, and AskedName the one it had when the request
// was made. Status is "removed" for a host that is no longer in the org.
// Projects is who uses it already, and Guarded the protected project that
// makes a change to it ask for the passkey.
type setupSeveralHostView struct {
	HostID       uuid.UUID          `json:"host_id"`
	Name         string             `json:"name"`
	AskedName    string             `json:"asked_name"`
	Status       string             `json:"status"`
	AgentVersion string             `json:"agent_version"`
	Projects     []setupHostProject `json:"projects"`
	Guarded      *string            `json:"guarded"`
}

type setupHostProject struct {
	ProjectID uuid.UUID `json:"project_id"`
	Name      string    `json:"name"`
	Level     string    `json:"level"`
	Protected bool      `json:"protected"`
}

// viewSetupHost is ref as it is now; host is nil when it was removed.
func (s *Server) viewSetupHost(ctx context.Context, ref store.SetupHost, host *store.Host) (setupSeveralHostView, error) {
	v := setupSeveralHostView{HostID: ref.ID, Name: ref.Name, AskedName: ref.Name, Status: "removed", Projects: []setupHostProject{}}
	if host == nil {
		return v, nil
	}
	v.Name, v.Status, v.AgentVersion = host.Name, s.hostStatus(*host), host.AgentVersion
	access, err := s.Store.ListHostAccess(ctx, host.ID)
	if err != nil {
		return v, err
	}
	protected, err := s.Store.HostProtectedProjects(ctx, host.ID)
	if err != nil {
		return v, err
	}
	for _, a := range access {
		p := setupHostProject{ProjectID: a.ProjectID, Name: a.ProjectName, Level: a.Level, Protected: slices.Contains(protected, a.ProjectID)}
		if p.Protected && v.Guarded == nil {
			v.Guarded = &p.Name
		}
		v.Projects = append(v.Projects, p)
	}
	return v, nil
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
	view := s.viewSetupRequest(ctx, req)
	hosts, err := s.loadSetupHosts(ctx, &req)
	if err != nil {
		s.fail(w, err)
		return
	}
	var hostView *setupHostView
	if req.HostID != nil {
		h := hosts[*req.HostID]
		hostView = &setupHostView{ID: h.ID, Name: h.Name, Status: s.hostStatus(*h), AgentVersion: h.AgentVersion}
	}
	var several []setupSeveralHostView
	for _, ref := range req.Hosts {
		v, err := s.viewSetupHost(ctx, ref, hosts[ref.ID])
		if err != nil {
			s.fail(w, err)
			return
		}
		several = append(several, v)
	}
	for i, st := range req.Steps {
		var host *store.Host
		if id := req.StepHost(st); id != nil {
			if host = hosts[*id]; host == nil {
				view.Steps[i].Now = map[string]any{"can_run": false, "reason": msgSetupHostGone}
				continue
			}
		}
		now, err := s.setupNow(ctx, own.p, &req, st, host)
		if err != nil {
			s.fail(w, err)
			return
		}
		view.Steps[i].Now = now
	}
	slug := ""
	if len(req.Projects) == 1 {
		slug = req.Projects[0].Slug
	}
	writeOK(w, http.StatusOK, struct {
		setupRequestView
		OrgName     string                 `json:"org_name"`
		ProjectSlug string                 `json:"project_slug"`
		Host        *setupHostView         `json:"host"`
		Hosts       []setupSeveralHostView `json:"hosts,omitempty"`
		requestVia
	}{view, org.Name, slug, hostView, several, viaOf(req.RequestMeta)})
}

// setupNow is one step against the state right now, for the page: can_run
// (false with a reason when the step cannot run now) and what it changes.
func (s *Server) setupNow(ctx context.Context, p principal, req *store.SetupRequest, st store.SetupStep, host *store.Host) (map[string]any, error) {
	now := map[string]any{"can_run": true}
	cannot := func(reason string) { now["can_run"], now["reason"] = false, reason }
	proj := req.StepProject(st)
	switch st.Step {
	case store.StepCreateProject:
		if proj.ID == uuid.Nil {
			taken, err := s.setupSlugTaken(ctx, req, p.User.ID, proj.Slug)
			if err != nil {
				return nil, err
			}
			if taken {
				cannot("the org already has a project " + proj.Slug)
			}
		}
	case store.StepHostAccess:
		level := ""
		if proj.ID != uuid.Nil {
			l, err := s.currentAccess(ctx, host.ID, proj.ID)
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
		slugs := policySlugs(req, st)
		next := policyNext(cur, st, slugs)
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
		if !change.EdgeFrom && change.EdgeTo {
			// A switch left on starts the edge as soon as the host allows it.
			edge, err := s.Store.GetHostEdge(ctx, host.ID)
			if err != nil {
				return nil, err
			}
			if edge.Enabled {
				now["edge_starts"], now["routes"] = true, s.setupEdgeRoutes(ctx, *host)
			}
		}
		switch run, running := s.hostPolicies.get(host.ID); {
		case s.hostStatus(*host) != "online" || host.RevokedAt != nil:
			cannot(host.Name + " is offline")
		case !managed && !policyHas(cur, managed, st, slugs):
			now["snippet"] = setupSnippet(st, slugs)
			cannot("the host's root has not let the console change its policy")
		case running && run.State == policyRunning:
			cannot("a policy change on " + host.Name + " is running; try again in a few minutes")
		case !change.Empty() && hostpolicy.Check(next) != "":
			cannot(host.Name + " would have " + hostpolicy.Check(next))
		}
	case store.StepHostEdge:
		return s.setupEdgeNow(ctx, req, st, *host)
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
// {"steps":[...]} (step ids): run the ticked steps in order, as the caller. A failed
// step stops the run and the request stays pending for another try; steps
// done are never run twice. With several hosts, a failed step of a host stops
// only that host's later steps. Console only.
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
	for _, id := range body.Steps {
		if !slices.ContainsFunc(own.req.Steps, func(st store.SetupStep) bool { return own.req.StepID(st) == id }) {
			writeCode(w, "bad_request", msgSetupBadStep)
			return
		}
		ticked[id] = true
	}
	if !s.setupChangeAllowed(w, r, own.p, own.req, ticked) {
		return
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
	// With several hosts a step left out is skipped for good, also behind a step
	// that fails: another Approve must not bring the host back. That is kept
	// before anything runs, so a save that fails later cannot lose it.
	if len(req.Hosts) > 0 {
		left := false
		for i := range req.Steps {
			st := &req.Steps[i]
			if (st.State == store.StepProposed || st.State == store.StepFailed) && !ticked[req.StepID(*st)] {
				st.State, st.ErrorCode, st.Message = store.StepSkipped, "", ""
				left = true
			}
		}
		if left {
			if err := s.Store.SaveSetupRequest(ctx, own.hash, own.p.User.ID, req.Projects, req.Steps, false, s.now()); err != nil {
				s.writeErr(w, err, false)
				return
			}
		}
	}
	stopped := false
	stoppedHosts := map[uuid.UUID]bool{}
	// The hosts whose policy this call has just made allow the edge. It is never
	// read from a stored step: on a later Approve the host's own report counts.
	allowed := map[uuid.UUID]bool{}
	for i := range req.Steps {
		st := &req.Steps[i]
		if st.State != store.StepProposed && st.State != store.StepFailed {
			continue
		}
		if stopped || (st.HostID != nil && stoppedHosts[*st.HostID]) {
			continue
		}
		switch {
		case !ticked[req.StepID(*st)]:
			st.State, st.ErrorCode, st.Message = store.StepSkipped, "", ""
		case st.Step != store.StepCreateProject && !setupProjectExists(&req, *st):
			st.State, st.ErrorCode, st.Message = store.StepSkipped, "", msgSetupNoProject
		default:
			s.runSetupStep(ctx, &req, st, allowed)
			if st.State == store.StepFailed {
				if st.HostID != nil {
					stoppedHosts[*st.HostID] = true
				} else {
					stopped = true
				}
				break
			}
			// Keep each step's result as soon as it has run: a save that
			// fails later must not lose a created project (a retry would
			// then fail on the taken slug). If it cannot be kept, stop.
			if err := s.Store.SaveSetupRequest(ctx, own.hash, own.p.User.ID, req.Projects, req.Steps, false, s.now()); err != nil {
				s.writeErr(w, err, false)
				return
			}
		}
	}
	approved := !slices.ContainsFunc(req.Steps, func(st store.SetupStep) bool {
		return st.State == store.StepProposed || st.State == store.StepFailed
	})
	at := s.now()
	if err := s.Store.SaveSetupRequest(ctx, own.hash, own.p.User.ID, req.Projects, req.Steps, approved, at); err != nil {
		s.writeErr(w, err, false)
		return
	}
	results := make([]map[string]string, 0, len(req.Steps))
	for _, st := range req.Steps {
		results = append(results, map[string]string{"step": req.StepID(st), "state": st.State})
	}
	row := store.AuditRow{
		OrgID:  idPtr(req.OrgID),
		Action: audit.ActionSetupRequestApprove,
		Detail: map[string]any{"request": ref, "steps": results},
	}
	row.ProjectID = setupAuditProject(req)
	setupAuditHosts(&row, req)
	s.auditOK(context.WithoutCancel(r.Context()), own.p, row)
	if approved {
		req.State, req.DoneAt = store.RequestApproved, &at
	}
	writeOK(w, http.StatusOK, s.viewSetupRequest(ctx, req))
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
	row.ProjectID = setupAuditProject(own.req)
	s.auditOK(context.WithoutCancel(r.Context()), own.p, row)
	writeOK(w, http.StatusOK, nil)
}

// setupProjectExists reports whether the step's project is there; for a
// step for all projects, whether any is.
func setupProjectExists(req *store.SetupRequest, st store.SetupStep) bool {
	if proj := req.StepProject(st); proj != nil {
		return proj.ID != uuid.Nil
	}
	return slices.ContainsFunc(req.Projects, func(p store.SetupProject) bool { return p.ID != uuid.Nil })
}

// runSetupStep runs one step and records its result on st. It reads the
// state now and calls the step's own console route handler. A policy step that
// adds the edge line puts its host in allowed, for the edge step of the same
// Approve.
func (s *Server) runSetupStep(ctx context.Context, req *store.SetupRequest, st *store.SetupStep, allowed map[uuid.UUID]bool) {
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
	proj := req.StepProject(*st)
	hostID := req.StepHost(*st)
	if st.HostID != nil {
		hosts, err := s.loadSetupHosts(ctx, &store.SetupRequest{OrgID: req.OrgID, Hosts: []store.SetupHost{{ID: *hostID}}})
		if err != nil {
			readErr(err)
			return
		}
		if hosts[*hostID] == nil {
			fail("not_found", msgSetupHostGone)
			return
		}
	}
	switch st.Step {
	case store.StepCreateProject:
		p, _ := principalFrom(ctx)
		taken, err := s.setupSlugTaken(ctx, req, p.User.ID, proj.Slug)
		if err != nil {
			readErr(err)
			return
		}
		if taken {
			fail("conflict", "the org already has a project "+proj.Slug)
			return
		}
		var made store.Project
		code, msg := s.callRoute(ctx, (*Server).handleOrgProjectCreate, http.MethodPost,
			map[string]string{"id": req.OrgID.String()}, map[string]any{"name": proj.Name}, &made)
		if code != "ok" {
			fail(code, msg)
			return
		}
		proj.ID, proj.Slug = made.ID, made.Slug
		st.State = store.StepDone
	case store.StepHostAccess:
		level, err := s.currentAccess(ctx, *hostID, proj.ID)
		if err != nil {
			readErr(err)
			return
		}
		if accessCovers(level, st.Level) {
			st.State = store.StepAlready
			return
		}
		code, msg := s.callRoute(ctx, (*Server).handleAccessPut, http.MethodPut,
			map[string]string{"id": hostID.String(), "project_id": proj.ID.String()},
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
		if hasAssignment(d, proj.ID, st.Pattern) {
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
		rows = append(rows, map[string]string{"project_id": proj.ID.String(), "pattern": st.Pattern})
		code, msg := s.callRoute(ctx, (*Server).handleDomainAssign, http.MethodPut,
			map[string]string{"id": req.OrgID.String(), "domain_id": d.ID.String()},
			map[string]any{"assignments": rows}, nil)
		if code != "ok" {
			fail(code, msg)
			return
		}
		st.State = store.StepDone
	case store.StepHostPolicy:
		host, err := s.Store.GetHost(ctx, *hostID)
		if err != nil {
			readErr(err)
			return
		}
		cur, managed := currentPolicy(host)
		slugs := policySlugs(req, *st)
		switch {
		case host.RevokedAt != nil || s.hostStatus(host) != "online":
			fail("host_offline", host.Name+" is offline")
			return
		case policyHas(cur, managed, *st, slugs):
			st.State = store.StepAlready
			return
		case !managed:
			st.State, st.Snippet = store.StepNeedsRoot, setupSnippet(*st, slugs)
			st.Message = msgPolicyNotManaged
			return
		}
		next := policyNext(cur, *st, slugs)
		code, msg := s.callRoute(ctx, (*Server).handleHostPolicyApply, http.MethodPost,
			map[string]string{"id": req.OrgID.String(), "host_id": host.ID.String()},
			map[string]any{"base_hash": host.Programs.PolicyHash, "edge": next.Edge, "images": next.Images, "projects": next.Projects}, nil)
		if code != "ok" {
			fail(code, msg)
			return
		}
		st.State = store.StepDone
		if next.Edge && !cur.Edge {
			allowed[host.ID] = true
		}
	case store.StepHostEdge:
		edge, err := s.Store.GetHostEdge(ctx, *hostID)
		if err != nil {
			readErr(err)
			return
		}
		if edge.Enabled {
			st.State = store.StepAlready
			return
		}
		put := ctx
		if allowed[*hostID] {
			put = context.WithValue(ctx, edgeLineAdded{}, true)
		}
		code, msg := s.callRoute(put, (*Server).handleEdgePut, http.MethodPut, map[string]string{"id": hostID.String()}, map[string]any{"enabled": true}, nil)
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
