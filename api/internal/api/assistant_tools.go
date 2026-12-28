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
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/agent"
	"github.com/more-than-code/product-kit/server/feedback"
)

// The support agent's tools (docs/spec-support-agent.md, D13 and D14). Each
// lookup runs the GET handler the console uses, as the same person, and passes
// on only the fields named here. None of them changes anything.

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
	errAssistantReports = errors.New("reports cannot be sent from here right now: tell the person to write to support@deploybot.dev")
)

// assistantRead is a tool's answer. Now is what "how long ago" is told from.
type assistantRead struct {
	Now   time.Time `json:"now"`
	Items any       `json:"items"`
	// More is set when rows were left out; query narrows the list.
	More bool `json:"more,omitempty"`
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

type assistantHandler func(*Server, http.ResponseWriter, *http.Request)

// read runs a GET handler as the turn's person: ctx carries who they are and
// the permission checks, as on their own request. path holds the values of the
// route's {names} and dst takes the payload. A refusal becomes one of the fixed
// errors above: the handler's own words stay here.
func (t *assistantTurn) read(ctx context.Context, h assistantHandler, path map[string]string, query url.Values, dst any) error {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, "/?"+query.Encode(), nil)
	if err != nil {
		return errAssistantRead
	}
	for name, value := range path {
		r.SetPathValue(name, value)
	}
	w := &memoryResponse{header: http.Header{}}
	h(t.s, w, r)
	var env struct {
		Code    string          `json:"code"`
		Payload json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(w.body.Bytes(), &env) != nil {
		return errAssistantRead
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
	}
	return errAssistantRead
}

// assistantInput is every tool's input; each reads its own fields.
type assistantInput struct {
	ProjectID string `json:"project_id"`
	OrgID     string `json:"org_id"`
	HostID    string `json:"host_id"`
	Entry     string `json:"entry"`
	Query     string `json:"query"`
	Page      string `json:"page"`
	ID        string `json:"id"`
}

// uuidIn is the id as the model gave it, or false.
func uuidIn(s string) bool { _, err := uuid.Parse(s); return err == nil }

func (in assistantInput) matches(names ...string) bool {
	q := strings.ToLower(strings.TrimSpace(in.Query))
	return q == "" || slices.ContainsFunc(names, func(n string) bool { return strings.Contains(strings.ToLower(n), q) })
}

// foreignText is a text or a name that a program or another person wrote, as
// D13 lets the agent have it.
func foreignText(s string) string { return clipText(cleanText(s), assistantText) }

// listed is rows cut to the most a tool returns.
func listed[T any](t *assistantTurn, rows []T, more bool) assistantRead {
	if len(rows) > assistantRows {
		rows, more = rows[:assistantRows], true
	}
	return assistantRead{Now: t.s.now().UTC().Truncate(time.Second), Items: nonNilSlice(rows), More: more}
}

const (
	propProject = `"project_id":{"type":"string","description":"A project's id, from list_projects."}`
	propOrg     = `"org_id":{"type":"string","description":"An organization's id, from list_projects."}`
	propHost    = `"host_id":{"type":"string","description":"A host's id, from list_hosts."}`
	propEntry   = `"entry":{"type":"string","description":"The name of a catalog entry, from list_services."}`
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

// assistantReads are the lookups, in the order the model sees them.
var assistantReads = []assistantToolSpec{
	{"list_projects", "The person's organizations and projects, with their ids and the person's role in each. Start here to find an id.",
		objectSchema(""), (*assistantTurn).listProjects},
	{"current_page", "The console page the person has open: what kind of page, and the project, host or organization it shows. Use it when they say \"this\" or \"here\".",
		objectSchema(""), (*assistantTurn).currentPage},
	{"list_hosts", "The hosts of a project, or of an organization the person owns or administers: online or not, last seen, agent version and system. Give one of the two ids.",
		objectSchema("", propProject, propOrg, propQuery), (*assistantTurn).listHosts},
	{"list_services", "A project's catalog entries (what it may deploy) with their image and last deploy, and the services seen on its hosts with their state and health.",
		objectSchema(`"project_id"`, propProject, propQuery), (*assistantTurn).listServices},
	{"deploy_history", "The newest deploys of one catalog entry on one host: when, how it ended and why it failed.",
		objectSchema(`"project_id","entry","host_id"`, propProject, propEntry, propHost), (*assistantTurn).deployHistory},
	{"list_problems", "The open problems of a project, or of an organization the person owns or administers. Give one of the two ids.",
		objectSchema("", propProject, propOrg), (*assistantTurn).listProblems},
	{"check_readiness", "Whether a catalog entry can be deployed, check by check: ok, or missing. Give the host when it is about one host.",
		objectSchema(`"project_id","entry"`, propProject, propEntry, propHost), (*assistantTurn).checkReadiness},
}

func assistantToolNames() []string {
	var names []string
	for _, spec := range assistantReads {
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
		})
	}
	for _, spec := range assistantReads {
		add(spec, nil)
	}
	// A card ends the answer only below a text: a card alone says nothing.
	answered := func() bool { return t.out != nil && t.out.Text() != "" }
	add(assistantToolSpec{toolLinkPage, "Shows a button that opens one console page. Write your answer first and call this last.",
		objectSchema(`"page"`, `"page":{"type":"string","enum":["`+strings.Join(assistantPageNames(), `","`)+`"]}`,
			`"id":{"type":"string","description":"The id of the project, host or organization, for a page whose name starts with project, host or organization."}`),
		(*assistantTurn).linkPage},
		func(any) bool { return answered() })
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
		v, err := propose(ctx, raw)
		if p, ok := v.(feedback.Proposal); ok && p.Report != nil {
			p.Report.Title, p.Report.Details = cleanText(p.Report.Title), cleanText(p.Report.Details)
		}
		return v, err
	}
	report.EndsTurn = func(output any) bool {
		p, _ := output.(feedback.Proposal)
		return p.Report != nil && answered()
	}
	return append(out, report)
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

