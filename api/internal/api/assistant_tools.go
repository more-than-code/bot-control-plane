package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/agent"
	"github.com/more-than-code/product-kit/server/feedback"
)

// The assistant's tools (docs/spec-support-agent.md, D13 and D14, and
// docs/spec-deploy-agent.md). Each lookup runs the route the console uses, for the
// same person, and passes on only the fields named here. What reads log lines is
// in assistant_logs.go, and what prepares a change in assistant_prepare.go.

const (
	toolLinkPage = "link_page"

	assistantRows = 30
	assistantText = 300 // characters of a text a program or a person wrote
)

var (
	errAssistantInput   = errors.New("that input is not valid: use ids and names another tool returned")
	errAssistantMissing = errors.New("not found: the id or name is wrong, or this person cannot see it")
	errAssistantDenied  = errors.New("this person's role does not allow reading this")
	errAssistantRead    = errors.New("this could not be read right now")
	errAssistantAway    = errors.New("the host or the registry did not answer, so this could not be read right now")
	// Asked for before the answer, a card would stand above it and be asked for
	// again below it.
	errAssistantUnanswered = errors.New("nothing was shown: write your answer to the person first, then call this again")
	// The answer is on the screen already, so a failed button must not bring it a
	// second time.
	errAssistantButton  = errors.New("no button was shown, the id or page is wrong. Your answer is on the person's screen: do not write it again and write nothing about the button. Only look up the id and call this again, or stop")
	errAssistantReports = errors.New("reports cannot be sent from here right now: tell the person to write to support@deploybot.dev")
)

// assistantRead is a tool's answer. Now is what "how long ago" is told from.
type assistantRead struct {
	Now time.Time `json:"now"`
	// Count is how many rows there are, those left out too: the model counts a
	// long list wrongly. Nil when the API has more than one page.
	Count *int `json:"count,omitempty"`
	// More is set when rows were left out; query narrows the list.
	More  bool `json:"more,omitempty"`
	Items any  `json:"items"`
}

// memoryResponse is a ResponseWriter that keeps what an in-process read wrote.
type memoryResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (m *memoryResponse) Header() http.Header { return m.header }
func (m *memoryResponse) WriteHeader(status int) {
	if m.status == 0 {
		m.status = status
	}
}
func (m *memoryResponse) Write(b []byte) (int, error) {
	m.WriteHeader(http.StatusOK)
	return m.body.Write(b)
}

// answer is the API's envelope as an in-process call reads it.
type answer struct {
	Code    string          `json:"code"`
	Msg     string          `json:"msg"`
	Payload json.RawMessage `json:"payload"`
}

func (m *memoryResponse) envelope() (answer, bool) {
	var a answer
	return a, json.Unmarshal(m.body.Bytes(), &a) == nil
}

// asAssistant is ctx with the assistant acting for the turn's person: an
// agent's session, with every audit row it causes marked. action is the id of
// the change being prepared, or "".
func (t *assistantTurn) asAssistant(ctx context.Context, action string) (context.Context, principal) {
	p := principal{User: t.p.User, Session: store.Session{UserID: t.p.User.ID, Kind: store.KindAssistant}}
	return audit.WithAssistant(withPrincipal(ctx, p), t.chat.String(), action), p
}

// dispatch runs one route of the API as the assistant acting for the turn's
// person. It is the only way from a tool to a handler, and refuses what the
// route's wrapper refuses to an AI app. ctx carries the permission checks, as on
// the person's own request. pattern is the route as contractRoutes lists it, path
// holds the values of its {names}, and body is nil for a GET.
func (t *assistantTurn) dispatch(ctx context.Context, action, pattern string, path map[string]string, query url.Values, body any) (answer, int, error) {
	routes := contractRoutes()
	i := slices.IndexFunc(routes, func(rt route) bool { return rt.pattern == pattern })
	if i < 0 || routes[i].public {
		return answer{}, 0, errAssistantDenied
	}
	ctx, p := t.asAssistant(ctx, action)
	method, _, _ := strings.Cut(pattern, " ")
	if routes[i].refusesAgent(method) {
		code := "forbidden"
		t.s.auditOK(ctx, p, store.AuditRow{Action: audit.ActionDelegatedDenied, Decision: audit.DecisionDenied, ErrorCode: &code, Detail: map[string]any{"route": pattern}})
		return answer{}, 0, errAssistantDenied
	}
	var sent bytes.Buffer
	if body != nil && json.NewEncoder(&sent).Encode(body) != nil {
		return answer{}, 0, errAssistantRead
	}
	r, err := http.NewRequestWithContext(ctx, method, "/?"+query.Encode(), &sent)
	if err != nil {
		return answer{}, 0, errAssistantRead
	}
	r.Header.Set("Content-Type", "application/json")
	r.Pattern = pattern
	for name, value := range path {
		r.SetPathValue(name, value)
	}
	w := &memoryResponse{header: http.Header{}}
	routes[i].fn(t.s, w, r)
	env, ok := w.envelope()
	if !ok {
		return answer{}, 0, errAssistantRead
	}
	return env, w.status, nil
}

