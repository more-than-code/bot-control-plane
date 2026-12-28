package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/agentws"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Whom a project shows what (api-v1 v1.126, docs/spec-personal-spaces.md).
// An answer that a route with authz.CapProjectView gives to a visibility
// viewer is built here from listed fields, so a field added to the full
// answer stays closed to them.

// standing is the caller's role in a project and where it comes from.
type standing struct {
	userID    uuid.UUID
	role, via string
}

// limited says that only the project's visibility lets the caller in.
func (st standing) limited() bool { return st.via == store.ViaVisibility }

// projectFacts is a project's access as authz reads it.
func projectFacts(pa store.ProjectAccess) authz.ProjectFacts {
	_, via := pa.Standing()
	return authz.ProjectFacts{Found: true, MemberRole: pa.MemberRole, OrgRole: pa.OrgRole, Outside: pa.Outside, Visible: via == store.ViaVisibility}
}

// callerStanding is store.ErrNotFound when the project does not reach them.
func (s *Server) callerStanding(ctx context.Context, projectID, userID uuid.UUID) (standing, error) {
	pa, err := s.projectAccess(ctx, projectID, userID)
	if err != nil {
		return standing{}, err
	}
	role, via := pa.Standing()
	if role == "" {
		return standing{}, store.ErrNotFound
	}
	return standing{userID, role, via}, nil
}

// withCallerRole sets role and via for the caller (api-v1 v1.24 item 1).
func (s *Server) withCallerRole(r *http.Request, project store.Project, userID uuid.UUID) (store.Project, error) {
	pa, err := s.projectAccess(r.Context(), project.ID, userID)
	if err != nil {
		return project, err
	}
	project.Role, project.Via = pa.Standing()
	return project, nil
}

// held is the entry's actions the caller holds. Every reader of grants asks
// it. A visibility viewer gets at most the logs, and only from role:viewer;
// a grant to a person does not count for them, nor for a project_view token.
func (s *Server) held(ctx context.Context, st standing, kind string, entryID uuid.UUID) (map[string]bool, error) {
	grants, err := s.Store.ListCatalogGrants(ctx, entryID)
	if err != nil {
		return nil, err
	}
	if _, ok := viewedProject(ctx); ok {
		grants = slices.DeleteFunc(slices.Clone(grants), func(g store.CatalogGrant) bool {
			return !strings.HasPrefix(g.Subject, "role:")
		})
	}
	return heldActions(kind, st, grants), nil
}

func heldActions(kind string, st standing, grants []store.CatalogGrant) map[string]bool {
	held := map[string]bool{}
	if st.role == authz.RoleOwner {
		admin, _ := store.DefaultGrantActions(kind)
		for _, action := range admin {
			held[action] = true
		}
		return held
	}
	for _, g := range grants {
		if g.Subject != "role:"+st.role && (st.limited() || g.Subject != "user:"+st.userID.String()) {
			continue
		}
		for _, action := range g.Actions {
			held[action] = true
		}
	}
	if st.limited() && len(held) > 0 {
		// The entry is one they may see; what they may do with it is read.
		return map[string]bool{"status": true, "logs": held["logs"]}
	}
	return held
}

func (s *Server) callerActions(r *http.Request, projectID, userID uuid.UUID, entry store.CatalogEntry) ([]string, error) {
	st, err := s.callerStanding(r.Context(), projectID, userID)
	if err != nil {
		return nil, err
	}
	held, err := s.held(r.Context(), st, entry.Kind, entry.ID)
	if err != nil {
		return nil, err
	}
	return myActions(held), nil
}

// limitedEntry is an entry without its settings, any of which can hold a
// token.
type limitedEntry struct {
	ID             uuid.UUID  `json:"id"`
	Name           string     `json:"name"`
	Kind           string     `json:"kind"`
	Image          *string    `json:"image"`
	MyActions      []string   `json:"my_actions"`
	LastDeployedAt *time.Time `json:"last_deployed_at"`
	Limited        bool       `json:"limited"`
}

func limitEntry(e store.CatalogEntry) limitedEntry {
	out := limitedEntry{ID: e.ID, Name: e.Name, Kind: e.Kind, MyActions: e.MyActions, LastDeployedAt: e.LastDeployedAt, Limited: true}
	if e.Kind == "image" {
		if img, err := catalog.ParseStored(e.ImageRaw); err == nil {
			out.Image = &img.Image
		}
	}
	return out
}