type assistantHost struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	Status       string     `json:"status"`
	LastSeenAt   *time.Time `json:"last_seen_at"`
	AgentVersion string     `json:"agent_version"`
	OS           string     `json:"os"`
	Arch         string     `json:"arch"`
}

// scope is the handler and path of a list that takes a project or an
// organization.
func (in assistantInput) scope(project, org assistantHandler) (assistantHandler, map[string]string, error) {
	switch {
	case uuidIn(in.ProjectID) && in.OrgID == "":
		return project, map[string]string{"id": in.ProjectID}, nil
	case uuidIn(in.OrgID) && in.ProjectID == "":
		return org, map[string]string{"id": in.OrgID}, nil
	}
	return nil, nil, errAssistantInput
}

func (t *assistantTurn) listHosts(ctx context.Context, in assistantInput) (any, error) {
	h, path, err := in.scope((*Server).handleHostList, (*Server).handleOrgHosts)
	if err != nil {
		return nil, err
	}
	var got struct {
		Items []assistantHost `json:"items"`
		Next  *string         `json:"next_cursor"`
	}
	if err := t.read(ctx, h, path, url.Values{"limit": {"200"}}, &got); err != nil {
		return nil, err
	}
	rows := slices.DeleteFunc(got.Items, func(h assistantHost) bool { return !in.matches(h.Name) })
	for i, h := range rows {
		rows[i].Name, rows[i].AgentVersion = foreignText(h.Name), foreignText(h.AgentVersion)
		rows[i].OS, rows[i].Arch = foreignText(h.OS), foreignText(h.Arch)
	}
	return listed(t, rows, got.Next != nil), nil
}

type assistantEntry struct {
	Name           string     `json:"name"`
	Kind           string     `json:"kind"`
	Image          string     `json:"image,omitempty"`
	LastDeployedAt *time.Time `json:"last_deployed_at"`
}

