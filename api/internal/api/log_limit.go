package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"
	_ "time/tzdata" // the server's image has no zones of its own

	"github.com/google/uuid"

	"github.com/more-than-code/bot-control-plane/api/internal/agentws"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// How long a project keeps its logs (api-v1 v1.153, agent-protocol v1.44, spec
// docs/spec-log-age-limit.md in bot-agent). The host deletes the logs; the API
// keeps the setting, what the hosts report, and the saved lines of deploys.

var msgLogLimitBody = fmt.Sprintf("give days (%d to %d, or null for no limit), hour (0 to 23) and tz, a time zone such as Pacific/Auckland", store.LogDaysMin, store.LogDaysMax)

// What a host does with the limit.
const (
	logLimitUpgrade = "upgrade" // its agent is older than the limit
	logLimitWaiting = "waiting" // its first check with this limit is still to come
	logLimitHolds   = "holds"   // since Since
	logLimitFailed  = "failed"  // Entry and Reason say what
	logLimitStale   = "stale"   // no check for longer than store.LogCheckGap
)

type logLimitState struct {
	State     string     `json:"state"`
	Since     *time.Time `json:"since"`
	CheckedAt *time.Time `json:"checked_at"`
	Entry     string     `json:"entry"`
	Reason    string     `json:"reason"`
}

// logLimitHost is one host with the project's apps. Web is its web server when
// the project has a live address there.
type logLimitHost struct {
	HostID uuid.UUID `json:"host_id"`
	Name   string    `json:"name"`
	logLimitState
	Web *logLimitState `json:"web"`
}

type logLimitView struct {
	LogLimit *store.LogLimit `json:"log_limit"`
	// DeployDays is how long the lines saved with a deploy stay, also without
	// a limit.
	DeployDays int            `json:"deploy_days"`
	NextCheck  *time.Time     `json:"next_check"`
	Hosts      []logLimitHost `json:"hosts"`
}

// deployLinesDays is the server's own limit of the saved lines, in days.
func (s *Server) deployLinesDays() int {
	return int(limits.Length(s.limitValues(), limits.DeployLinesKeep) / (24 * time.Hour))
}

// handleLogLimitGet is GET /v1/projects/{id}/log-limit.
func (s *Server) handleLogLimitGet(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapRead); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, "", err)
		return
	}
	s.writeLogLimit(w, r, id)
}

