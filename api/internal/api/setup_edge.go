package api

import (
	"context"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// The host_edge step of a setup request (api-v1 v1.111, spec
// docs/spec-setup-edge-on.md): it turns a host's edge on and never off. What
// the page and the agent read about it is here; it runs with the other steps in
// setup_requests.go, through the edge's own route.

// setupEdgeView is the edge's state at the moment of the read, in the detail of
// a host_edge step.
type setupEdgeView struct {
	Enabled bool   `json:"enabled"`
	Status  string `json:"status"`
	Detail  string `json:"detail"`
}

// setupEdgeState is the edge of the step's host, or nil when the host is gone or
// it cannot be read. It never fails the answer: after an Approve the steps have
// already run.
func (s *Server) setupEdgeState(ctx context.Context, req *store.SetupRequest, st store.SetupStep) *setupEdgeView {
	id := req.StepHost(st)
	if id == nil {
		return nil
	}
	host, err := s.Store.GetHost(ctx, *id)
	if err != nil || host.OrgID != req.OrgID || host.RevokedAt != nil {
		return nil
	}
	edge, err := s.currentEdge(ctx, host)
	if err != nil {
		s.logErr(err)
		return nil
	}
	return &setupEdgeView{Enabled: edge.Enabled, Status: edge.Status, Detail: edge.Detail}
}

// setupEdgeRoute is one address that goes live on the host, of any project.
type setupEdgeRoute struct {
	Hostname   string    `json:"hostname"`
	PathPrefix string    `json:"path_prefix"`
	ProjectID  uuid.UUID `json:"project_id"`
	Project    string    `json:"project"`
	Entry      string    `json:"entry"`
}

// setupEdgeRoutes is every address the edge would serve on the host right now,
// or nil when the list cannot be read: the page then says so.
func (s *Server) setupEdgeRoutes(ctx context.Context, host store.Host) []setupEdgeRoute {
	routes, err := s.servedRoutes(ctx, host)
	if err != nil {
		s.logErr(err)
		return nil
	}
	names := map[uuid.UUID]string{}
	out := make([]setupEdgeRoute, 0, len(routes))
	for _, r := range routes {
		if _, ok := names[r.ProjectID]; !ok {
			project, err := s.Store.GetProject(ctx, r.ProjectID)
			if err != nil {
				s.logErr(err)
				return nil
			}
			names[r.ProjectID] = project.Name
		}
		out = append(out, setupEdgeRoute{Hostname: r.Hostname, PathPrefix: r.PathPrefix, ProjectID: r.ProjectID, Project: names[r.ProjectID], Entry: r.Entry})
	}
	return out
}

// setupEdgeNow is the step against the state right now, for the page.
func (s *Server) setupEdgeNow(ctx context.Context, req *store.SetupRequest, st store.SetupStep, host store.Host) (map[string]any, error) {
	edge, err := s.currentEdge(ctx, host)
	if err != nil {
		return nil, err
	}
	occupant, err := s.edgeOccupant(ctx, host)
	if err != nil {
		return nil, err
	}
	available := host.Programs.EdgeAvailable()
	adds := !available && setupAddsEdge(req, st, host)
	now := map[string]any{
		"can_run": true, "available": available, "adds_policy": adds, "enabled": edge.Enabled, "status": edge.Status,
		"occupant": occupant, "routes": s.setupEdgeRoutes(ctx, host),
	}
	cannot := func(reason string) { now["can_run"], now["reason"] = false, reason }
	switch {
	case host.RevokedAt != nil:
		cannot(host.Name + " was removed")
	case occupant != "":
		cannot(occupant)
	case !available && !adds:
		cannot(s.edgeRefusal(host))
	}
	return now, nil
}

// setupAddsEdge reports whether a step of the request, still to run, adds the
// edge line to the policy of the step's host. A host whose root keeps its policy
// from the console gets no line from an Approve.
func setupAddsEdge(req *store.SetupRequest, st store.SetupStep, host store.Host) bool {
	if _, managed := currentPolicy(host); !managed {
		return false
	}
	for _, other := range req.Steps {
		if other.Step != store.StepHostPolicy || !other.Edge || (other.State != store.StepProposed && other.State != store.StepFailed) {
			continue
		}
		if st.HostID == nil || (other.HostID != nil && *other.HostID == *st.HostID) {
			return true
		}
	}
	return false
}
