package api

import (
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// How far each user got (api-v1 v1.113, docs/spec-user-activity.md), for the
// account that owns this server. Every value sent is a number, a time, a word
// of a closed set, or the name of an organization, a project or an AI client.

const (
	// activityProblemWindow is how far back a failure counts as being stuck.
	activityProblemWindow = 14 * 24 * time.Hour
	activityDays          = 30
	activityMaxProjects   = 50
	activityMaxAgents     = 10
	activityAgentNameMax  = 60
)

// activitySteps are the steps in their order.
var activitySteps = []struct {
	name string
	at   func(store.UserProgress) *time.Time
}{
	{"email_confirmed", func(p store.UserProgress) *time.Time { return p.EmailConfirmedAt }},
	{"agent_connected", func(p store.UserProgress) *time.Time { return p.AgentConnectedAt }},
	{"project_made", func(p store.UserProgress) *time.Time { return p.ProjectMadeAt }},
	{"host_connected", func(p store.UserProgress) *time.Time { return p.HostConnectedAt }},
	{"service_added", func(p store.UserProgress) *time.Time { return p.ServiceAddedAt }},
	{"deploy_worked", func(p store.UserProgress) *time.Time { return p.DeployWorkedAt }},
}

type userProgress struct {
	Steps        int          `json:"steps"`
	Reached      []string     `json:"reached"`
	GotTo        *string      `json:"got_to"`
	Next         *string      `json:"next"`
	Hosts        int          `json:"hosts"`
	DeploysOK    int          `json:"deploys_ok"`
	LastActiveAt *time.Time   `json:"last_active_at"`
	Problem      *userProblem `json:"problem"`
}

// userProblem is where the user seems stuck. Outcome is set on deploy_failed,
// Action and ErrorCode on refused.
type userProblem struct {
	Kind      string    `json:"kind"`
	Count     int       `json:"count"`
	LastAt    time.Time `json:"last_at"`
	Outcome   string    `json:"outcome,omitempty"`
	Action    string    `json:"action,omitempty"`
	ErrorCode string    `json:"error_code,omitempty"`
}

func viewProgress(u store.ListedUser) userProgress {
	p := u.Progress
	view := userProgress{Steps: len(activitySteps), Reached: []string{}, Hosts: p.Hosts, DeploysOK: p.DeploysOK, Problem: viewProblem(p)}
	for _, step := range activitySteps {
		name := step.name
		if step.at(p) != nil {
			view.Reached = append(view.Reached, name)
			view.GotTo = &name
		} else if view.Next == nil {
			view.Next = &name
		}
	}
	active := u.LastUsedAt
	if active == nil || p.LastActionAt != nil && p.LastActionAt.After(*active) {
		active = p.LastActionAt
	}
	view.LastActiveAt = utcPtr(active)
	return view
}

func viewProblem(p store.UserProgress) *userProblem {
	if p.Failed.Count > 0 {
		return &userProblem{Kind: "deploy_failed", Count: p.Failed.Count, LastAt: p.Failed.LastAt.UTC(), Outcome: failedOutcome(p.Failed.LastOutcome)}
	}
	var worst *userProblem
	for _, r := range foldRefused(p.Refused) {
		if worst == nil || r.Count > worst.Count || r.Count == worst.Count && r.LastAt.After(worst.LastAt) {
			worst = &r
		}
	}
	return worst
}

// foldRefused adds up the refusals by kind and code. Deploys have their own
// rule. A code that only asks the person to go on, with a passkey or an
// unlock, is no sign of being stuck, and neither is an action left out.
func foldRefused(rows []store.RefusedAction) []userProblem {
	out := []userProblem{}
	for _, r := range rows {
		kind, code := activityKind(r.Action), refusedCode(r.Code)
		if kind == kindLeftOut || kind == kindDeploy || kind == kindRollback || code == "" {
			continue
		}
		i := slices.IndexFunc(out, func(p userProblem) bool { return p.Action == kind && p.ErrorCode == code })
		if i < 0 {
			out = append(out, userProblem{Kind: "refused", Action: kind, ErrorCode: code, LastAt: r.LastAt.UTC()})
			i = len(out) - 1
		}
		out[i].Count += r.Count
		if r.LastAt.After(out[i].LastAt) {
			out[i].LastAt = r.LastAt.UTC()
		}
	}
	return out
}

// refusedCode is the code as sent: one of a closed set, since a host's own
// code can reach the audit log. It is empty for a request to go on.
func refusedCode(code string) string {
	switch code {
	case "step_up_required", "proof_needed", "project_protected":
		return ""
	case "forbidden", "not_found", "conflict", "bad_request", "host_offline", "unsupported_agent", "unavailable", "timeout", "rate_limited":
		return code
	}
	return "error"
}

// failedOutcome is a failed deploy's outcome as one of five words.
func failedOutcome(outcome string) string {
	switch outcome {
	case "timeout", "image_unavailable", "rolled_back":
		return outcome
	case "refused", "forbidden_spec", "conflict":
		return "refused"
	}
	return "failed"
}

type activityProject struct {
	Name     string    `json:"name"`
	Org      string    `json:"org"`
	Role     string    `json:"role"`
	Hosts    int       `json:"hosts"`
	Services int       `json:"services"`
	MadeAt   time.Time `json:"made_at"`
	Deleted  bool      `json:"deleted"`
}

type activityDay struct {
	Day    string          `json:"day"`
	Events []activityEvent `json:"events"`
}

type activityEvent struct {
	Kind   string   `json:"kind"`
	Count  int      `json:"count"`
	Failed int      `json:"failed"`
	Via    []string `json:"via"`
}

// foldDays turns the counts, which come newest day first, into kinds.
func foldDays(rows []store.ActionCount) []activityDay {
	out := []activityDay{}
	for _, r := range rows {
		kind := activityKind(r.Action)
		if kind == kindLeftOut {
			continue
		}
		day := r.Day.Format(time.DateOnly)
		if len(out) == 0 || out[len(out)-1].Day != day {
			out = append(out, activityDay{Day: day})
		}
		events := &out[len(out)-1].Events
		i := slices.IndexFunc(*events, func(e activityEvent) bool { return e.Kind == kind })
		if i < 0 {
			*events = append(*events, activityEvent{Kind: kind})
			i = len(*events) - 1
		}
		e := &(*events)[i]
		e.Count += r.Count
		e.Failed += r.Failed
		if !slices.Contains(e.Via, r.Via) {
			e.Via = append(e.Via, r.Via)
			slices.Sort(e.Via)
		}
	}
	return out
}

// handleUserActivity is GET /v1/users/{id}/activity. Anyone but the owner
// gets the answer of an address that does not exist, before anything is read,
// and so does the owner for an id that is no account.
func (s *Server) handleUserActivity(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	if !s.requireServerOwner(w, r, p) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, store.ErrNotFound)
		return
	}
	now := s.now()
	since := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, 1-activityDays)
	a, err := s.Store.UserActivity(r.Context(), id, now, now.Add(-activityProblemWindow), since)
	if err != nil {
		s.fail(w, err)
		return
	}
	// Who was looked at is on record before anything is shown: no row, no page.
	if err := s.Store.InsertAudit(r.Context(), store.AuditRow{
		At: now, ActorUserID: idPtr(p.User.ID), Via: viaKind(p.Session.Kind), Action: audit.ActionUsersActivityRead,
		Decision: audit.DecisionAllowed, Detail: map[string]any{"user": id.String()},
	}); err != nil {
		s.fail(w, err)
		return
	}
	writeOK(w, http.StatusOK, s.viewActivity(a, p.User.ID))
}