// handleLogLimitPut is PUT /v1/projects/{id}/log-limit: {days, hour, tz}. days
// null removes the limit.
func (s *Server) handleLogLimitPut(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok || !requireConsole(w, p) {
		return
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()
	if err := authz.Authorize(ctx, p.User.ID, id, authz.CapMembers); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, audit.ActionProjectLogLimit, err)
		return
	}
	if !s.projectChangeAllowed(w, r, p, audit.ActionProjectLogLimit, id) {
		return
	}
	var body struct {
		Days *int    `json:"days"`
		Hour *int    `json:"hour"`
		TZ   *string `json:"tz"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	var limit *store.LogLimit
	if body.Days != nil {
		if body.Hour == nil || body.TZ == nil || *body.Days < store.LogDaysMin || *body.Days > store.LogDaysMax || *body.Hour < 0 || *body.Hour > 23 || !validZone(*body.TZ) {
			writeCode(w, "bad_request", msgLogLimitBody)
			return
		}
		limit = &store.LogLimit{Days: *body.Days, Hour: *body.Hour, TZ: *body.TZ}
	} else if body.Hour != nil || body.TZ != nil {
		writeCode(w, "bad_request", msgLogLimitBody)
		return
	}
	project, before, err := s.Store.SetLogLimit(ctx, id, limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !sameLogLimit(before, limit) {
		s.auditOK(ctx, p, store.AuditRow{OrgID: idPtr(project.OrgID), ProjectID: idPtr(id), Action: audit.ActionProjectLogLimit,
			Detail: map[string]any{"from": logLimitDetail(before), "to": logLimitDetail(limit)}})
		s.pushLogLimits(ctx, id)
	}
	s.writeLogLimit(w, r, id)
}

// validZone accepts an IANA name. LoadLocation takes "" and "Local" too, which
// would mean another zone on the host.
func validZone(tz string) bool {
	if tz == "" || tz == "Local" || len(tz) > 64 {
		return false
	}
	_, err := time.LoadLocation(tz)
	return err == nil
}

func sameLogLimit(a, b *store.LogLimit) bool {
	return a == b || a != nil && b != nil && *a == *b
}

func logLimitDetail(l *store.LogLimit) any {
	if l == nil {
		return "no limit"
	}
	return fmt.Sprintf("%d days, %02d:00 %s", l.Days, l.Hour, l.TZ)
}

// pushLogLimits tells the project's hosts now; the others ask themselves with
// their services report.
func (s *Server) pushLogLimits(ctx context.Context, projectID uuid.UUID) {
	if s.Hub == nil {
		return
	}
	hosts, err := s.Store.ListLogChecks(ctx, projectID)
	if err != nil {
		s.logger().Error("log limit hosts not read")
		return
	}
	for _, h := range hosts {
		go s.Hub.PushLogLimits(context.WithoutCancel(ctx), h.HostID)
	}
}

func (s *Server) writeLogLimit(w http.ResponseWriter, r *http.Request, projectID uuid.UUID) {
	view, err := s.logLimitView(r.Context(), projectID)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeOK(w, http.StatusOK, view)
}

func (s *Server) logLimitView(ctx context.Context, projectID uuid.UUID) (logLimitView, error) {
	project, err := s.Store.GetProject(ctx, projectID)
	if err != nil {
		return logLimitView{}, err
	}
	out := logLimitView{LogLimit: project.LogLimit, DeployDays: s.deployLinesDays(), Hosts: []logLimitHost{}}
	if project.LogLimit == nil {
		return out, nil
	}
	now := s.now()
	next := nextLogCheck(*project.LogLimit, now)
	out.DeployDays, out.NextCheck = min(out.DeployDays, project.LogLimit.Days), &next
	checks, err := s.Store.ListLogChecks(ctx, projectID)
	if err != nil {
		return logLimitView{}, err
	}
	byEntry, err := s.Store.EntryHosts(ctx, projectID)
	if err != nil {
		return logLimitView{}, err
	}
	var running []uuid.UUID
	for _, hosts := range byEntry {
		running = append(running, hosts...)
	}
	for _, c := range checks {
		if c.Apps.At == nil && !slices.Contains(running, c.HostID) {
			continue // nothing of the project there
		}
		host, err := s.Store.GetHost(ctx, c.HostID)
		if err != nil {
			return logLimitView{}, err
		}
		item := logLimitHost{HostID: host.ID, Name: host.Name, logLimitState: logStateOf(host, c.Apps, project.LogLimit.Days, now)}
		served, err := s.edgeServes(ctx, host)
		if err != nil {
			return logLimitView{}, err
		}
		if slices.Contains(served, projectID) {
			web := logStateOf(host, c.Web, project.LogLimit.Days, now)
			item.Web = &web
		}
		out.Hosts = append(out.Hosts, item)
	}
	return out, nil
}

func logStateOf(host store.Host, c store.LogCheck, days int, now time.Time) logLimitState {
	out := logLimitState{State: logLimitWaiting, CheckedAt: c.At}
	switch {
	case host.Programs == nil || !host.Programs.LogLimits:
		out.State = logLimitUpgrade
	case c.At == nil:
	case now.Sub(*c.At) > store.LogCheckGap:
		out.State = logLimitStale
	case c.Reason != "":
		out.State, out.Entry, out.Reason = logLimitFailed, c.Entry, c.Reason
	case c.Since != nil && c.Days <= days:
		out.State, out.Since = logLimitHolds, c.Since
	}
	return out
}

// nextLogCheck is the next time the clock of the limit's zone shows its hour.
func nextLogCheck(l store.LogLimit, now time.Time) time.Time {
	zone, err := time.LoadLocation(l.TZ)
	if err != nil {
		zone = time.UTC // as the agent does
	}
	local := now.In(zone)
	next := time.Date(local.Year(), local.Month(), local.Day(), l.Hour, 0, 0, 0, zone)
	if !next.After(now) {
		next = time.Date(local.Year(), local.Month(), local.Day()+1, l.Hour, 0, 0, 0, zone)
	}
	return next.UTC()
}

// edgeServes is the projects with an address the host's web server answers, or
// none while it is off.
func (s *Server) edgeServes(ctx context.Context, host store.Host) ([]uuid.UUID, error) {
	edge, err := s.Store.GetHostEdge(ctx, host.ID)
	if errors.Is(err, store.ErrNotFound) || err == nil && !edge.Enabled {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	routes, err := s.servedRoutes(ctx, host)
	if err != nil {
		return nil, err
	}
	var out []uuid.UUID
	for _, r := range routes {
		if !slices.Contains(out, r.ProjectID) {
			out = append(out, r.ProjectID)
		}
	}
	return out, nil
}

// HostLogLimits is what a host keeps: the limits of the projects that may
// deploy to it, and for its web server the shortest of those with an address
// there, because one log holds the visits of all.
func (s *Server) HostLogLimits(ctx context.Context, host store.Host) (agentws.LogLimits, error) {
	out := agentws.LogLimits{Projects: []agentws.ProjectLogLimit{}}
	rows, err := s.Store.ListHostLogLimits(ctx, host.ID)
	if err != nil || len(rows) == 0 {
		return out, err
	}
	for _, l := range rows {
		out.Projects = append(out.Projects, agentws.ProjectLogLimit{Project: l.Slug, LogLimit: l.LogLimit})
	}
	served, err := s.edgeServes(ctx, host)
	if err != nil {
		return out, err
	}
	rows = slices.DeleteFunc(rows, func(l store.HostLogLimit) bool { return !slices.Contains(served, l.ProjectID) })
	if len(rows) > 0 {
		shortest := slices.MinFunc(rows, func(a, b store.HostLogLimit) int { return cmp.Compare(a.Days, b.Days) }).LogLimit
		out.Edge = &shortest
	}
	return out, nil
}

// --- what the hosts report ---------------------------------------------------

func logLimitSubject(hostID uuid.UUID, projectID *uuid.UUID) string {
	if projectID == nil {
		return hostID.String() + ":web"
	}
	return hostID.String() + ":" + projectID.String()
}

// logLimitProblems is what a failed check says; %s is the app or the web
// server. Only a service that is down waits for a person: the agent tries the
// rest again the next day.
var logLimitProblems = map[string]string{
	"unhealthy": "%s did not become healthy in a new container, so the one of before runs again and keeps its old log. The agent tries again the next day.",
	"down":      "%s could not be started again and may be down. Deploy it again.",
	"busy":      "%s was busy for the whole hour, with another task or a job that still runs. The agent tries again the next day.",
	"refused":   "The host's policy or the container's settings do not allow a new container for %s. Check the host's policy, or deploy again.",
	"failed":    "Docker did not answer as expected for %s. The agent tries again the next day.",
}

// LogCheckHook keeps a host's check of the logs' age limit and shows a failed
// one in the bell.
func (s *Server) LogCheckHook(ctx context.Context, hostID uuid.UUID, slug string, check store.LogCheck) {
	projectID, saved, err := s.Store.SaveLogCheck(ctx, hostID, slug, check)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.logger().Error("log check not saved", "host_id", hostID.String())
	}
	if err != nil || !saved {
		return
	}
	host, err := s.Store.GetHost(ctx, hostID)
	if err != nil {
		return
	}
	whose, what := "the web server", "The web server"
	if projectID != nil {
		project, err := s.Store.GetProject(ctx, *projectID)
		if err != nil {
			return
		}
		whose, what = project.Name, cmp.Or(check.Entry, "An app")
	}
	subject := logLimitSubject(hostID, projectID)
	if check.Reason == "" {
		s.resolveProblem(ctx, store.ProblemLogLimit, subject, "Old logs of "+whose+" are deleted on "+host.Name, "The last check kept the limit.")
		return
	}
	level := store.ProblemHeadsUp
	if check.Reason == "down" {
		level = store.ProblemNeedsAction
	}
	id := hostID
	s.openProblem(ctx, store.ProblemOpen{Kind: store.ProblemLogLimit, Subject: subject, OrgID: host.OrgID, HostID: &id, ProjectID: projectID,
		Level: level, Title: "Old logs of " + whose + " were not deleted on " + host.Name, Detail: fmt.Sprintf(logLimitProblems[check.Reason], what)})
}

// sweepLogLimits resolves the problems of a limit that is gone: turned off, or
// its host is, or the project may no longer deploy there.
func (s *Server) sweepLogLimits(ctx context.Context) {
	open, err := s.Store.ListProblems(ctx, store.ProblemFilter{All: true, Kind: store.ProblemLogLimit})
	if err != nil {
		s.logger().Error("problem sweep failed", "kind", store.ProblemLogLimit)
		return
	}
	for _, p := range open {
		if p.ResolvedAt != nil || p.HostID == nil {
			continue
		}
		host, err := s.Store.GetHost(ctx, *p.HostID)
		if err != nil {
			continue
		}
		held := false
		if host.RevokedAt == nil && host.ArchivedAt == nil {
			now, err := s.HostLogLimits(ctx, host)
			if err != nil {
				continue
			}
			held = now.Edge != nil
			if p.ProjectID != nil {
				project, err := s.Store.GetProject(ctx, *p.ProjectID)
				if err != nil && !errors.Is(err, store.ErrNotFound) {
					continue
				}
				held = err == nil && slices.ContainsFunc(now.Projects, func(l agentws.ProjectLogLimit) bool { return l.Project == project.Slug })
			}
		}
		if !held {
			s.resolveProblem(ctx, store.ProblemLogLimit, p.Subject, "", "No longer checked: the limit no longer counts on this host.")
		}
	}
}

// SweepLogTails empties the lines saved with deploys that are past their limit.
func (s *Server) SweepLogTails(ctx context.Context) {
	if _, err := s.Store.ForgetLogTails(ctx, s.now(), s.deployLinesDays()); err != nil {
		s.logger().Error("saved deploy lines not emptied", "sqlstate", dbErrCode(err))
	}
}

// logLimitHref is where a person looks at it: the project's setting, or the
// host's web server.
func logLimitHref(p store.Problem) string {
	if p.ProjectID == nil {
		return "/hosts/" + p.HostID.String() + "?tab=policy#edge"
	}
	return "/projects/" + p.ProjectID.String() + "?tab=settings#log-limit"
}