// limitedEach is items as a visibility viewer sees them.
func limitedEach[T, L any](items []T, limit func(T) L) []L {
	out := make([]L, 0, len(items))
	for _, i := range items {
		out = append(out, limit(i))
	}
	return out
}

// limitedDeploy is a deployment's version, outcome and times.
type limitedDeploy struct {
	ID         uuid.UUID  `json:"id"`
	EntryID    uuid.UUID  `json:"entry_id"`
	HostID     uuid.UUID  `json:"host_id"`
	Digest     *string    `json:"digest"`
	Outcome    string     `json:"outcome"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
	Limited    bool       `json:"limited"`
}

func limitDeploy(d store.ImageDeploy) limitedDeploy {
	return limitedDeploy{ID: d.ID, EntryID: d.EntryID, HostID: d.HostID, Digest: d.Digest, Outcome: d.Outcome, StartedAt: d.StartedAt, FinishedAt: d.FinishedAt, Limited: true}
}

// limitedRoute is where an entry the caller may see is reached.
type limitedRoute struct {
	Entry      string `json:"entry"`
	Hostname   string `json:"hostname"`
	PathPrefix string `json:"path_prefix"`
	Limited    bool   `json:"limited"`
}

func limitRoutes(items []routeItem, visible map[string]bool) []limitedRoute {
	out := []limitedRoute{}
	for _, i := range items {
		if visible[i.Entry] {
			out = append(out, limitedRoute{i.Entry, i.Hostname, i.PathPrefix, true})
		}
	}
	return out
}

// limitedHost is a host by name, and whether it is online.
type limitedHost struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Status  string    `json:"status"`
	Limited bool      `json:"limited"`
}

// limitedService is one place where an entry runs: how it is named on the
// host, its ports and its checks are left out.
type limitedService struct {
	ID           uuid.UUID     `json:"id"`
	ProjectID    *uuid.UUID    `json:"project_id"`
	CatalogEntry *string       `json:"catalog_entry"`
	Kind         string        `json:"kind"`
	HostID       uuid.UUID     `json:"host_id"`
	HostName     string        `json:"host_name"`
	HostStatus   string        `json:"host_status"`
	Health       limitedHealth `json:"health"`
	LastSeenAt   time.Time     `json:"last_seen_at"`
	GoneAt       *time.Time    `json:"gone_at"`
	Limited      bool          `json:"limited"`
}

type limitedHealth struct {
	Status string `json:"status"`
}

func limitService(v store.ProjectService) limitedService {
	return limitedService{
		ID: v.ID, ProjectID: v.ProjectID, CatalogEntry: v.CatalogEntry, Kind: v.Kind,
		HostID: v.HostID, HostName: v.HostName, HostStatus: v.HostStatus,
		Health: limitedHealth{v.Health.Status}, LastSeenAt: v.LastSeenAt, GoneAt: v.GoneAt, Limited: true,
	}
}

type limitedKey struct{}

// withLimitedStatus marks a request whose status answer names the state only.
func withLimitedStatus(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), limitedKey{}, true))
}

func limitedStatus(ctx context.Context) bool {
	v, _ := ctx.Value(limitedKey{}).(bool)
	return v
}

// limitStatus keeps the state and the start time of a status an agent sent,
// an image's or a program's.
func limitStatus(status any) map[string]any {
	out := map[string]any{"limited": true}
	raw, err := json.Marshal(status)
	if err != nil {
		return out
	}
	var in map[string]any
	if json.Unmarshal(raw, &in) != nil {
		return out
	}
	for _, key := range []string{"state", "active_state", "started_at"} {
		if v, ok := in[key]; ok {
			out[key] = v
		}
	}
	return out
}

// limitProgramStatus is a program's status, or a refusal by its code alone:
// a message can quote the host's policy or the program's output.
func limitProgramStatus(res agentws.LiveResult, err error) (int, []byte) {
	if err == nil {
		return http.StatusOK, envelopeRaw("ok", "ok", limitStatus(jsonRaw{res.Payload}))
	}
	code := "error"
	var call *agentws.CallError
	if errors.As(err, &call) {
		code = call.Code
	}
	return statusFor(code), envelopeRaw(code, phrase(code), nil)
}

// visibleNames is the entries that give the caller something, by name.
func (s *Server) visibleNames(ctx context.Context, projectID uuid.UUID, st standing) (map[string]bool, error) {
	entries, err := s.Store.ListCatalogEntries(ctx, projectID)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, e := range entries {
		held, err := s.held(ctx, st, e.Kind, e.ID)
		if err != nil {
			return nil, err
		}
		out[e.Name] = len(held) > 0
	}
	return out, nil
}