// read is dispatch for a route that changes nothing: dst takes the payload. A
// refusal becomes one of the fixed errors above: the handler's own words stay
// here.
func (t *assistantTurn) read(ctx context.Context, pattern string, path map[string]string, query url.Values, body, dst any) error {
	// A route that decides for itself (delegatedHandler) answers an agent with a
	// plan, which only prepare may ask for.
	if !slices.ContainsFunc(contractRoutes(), func(rt route) bool { return rt.pattern == pattern && rt.delegated == delegatedAllow }) {
		return errAssistantDenied
	}
	env, _, err := t.dispatch(ctx, "", pattern, path, query, body)
	if err != nil {
		return err
	}
	switch env.Code {
	case "ok":
		if json.Unmarshal(env.Payload, dst) != nil {
			return errAssistantRead
		}
		return nil
	case "not_found":
		return errAssistantMissing
	case "forbidden":
		return errAssistantDenied
	case "bad_request":
		return errAssistantInput
	case "unavailable", "timeout":
		return errAssistantAway
	}
	return errAssistantRead
}

// assistantInput is every tool's input; each reads its own fields.
type assistantInput struct {
	ProjectID string `json:"project_id"`
	OrgID     string `json:"org_id"`
	HostID    string `json:"host_id"`
	ServiceID string `json:"service_id"`
	DeployID  string `json:"deploy_id"`
	Entry     string `json:"entry"`
	Query     string `json:"query"`
	Page      string `json:"page"`
	ID        string `json:"id"`
	Version   string `json:"version"`

	// Of the tools in assistant_setup.go.
	Action   string                     `json:"action"`
	NewName  string                     `json:"new_name"`
	Settings map[string]json.RawMessage `json:"settings"`
	EnvSet   string                     `json:"env_set"`
	Values   map[string]*string         `json:"values"`
	Routes   []assistantRouteIn         `json:"routes"`
	Checks   []assistantCheckIn         `json:"checks"`

	// Of the tools in assistant_request_tools.go.
	Projects       []assistantProjectIn `json:"projects"`
	HostIDs        []string             `json:"host_ids"`
	Access         string               `json:"access"`
	DomainID       string               `json:"domain_id"`
	Codes          []string             `json:"codes"`
	Database       string               `json:"database"`
	AddressSetting string               `json:"address_setting"`
	Network        *string              `json:"network"`
	Networks       *[]string            `json:"networks"`
	Schemas        *[]string            `json:"schemas"`
	Schedule       *assistantScheduleIn `json:"schedule"`
	KeepHourlyDays *int                 `json:"keep_hourly_days"`
	KeepDailyDays  *int                 `json:"keep_daily_days"`
	Test           *string              `json:"test"`
	BackupID       string               `json:"backup_id"`
	FromDatabase   string               `json:"from_database"`
	FromProjectID  string               `json:"from_project_id"`
	Mode           string               `json:"mode"`
	Volume         string               `json:"volume"`
	ToVolume       string               `json:"to_volume"`
	FromHostID     string               `json:"from_host_id"`
	ToHostID       string               `json:"to_host_id"`
}

// uuidIn is the id as the model gave it, or false.
func uuidIn(s string) bool { _, err := uuid.Parse(s); return err == nil }

func (in assistantInput) matches(names ...string) bool {
	q := strings.ToLower(strings.TrimSpace(in.Query))
	return q == "" || slices.ContainsFunc(names, func(n string) bool { return strings.Contains(strings.ToLower(n), q) })
}

// foreignText is a text or a name that a program or another person wrote, as
// D13 lets the agent have it.
func foreignText(s string) string {
	return clipText(cleanText(logPreview.ReplaceAllString(s, "…")), assistantText)
}

// listed is rows cut to the most a tool returns. more says that the API has rows
// beyond these.
func listed[T any](t *assistantTurn, rows []T, more bool) assistantRead {
	var count *int
	if n := len(rows); !more {
		count = &n
	}
	if len(rows) > assistantRows {
		rows, more = rows[:assistantRows], true
	}
	return assistantRead{Now: t.s.now().UTC().Truncate(time.Second), Count: count, More: more, Items: nonNilSlice(rows)}
}

const (
	propProject = `"project_id":{"type":"string","description":"A project's id, from list_projects."}`
	propOrg     = `"org_id":{"type":"string","description":"An organization's id, from list_projects."}`
	propHost    = `"host_id":{"type":"string","description":"A host's id, from list_hosts."}`
	propEntry   = `"entry":{"type":"string","description":"The name of a catalog entry, from list_services."}`
	propService = `"service_id":{"type":"string","description":"A service's id, from list_services."}`
	propDeploy  = `"deploy_id":{"type":"string","description":"A deploy's id, from deploy_history."}`
	propQuery   = `"query":{"type":"string","description":"Only the rows whose name holds this text."}`
)