type assistantService struct {
	Name          string     `json:"name"`
	Kind          string     `json:"kind"`
	Entry         *string    `json:"entry,omitempty"`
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
	if err := t.read(ctx, (*Server).handleCatalogList, path, nil, &catalog); err != nil {
		return nil, err
	}
	var entries []assistantEntry
	for _, e := range catalog.Items {
		if in.matches(e.Name) {
			e.Name, e.Image = foreignText(e.Name), foreignText(e.Spec.Image)
			entries = append(entries, e.assistantEntry)
		}
	}
	var seen struct {
		Items []struct {
			Name        string  `json:"name"`
			DisplayName *string `json:"display_name"`
			Kind        string  `json:"kind"`
			Entry       *string `json:"catalog_entry"`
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
	if err := t.read(ctx, (*Server).handleProjectServices, path, url.Values{"limit": {"100"}}, &seen); err != nil {
		return nil, err
	}
	var services []assistantService
	for _, v := range seen.Items {
		if v.DisplayName != nil && *v.DisplayName != "" {
			v.Name = *v.DisplayName
		}
		if in.matches(v.Name, v.HostName) {
			if v.Entry != nil {
				*v.Entry = foreignText(*v.Entry)
			}
			services = append(services, assistantService{Name: foreignText(v.Name), Kind: foreignText(v.Kind), Entry: v.Entry, Host: foreignText(v.HostName), HostStatus: v.HostStatus,
				Health: v.Health.Status, LastCheckedAt: v.Health.LastCheckedAt, GoneAt: v.GoneAt})
		}
	}
	return struct {
		Entries  assistantRead `json:"catalog_entries"`
		Services assistantRead `json:"services"`
	}{listed(t, entries, false), listed(t, services, seen.Next != nil)}, nil
}

type assistantDeploy struct {
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
	Outcome    string     `json:"outcome"`
	Reason     string     `json:"reason,omitempty"`
}

func (t *assistantTurn) deployHistory(ctx context.Context, in assistantInput) (any, error) {
	if !uuidIn(in.ProjectID) || !uuidIn(in.HostID) || in.Entry == "" {
		return nil, errAssistantInput
	}
	var got struct {
		Items []assistantDeploy `json:"items"`
	}
	path := map[string]string{"id": in.ProjectID, "name": in.Entry}
	if err := t.read(ctx, (*Server).handleCatalogDeploys, path, url.Values{"host_id": {in.HostID}}, &got); err != nil {
		return nil, err
	}
	rows := got.Items[:min(len(got.Items), 10)]
	for i := range rows {
		rows[i].Reason = foreignText(rows[i].Reason)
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
	h, path, err := in.scope((*Server).handleProjectProblems, (*Server).handleOrgProblems)
	if err != nil {
		return nil, err
	}
	var got struct {
		Items []assistantProblem `json:"items"`
	}
	if err := t.read(ctx, h, path, nil, &got); err != nil {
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
	if err := t.read(ctx, (*Server).handleReadiness, map[string]string{"id": in.ProjectID, "name": in.Entry}, query, &got); err != nil {
		return nil, err
	}
	return got, nil
}

// assistantThing is the thing a page's {id} names: its kind for the model, and
// the read that proves the person may see it.
var assistantThing = map[string]struct {
	kind string
	get  assistantHandler
}{
	"/projects/{id}": {"project", (*Server).handleProjectGet},
	"/hosts/{id}":    {"host", (*Server).handleHostGet},
	"/orgs/{id}":     {"organization", (*Server).handleOrgGet},
}

var assistantTab = regexp.MustCompile(`^[a-z_-]{1,20}$`)

// thing is the name of the project, host or organization, after the check that
// the person may see it.
func (t *assistantTurn) thing(ctx context.Context, route, id string) (assistantNamed, error) {
	var got assistantNamed
	if !uuidIn(id) {
		return got, errAssistantInput
	}
	err := t.read(ctx, assistantThing[route].get, map[string]string{"id": id}, nil, &got)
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
	{"organization_projects", "/orgs/{id}", "projects"},
	{"organization_hosts", "/orgs/{id}", "hosts"},
	{"organization_members", "/orgs/{id}", "members"},
	{"organization_settings", "/orgs/{id}", "settings"},
	{"help_and_feedback", "/account/help", ""},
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