// agentName is the name an AI client gave itself at the public registration,
// cut, without characters that do not show or that turn the text around.
func agentName(name string) string {
	chars := []rune(strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, name))
	return string(chars[:min(len(chars), activityAgentNameMax)])
}

func (s *Server) viewActivity(a store.UserActivity, viewer uuid.UUID) map[string]any {
	dates := map[string]time.Time{}
	for _, step := range activitySteps {
		if at := step.at(a.User.Progress); at != nil {
			dates[step.name] = at.UTC()
		}
	}
	online := 0
	for _, h := range a.Hosts {
		if s.hostStatus(h) == "online" {
			online++
		}
	}
	agents := []string{}
	for _, name := range a.Agents[:min(len(a.Agents), activityMaxAgents)] {
		agents = append(agents, agentName(name))
	}
	projects := []activityProject{}
	for _, p := range a.Projects[:min(len(a.Projects), activityMaxProjects)] {
		p.MadeAt = p.MadeAt.UTC()
		projects = append(projects, activityProject(p))
	}
	return map[string]any{
		"user":       viewListedUser(a.User, viewer),
		"step_dates": dates,
		"agents":     agents,
		"counts": map[string]int{
			"orgs": a.Orgs, "projects": len(a.Projects), "hosts": len(a.Hosts), "hosts_online": online,
			"services": a.Services, "deploys_ok": a.User.Progress.DeploysOK, "deploys_failed": a.DeploysFailed, "agents": len(a.Agents),
		},
		"projects": projects,
		"days":     foldDays(a.Days),
	}
}