func objectSchema(required string, props ...string) json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` + strings.Join(props, ",") + `},"required":[` + required + `],"additionalProperties":false}`)
}

type assistantToolSpec struct {
	name, description string
	schema            json.RawMessage
	run               func(*assistantTurn, context.Context, assistantInput) (any, error)
}

// assistantReads are the lookups, in the order the model sees them. A function,
// since a tool finds its route in contractRoutes, which leads back here.
func assistantReads() []assistantToolSpec {
	return append([]assistantToolSpec{
		{"list_projects", "The person's organizations and projects, with their ids and the person's role in each. Start here to find an id.",
			objectSchema(""), (*assistantTurn).listProjects},
		{"current_page", "The console page the person has open: what kind of page, and the project, host or organization it shows. Use it when they say \"this\" or \"here\".",
			objectSchema(""), (*assistantTurn).currentPage},
		{"list_hosts", "The hosts of a project, or of an organization the person owns or administers: how many there are and how many have each status, and for each its status, last seen, agent version and system. Give one of the two ids.",
			objectSchema("", propProject, propOrg, propQuery), (*assistantTurn).listHosts},
		{"list_services", "A project's catalog entries (what it may deploy) with their image and last deploy, and the services seen on its hosts with their state and health.",
			objectSchema(`"project_id"`, propProject, propQuery), (*assistantTurn).listServices},
		{"deploy_history", "The newest deploys of one catalog entry on one host: when, how it ended, which version it was and why it failed.",
			objectSchema(`"project_id","entry","host_id"`, propProject, propEntry, propHost), (*assistantTurn).deployHistory},
		{"list_problems", "The open problems of a project, or of an organization the person owns or administers. Give one of the two ids.",
			objectSchema("", propProject, propOrg), (*assistantTurn).listProblems},
		{"check_readiness", "Whether a catalog entry can be deployed, check by check: ok, or missing. Give the host when it is about one host.",
			objectSchema(`"project_id","entry"`, propProject, propEntry, propHost), (*assistantTurn).checkReadiness},
		{"get_entry", "The settings of one catalog entry: its image and version, ports, the names of its env sets and volumes, whether it has a health check, and the hosts it was seen on.",
			objectSchema(`"project_id","entry"`, propProject, propEntry), (*assistantTurn).getEntry},
		{"entry_status", "How one catalog entry runs on one host now: its state, running since when, how often it restarted, the image version, and how its last deploy ended. Asks the host.",
			objectSchema(`"project_id","entry","host_id"`, propProject, propEntry, propHost), (*assistantTurn).entryStatus},
		{toolEntryLogs, "The newest log lines of one catalog entry on one host. Asks the host. Use it only when status, deploys and health do not answer the question. Together with deploy_detail at most twice in one answer.",
			objectSchema(`"project_id","entry","host_id"`, propProject, propEntry, propHost), (*assistantTurn).entryLogs},
		{toolDeployDetail, "One deploy: how it ended, why, and the last log lines kept with it. Use it to say why a deploy failed. Together with entry_logs at most twice in one answer.",
			objectSchema(`"project_id","entry","host_id","deploy_id"`, propProject, propEntry, propHost, propDeploy), (*assistantTurn).deployDetail},
		{"health_history", "The health checks of one service in the last 24 hours, newest first. Checks in a row with the same result are one row, with how many they were.",
			objectSchema(`"service_id"`, propService), (*assistantTurn).healthHistory},
		{"list_image_versions", "The newest versions (tags) of a catalog entry's image in its registry.",
			objectSchema(`"project_id","entry"`, propProject, propEntry), (*assistantTurn).listImageVersions},
		{"list_routes", "The web addresses of a project, and the entry and port each leads to.",
			objectSchema(`"project_id"`, propProject), (*assistantTurn).listRoutes},
		{"list_my_reports", "The titles and dates of the newest reports about Deploybot that the person has sent, from here or from anywhere else. Look here before you propose a report.",
			objectSchema(""), (*assistantTurn).listMyReports},
	}, assistantRequestReads()...)
}

func assistantToolNames() []string {
	var names []string
	for _, spec := range slices.Concat(assistantReads(), assistantPrepares()) {
		names = append(names, spec.name)
	}
	return append(names, toolLinkPage, feedback.ToolPropose)
}

// tools are the turn's tools.
func (t *assistantTurn) tools() []agent.Tool {
	var out []agent.Tool
	add := func(spec assistantToolSpec, ends func(any) bool) {
		out = append(out, agent.Tool{
			Name: spec.name, Description: spec.description, SchemaJSON: spec.schema, Schema: schemaMap(spec.schema), EndsTurn: ends,
			Run: func(ctx context.Context, raw json.RawMessage) (any, error) {
				var in assistantInput
				dec := json.NewDecoder(bytes.NewReader(raw))
				dec.DisallowUnknownFields()
				if len(bytes.TrimSpace(raw)) > 0 && dec.Decode(&in) != nil {
					return nil, errAssistantInput
				}
				return spec.run(t, ctx, in)
			},
			ModelOutput: assistantModelText,
		})
	}
	for _, spec := range assistantReads() {
		add(spec, nil)
	}
	// A card ends the answer only below a text: a card alone says nothing.
	answered := t.answered
	if t.mayPrepare {
		for _, spec := range assistantPrepares() {
			add(spec, func(any) bool { return answered() })
			out[len(out)-1].ModelOutput = func(agent.Call, any) string { return cardOnScreen }
		}
	}
	add(assistantToolSpec{toolLinkPage, "Shows a button that opens one console page. Write your answer first and call this last.",
		objectSchema(`"page"`, `"page":{"type":"string","enum":["`+strings.Join(assistantPageNames(), `","`)+`"]}`,
			`"id":{"type":"string","description":"The id of the project, host or organization, for a page whose name starts with project, host or organization."}`),
		(*assistantTurn).linkPage},
		func(any) bool { return answered() })
	link := out[len(out)-1].Run
	out[len(out)-1].Run = func(ctx context.Context, raw json.RawMessage) (any, error) {
		if t.out != nil && !answered() {
			return nil, errAssistantUnanswered
		}
		v, err := link(ctx, raw)
		if err != nil {
			if answered() && (errors.Is(err, errAssistantInput) || errors.Is(err, errAssistantMissing)) {
				return nil, errAssistantButton
			}
			return nil, err
		}
		// One step may ask for the same button twice. The page shows nothing for
		// an empty one, and the turn still ends.
		href := v.(pageLink).Href
		if slices.Contains(t.links, href) {
			return pageLink{}, nil
		}
		t.links = append(t.links, href)
		return v, nil
	}
	out[len(out)-1].ModelOutput = func(agent.Call, any) string { return "The button is on the person's screen." }

	report := feedback.ProposeTool(
		"Shows the person a report about Deploybot itself that they can change and send. It sends nothing. Use it when what they did, what happened and what they expected are clear. Write your answer first and call this last.",
		func(p feedback.Proposal) string {
			if p.Report == nil {
				return "The report needs a title and details. Nothing was shown."
			}
			return "The report is on the person's screen. It is not sent: only they can send it."
		})
	propose := report.Run
	report.Run = func(ctx context.Context, raw json.RawMessage) (any, error) {
		if !t.s.Feedback.available(ctx) {
			return nil, errAssistantReports
		}
		if t.out != nil && !answered() {
			return nil, errAssistantUnanswered
		}
		if t.reported {
			return feedback.Proposal{}, nil
		}
		v, err := propose(ctx, raw)
		if p, ok := v.(feedback.Proposal); ok && p.Report != nil {
			t.reported = true
			p.Report.Title, p.Report.Details = t.clean(p.Report.Title), t.clean(p.Report.Details)
		}
		return v, err
	}
	report.EndsTurn = func(output any) bool {
		p, _ := output.(feedback.Proposal)
		return (p.Report != nil || t.reported) && answered()
	}
	return append(out, report)
}

// answered says that the turn has written something for the person.
func (t *assistantTurn) answered() bool { return t.out != nil && t.out.Text() != "" }

// assistantModelText is a result as the model gets it. The kit has one limit for
// every tool, the one for log lines; any other result keeps its own.
func assistantModelText(_ agent.Call, output any) string {
	if log, ok := output.(assistantLog); ok {
		return log.text()
	}
	raw, err := jsonPlain(output)
	if err != nil {
		return "The result could not be read."
	}
	return clipText(raw, assistantToolChars)
}

// jsonPlain is v as JSON with <, > and & as they are.
func jsonPlain(v any) (string, error) {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	err := enc.Encode(v)
	return strings.TrimSpace(b.String()), err
}

func schemaMap(raw json.RawMessage) map[string]any {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		panic("assistant: a tool's schema: " + err.Error())
	}
	return m
}

type assistantNamed struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Role  string `json:"role,omitempty"`
	OrgID string `json:"org_id,omitempty"`
}

func (t *assistantTurn) listProjects(ctx context.Context, _ assistantInput) (any, error) {
	projects, err := t.s.Store.ListAllProjects(ctx, t.p.User.ID)
	if err != nil {
		return nil, errAssistantRead
	}
	orgs, err := t.s.Store.ListUserOrgs(ctx, t.p.User.ID)
	if err != nil {
		return nil, errAssistantRead
	}
	var ps, os []assistantNamed
	for _, p := range projects {
		ps = append(ps, assistantNamed{ID: p.ID.String(), Name: foreignText(p.Name), Role: p.Role, OrgID: p.OrgID.String()})
	}
	for _, o := range orgs {
		os = append(os, assistantNamed{ID: o.ID.String(), Name: foreignText(o.Name), Role: o.Role})
	}
	return struct {
		Organizations assistantRead `json:"organizations"`
		Projects      assistantRead `json:"projects"`
	}{listed(t, os, false), listed(t, ps, false)}, nil
}

type assistantReport struct {
	Title  string    `json:"title"`
	SentAt time.Time `json:"sent_at"`
}

// listMyReports gives titles and dates only (Joe, 2026-12-29). It reads the
// store, since the route refuses an agent: it answers with the reports' text.
func (t *assistantTurn) listMyReports(ctx context.Context, _ assistantInput) (any, error) {
	reports, next, err := t.s.Store.ListReports(ctx, t.p.User.ID, reportPage, nil)
	if err != nil {
		return nil, errAssistantRead
	}
	var out []assistantReport
	for _, r := range reports {
		out = append(out, assistantReport{Title: foreignText(r.Title), SentAt: r.CreatedAt})
	}
	return listed(t, out, next != nil), nil
}

type assistantHost struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	Status       string     `json:"status"`
	LastSeenAt   *time.Time `json:"last_seen_at"`
	AgentVersion string     `json:"agent_version"`
	OS           string     `json:"os"`
	Arch         string     `json:"arch"`
}

// scope is the route and path of a list that takes a project or an
// organization.
func (in assistantInput) scope(project, org string) (pattern string, path map[string]string, err error) {
	switch {
	case uuidIn(in.ProjectID) && in.OrgID == "":
		return project, map[string]string{"id": in.ProjectID}, nil
	case uuidIn(in.OrgID) && in.ProjectID == "":
		return org, map[string]string{"id": in.OrgID}, nil
	}
	return "", nil, errAssistantInput
}

func (t *assistantTurn) listHosts(ctx context.Context, in assistantInput) (any, error) {
	pattern, path, err := in.scope("GET /v1/projects/{id}/hosts", "GET /v1/orgs/{id}/hosts")
	if err != nil {
		return nil, err
	}
	var got struct {
		Items []assistantHost `json:"items"`
		Next  *string         `json:"next_cursor"`
	}
	if err := t.read(ctx, pattern, path, url.Values{"limit": {"200"}}, nil, &got); err != nil {
		return nil, err
	}
	rows := slices.DeleteFunc(got.Items, func(h assistantHost) bool { return !in.matches(h.Name) })
	statuses := map[string]int{}
	for i, h := range rows {
		statuses[h.Status]++
		rows[i].Name, rows[i].AgentVersion = foreignText(h.Name), foreignText(h.AgentVersion)
		rows[i].OS, rows[i].Arch = foreignText(h.OS), foreignText(h.Arch)
	}
	list := listed(t, rows, got.Next != nil)
	if list.Count == nil {
		statuses = nil // of one page only
	}
	return struct {
		Statuses map[string]int `json:"count_by_status,omitempty"`
		assistantRead
	}{statuses, list}, nil
}

type assistantEntry struct {
	Name           string     `json:"name"`
	Kind           string     `json:"kind"`
	Image          string     `json:"image,omitempty"`
	LastDeployedAt *time.Time `json:"last_deployed_at"`
}

type assistantService struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Kind          string     `json:"kind"`
	Entry         *string    `json:"entry,omitempty"`
	HostID        string     `json:"host_id"`
	Host          string     `json:"host"`
	HostStatus    string     `json:"host_status"`
	Health        string     `json:"health"`
	LastCheckedAt *time.Time `json:"last_checked_at,omitempty"`
	GoneAt        *time.Time `json:"gone_at,omitempty"`
}

func (t *assistantTurn) listServices(ctx context.Context, in assistantInput) (any, error) {
	if !uuidIn(in.ProjectID) {
		return nil, errAssistantInput
	}
	path := map[string]string{"id": in.ProjectID}
	var catalog struct {
		Items []struct {
			assistantEntry
			Spec struct {
				Image string `json:"image"`
			} `json:"spec"`
		} `json:"items"`
	}
	if err := t.read(ctx, "GET /v1/projects/{id}/catalog", path, nil, nil, &catalog); err != nil {
		return nil, err
	}
	var entries []assistantEntry
	for _, e := range catalog.Items {
		if in.matches(e.Name) {
			e.Name, e.Image = foreignText(e.Name), foreignText(e.Spec.Image)
			entries = append(entries, e.assistantEntry)
		}
	}
	services, more, err := t.services(ctx, in)
	if err != nil {
		return nil, err
	}
	return struct {
		Entries  assistantRead `json:"catalog_entries"`
		Services assistantRead `json:"services"`
	}{listed(t, entries, false), listed(t, services, more)}, nil
}

// services are the services seen on the hosts of the project that match the
// query, and whether there are more than one page holds.
func (t *assistantTurn) services(ctx context.Context, in assistantInput) ([]assistantService, bool, error) {
	var seen struct {
		Items []struct {
			ID          string  `json:"id"`
			Name        string  `json:"name"`
			DisplayName *string `json:"display_name"`
			Kind        string  `json:"kind"`
			Entry       *string `json:"catalog_entry"`
			HostID      string  `json:"host_id"`
			HostName    string  `json:"host_name"`
			HostStatus  string  `json:"host_status"`
			Health      struct {
				Status        string     `json:"status"`
				LastCheckedAt *time.Time `json:"last_checked_at"`
			} `json:"health"`
			GoneAt *time.Time `json:"gone_at"`
		} `json:"items"`
		Next *string `json:"next_cursor"`
	}
	if err := t.read(ctx, "GET /v1/projects/{id}/services", map[string]string{"id": in.ProjectID}, url.Values{"limit": {"100"}}, nil, &seen); err != nil {
		return nil, false, err
	}
	var services []assistantService
	for _, v := range seen.Items {
		if v.DisplayName != nil && *v.DisplayName != "" {
			v.Name = *v.DisplayName
		}
		if in.matches(v.Name, v.HostName) && (in.Entry == "" || v.Entry != nil && *v.Entry == in.Entry) {
			if v.Entry != nil {
				*v.Entry = foreignText(*v.Entry)
			}
			services = append(services, assistantService{ID: v.ID, Name: foreignText(v.Name), Kind: foreignText(v.Kind), Entry: v.Entry,
				HostID: v.HostID, Host: foreignText(v.HostName), HostStatus: v.HostStatus,
				Health: v.Health.Status, LastCheckedAt: v.Health.LastCheckedAt, GoneAt: v.GoneAt})
		}
	}
	return services, seen.Next != nil, nil
}

type assistantDeploy struct {
	ID         string     `json:"id"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
	Outcome    string     `json:"outcome"`
	// Version is the image's digest.
	Version string `json:"version,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// routeEntry is a catalog entry's route.
const routeEntry = "GET /v1/projects/{id}/catalog/{name}"

// entryOnHost is the path of a tool about one entry on one host.
func (in assistantInput) entryOnHost() (map[string]string, error) {
	if !uuidIn(in.ProjectID) || !uuidIn(in.HostID) || in.Entry == "" {
		return nil, errAssistantInput
	}
	return map[string]string{"id": in.ProjectID, "name": in.Entry}, nil
}

func (t *assistantTurn) deployHistory(ctx context.Context, in assistantInput) (any, error) {
	path, err := in.entryOnHost()
	if err != nil {
		return nil, err
	}
	var got struct {
		Items []struct {
			assistantDeploy
			Digest string `json:"digest"`
		} `json:"items"`
	}
	if err := t.read(ctx, routeEntry+"/deploys", path, url.Values{"host_id": {in.HostID}}, nil, &got); err != nil {
		return nil, err
	}
	rows := []assistantDeploy{}
	for _, d := range got.Items[:min(len(got.Items), 10)] {
		d.Reason, d.Version = foreignText(d.Reason), foreignText(d.Digest)
		rows = append(rows, d.assistantDeploy)
	}
	return listed(t, rows, len(got.Items) > len(rows)), nil
}

type assistantProblem struct {
	Kind      string    `json:"kind"`
	Level     string    `json:"level"`
	Title     string    `json:"title,omitempty"`
	Detail    string    `json:"detail,omitempty"`
	OpenedAt  time.Time `json:"opened_at"`
	HostID    *string   `json:"host_id,omitempty"`
	ProjectID *string   `json:"project_id,omitempty"`
}

func (t *assistantTurn) listProblems(ctx context.Context, in assistantInput) (any, error) {
	pattern, path, err := in.scope("GET /v1/projects/{id}/problems", "GET /v1/orgs/{id}/problems")
	if err != nil {
		return nil, err
	}
	var got struct {
		Items []assistantProblem `json:"items"`
	}
	if err := t.read(ctx, pattern, path, nil, nil, &got); err != nil {
		return nil, err
	}
	for i, p := range got.Items {
		if p.Kind == store.ProblemHostFile || p.Kind == store.ProblemRegistryLogin {
			// These name a file or a login (D13).
			got.Items[i].Title, got.Items[i].Detail = "", ""
			continue
		}
		got.Items[i].Title, got.Items[i].Detail = foreignText(p.Title), foreignText(p.Detail)
	}
	return listed(t, got.Items, false), nil
}

type assistantCheck struct {
	Check  string `json:"check"`
	Status string `json:"status"`
}

func (t *assistantTurn) checkReadiness(ctx context.Context, in assistantInput) (any, error) {
	if !uuidIn(in.ProjectID) || in.Entry == "" || (in.HostID != "" && !uuidIn(in.HostID)) {
		return nil, errAssistantInput
	}
	query := url.Values{}
	if in.HostID != "" {
		query.Set("host_id", in.HostID)
	}
	var got struct {
		Ready  bool             `json:"ready"`
		Checks []assistantCheck `json:"checks"`
	}
	// The checks' messages name env sets, keys and files, so they stay here.
	if err := t.read(ctx, routeEntry+"/readiness", map[string]string{"id": in.ProjectID, "name": in.Entry}, query, nil, &got); err != nil {
		return nil, err
	}
	return got, nil
}

// assistantThing is the thing a page's {id} names: its kind for the model, and
// the read that proves the person may see it.
var assistantThing = map[string]struct {
	kind string
	get  string
}{
	"/projects/{id}": {"project", "GET /v1/projects/{id}"},
	"/hosts/{id}":    {"host", "GET /v1/hosts/{id}"},
	"/orgs/{id}":     {"organization", "GET /v1/orgs/{id}"},
}

type assistantEntryDetail struct {
	Name           string              `json:"name"`
	Kind           string              `json:"kind"`
	Image          string              `json:"image,omitempty"`
	Ports          []assistantPort     `json:"ports,omitempty"`
	EnvSets        []string            `json:"env_sets,omitempty"`
	Volumes        []string            `json:"volumes,omitempty"`
	HasHealthCheck bool                `json:"has_health_check"`
	LastDeployedAt *time.Time          `json:"last_deployed_at"`
	Hosts          []assistantSeenHost `json:"seen_on_hosts"`
}

type assistantPort struct {
	Host      int  `json:"host"`
	Container int  `json:"container"`
	Public    bool `json:"public,omitempty"`
	Private   bool `json:"private,omitempty"`
}

type assistantSeenHost struct {
	HostID    string `json:"host_id"`
	Host      string `json:"host"`
	ServiceID string `json:"service_id"`
}

// getEntry names an entry's env sets and volumes and says that it has a health
// check. Its command, files, env keys and where a volume is mounted stay here.
func (t *assistantTurn) getEntry(ctx context.Context, in assistantInput) (any, error) {
	if !uuidIn(in.ProjectID) || in.Entry == "" {
		return nil, errAssistantInput
	}
	var got struct {
		Name           string     `json:"name"`
		Kind           string     `json:"kind"`
		LastDeployedAt *time.Time `json:"last_deployed_at"`
		Spec           struct {
			Image   string          `json:"image"`
			Ports   []assistantPort `json:"ports"`
			EnvSets []string        `json:"env_sets"`
			Volumes []struct {
				Name string `json:"name"`
			} `json:"volumes"`
			Healthcheck json.RawMessage `json:"healthcheck"`
		} `json:"spec"`
	}
	if err := t.read(ctx, routeEntry, map[string]string{"id": in.ProjectID, "name": in.Entry}, nil, nil, &got); err != nil {
		return nil, err
	}
	services, _, err := t.services(ctx, assistantInput{ProjectID: in.ProjectID, Entry: got.Name})
	if err != nil {
		return nil, err
	}
	out := assistantEntryDetail{Name: foreignText(got.Name), Kind: got.Kind, Image: foreignText(got.Spec.Image), Ports: got.Spec.Ports,
		HasHealthCheck: len(got.Spec.Healthcheck) > 0 && string(got.Spec.Healthcheck) != "null", LastDeployedAt: got.LastDeployedAt, Hosts: []assistantSeenHost{}}
	for _, set := range got.Spec.EnvSets {
		out.EnvSets = append(out.EnvSets, foreignText(set))
	}
	for _, v := range got.Spec.Volumes {
		out.Volumes = append(out.Volumes, foreignText(v.Name))
	}
	for _, v := range services {
		if v.GoneAt == nil {
			out.Hosts = append(out.Hosts, assistantSeenHost{HostID: v.HostID, Host: v.Host, ServiceID: v.ID})
		}
	}
	return out, nil
}

type assistantStatus struct {
	Now          time.Time        `json:"now"`
	State        string           `json:"state"`
	RunningSince string           `json:"running_since,omitempty"`
	Restarts     int              `json:"restarts"`
	ExitCode     *int             `json:"exit_code,omitempty"`
	ImageDigest  string           `json:"image_digest,omitempty"`
	LastDeploy   *assistantDeploy `json:"last_deploy,omitempty"`
}

func (t *assistantTurn) entryStatus(ctx context.Context, in assistantInput) (any, error) {
	path, err := in.entryOnHost()
	if err != nil {
		return nil, err
	}
	var got struct {
		State     string  `json:"state"`
		Unit      string  `json:"active_state"` // a program's
		StartedAt *string `json:"started_at"`
		Restarts  int     `json:"restart_count"`
		ExitCode  *int    `json:"exit_code"`
		Digest    *string `json:"digest"`
	}
	if err := t.read(ctx, routeEntryStatus, path, nil, map[string]string{"host_id": in.HostID}, &got); err != nil {
		return nil, err
	}
	if got.State == "" {
		got.State = got.Unit
	}
	out := assistantStatus{Now: t.s.now().UTC().Truncate(time.Second), State: foreignText(got.State), Restarts: got.Restarts, ExitCode: got.ExitCode}
	if got.StartedAt != nil && (got.State == "running" || got.State == "active") {
		out.RunningSince = foreignText(*got.StartedAt)
	}
	if got.Digest != nil {
		out.ImageDigest = foreignText(*got.Digest)
	}
	// Only an image entry has deploys; without them the state is the answer.
	if deploys, err := t.deployHistory(ctx, in); err == nil {
		if rows := deploys.(assistantRead).Items.([]assistantDeploy); len(rows) > 0 {
			out.LastDeploy = &rows[0]
		}
	}
	return out, nil
}

// assistantHealth is one or more checks in a row with one result.
type assistantHealth struct {
	From       time.Time `json:"from"`
	To         time.Time `json:"to"`
	Checks     int       `json:"checks"`
	Protocol   string    `json:"protocol"`
	Port       *int      `json:"port,omitempty"`
	Result     string    `json:"result"`
	HTTPStatus *int      `json:"http_status,omitempty"`
}

// healthHistoryRows is the most results the health route gives (handleHealthHistory).
const healthHistoryRows = 1000

func (t *assistantTurn) healthHistory(ctx context.Context, in assistantInput) (any, error) {
	if !uuidIn(in.ServiceID) {
		return nil, errAssistantInput
	}
	var got struct {
		Items []store.HealthPoint `json:"items"`
	}
	if err := t.read(ctx, "GET /v1/services/{id}/health", map[string]string{"id": in.ServiceID}, nil, nil, &got); err != nil {
		return nil, err
	}
	// Newest first, as the route answers. A service can have several checks,
	// whose results come mixed.
	var rows []*assistantHealth
	last := map[uuid.UUID]*assistantHealth{}
	same := func(a, b *int) bool { return a == b || a != nil && b != nil && *a == *b }
	for _, p := range got.Items {
		var check uuid.UUID
		if p.CheckID != nil {
			check = *p.CheckID
		}
		if row := last[check]; row != nil && row.Result == p.Result && same(row.HTTPStatus, p.HTTPStatus) {
			row.From, row.Checks = p.T, row.Checks+1
			continue
		}
		last[check] = &assistantHealth{From: p.T, To: p.T, Checks: 1, Protocol: foreignText(p.Protocol), Port: p.Port, Result: foreignText(p.Result), HTTPStatus: p.HTTPStatus}
		rows = append(rows, last[check])
	}
	// A full answer may have left out older results.
	return listed(t, rows, len(got.Items) >= healthHistoryRows), nil
}

// assistantTags is how many versions of an image the agent gets.
const assistantTags = 20

func (t *assistantTurn) listImageVersions(ctx context.Context, in assistantInput) (any, error) {
	if !uuidIn(in.ProjectID) || in.Entry == "" {
		return nil, errAssistantInput
	}
	var entry struct {
		Spec struct {
			Image string `json:"image"`
		} `json:"spec"`
	}
	if err := t.read(ctx, routeEntry, map[string]string{"id": in.ProjectID, "name": in.Entry}, nil, nil, &entry); err != nil {
		return nil, err
	}
	if entry.Spec.Image == "" {
		return nil, errAssistantInput // a program has no image
	}
	var got tagsPayload
	if err := t.read(ctx, "GET /v1/projects/{id}/image-tags", map[string]string{"id": in.ProjectID}, url.Values{"image": {entry.Spec.Image}}, nil, &got); err != nil {
		return nil, err
	}
	rows := got.Items[:min(len(got.Items), assistantTags)]
	for i := range rows {
		rows[i].Tag = foreignText(rows[i].Tag)
	}
	return struct {
		assistantRead
		// Order is "time" when the newest is first. Some registries do not say
		// when a version was made; then it is "name".
		Order string `json:"order"`
	}{listed(t, rows, got.Truncated || len(got.Items) > len(rows)), got.Order}, nil
}

type assistantRoute struct {
	Hostname string `json:"hostname"`
	Entry    string `json:"entry"`
	Port     int    `json:"port"`
}

func (t *assistantTurn) listRoutes(ctx context.Context, in assistantInput) (any, error) {
	if !uuidIn(in.ProjectID) {
		return nil, errAssistantInput
	}
	var got struct {
		Items []assistantRoute `json:"items"`
	}
	if err := t.read(ctx, "GET /v1/projects/{id}/routes", map[string]string{"id": in.ProjectID}, nil, nil, &got); err != nil {
		return nil, err
	}
	for i, v := range got.Items {
		got.Items[i].Hostname, got.Items[i].Entry = foreignText(v.Hostname), foreignText(v.Entry)
	}
	return listed(t, got.Items, false), nil
}

var assistantTab = regexp.MustCompile(`^[a-z_-]{1,20}$`)

// thing is the name of the project, host or organization, after the check that
// the person may see it.
func (t *assistantTurn) thing(ctx context.Context, route, id string) (assistantNamed, error) {
	var got assistantNamed
	if !uuidIn(id) {
		return got, errAssistantInput
	}
	err := t.read(ctx, assistantThing[route].get, map[string]string{"id": id}, nil, nil, &got)
	return assistantNamed{ID: got.ID, Name: foreignText(got.Name)}, err
}

type assistantPage struct {
	Page string `json:"page"`
	Tab  string `json:"tab,omitempty"`
	Kind string `json:"kind,omitempty"`
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

// currentPage reads the address the browser sent: only a known page's pattern
// is passed on, and an id only when the person may see what it names.
func (t *assistantTurn) currentPage(ctx context.Context, _ assistantInput) (any, error) {
	out := assistantPage{Page: reportRoute(t.page)}
	if out.Page == "" {
		return assistantPage{Page: "unknown"}, nil
	}
	path, query, _ := strings.Cut(t.page, "?")
	query, _, _ = strings.Cut(query, "#")
	if values, err := url.ParseQuery(query); err == nil && assistantTab.MatchString(values.Get("tab")) {
		out.Tab = values.Get("tab")
	}
	thing, ok := assistantThing[out.Page]
	if !ok {
		return out, nil
	}
	path = strings.TrimSuffix(path, "/")
	got, err := t.thing(ctx, out.Page, path[strings.LastIndex(path, "/")+1:])
	if err != nil {
		return out, nil // the pattern alone
	}
	out.Kind, out.ID, out.Name = thing.kind, got.ID, got.Name
	return out, nil
}

// assistantPages are the pages a button may open. A route with {id} needs the
// id of something the person may see.
var assistantPages = []struct{ name, route, tab string }{
	{"projects", "/projects", ""},
	{"project_hosts", "/projects/{id}", "hosts"},
	{"project_catalog", "/projects/{id}", "catalog"},
	{"project_databases", "/projects/{id}", "databases"},
	{"project_members", "/projects/{id}", "members"},
	{"project_settings", "/projects/{id}", "settings"},
	{"host_overview", "/hosts/{id}", "overview"},
	{"host_processes", "/hosts/{id}", "processes"},
	{"host_services", "/hosts/{id}", "services"},
	{"host_check", "/hosts/{id}", "check"},
	{"host_files", "/hosts/{id}", "files"},
	{"host_policy", "/hosts/{id}", "policy"},
	{"host_ssh", "/hosts/{id}", "ssh"},
	{"organization_projects", "/orgs/{id}", "projects"},
	{"organization_hosts", "/orgs/{id}", "hosts"},
	{"organization_members", "/orgs/{id}", "members"},
	{"organization_settings", "/orgs/{id}", "settings"},
	{"help_and_feedback", "/account/help", ""},
	{"my_reports", "/account/reports", ""},
	{"connected_apps", "/account/apps", ""},
	{"passkeys", "/account/passkeys", ""},
	{"profile", "/account/profile", ""},
	{"sign_in_methods", "/account/sign-in", ""},
	{"whats_new", "/whats-new", ""},
}

func assistantPageNames() []string {
	names := make([]string, len(assistantPages))
	for i, p := range assistantPages {
		names[i] = p.name
	}
	return names
}

// pageLink is a button to a console page. The server builds the address (D14).
type pageLink struct {
	Page string `json:"page"`
	Name string `json:"name,omitempty"`
	Href string `json:"href"`
}

func (t *assistantTurn) linkPage(ctx context.Context, in assistantInput) (any, error) {
	i := slices.IndexFunc(assistantPages, func(p struct{ name, route, tab string }) bool { return p.name == in.Page })
	if i < 0 {
		return nil, errAssistantInput
	}
	page := assistantPages[i]
	out := pageLink{Page: page.name, Href: page.route}
	if _, ok := assistantThing[page.route]; ok {
		got, err := t.thing(ctx, page.route, in.ID)
		if err != nil {
			return nil, err
		}
		out.Name, out.Href = got.Name, strings.Replace(page.route, "{id}", got.ID, 1)
	}
	if page.tab != "" {
		out.Href += "?tab=" + page.tab
	}
	return out, nil
}
