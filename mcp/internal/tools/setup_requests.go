package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

// Setup requests (api-v1 v1.76, docs/spec-setup-requests.md). The agent
// proposes the steps that put a project on a host; the person who asked
// approves them on one console page. These tools never perform a step: the
// API refuses delegated sessions on the routes that do.

const (
	maxSetupImages   = 8
	maxSetupProjects = 16
	maxSetupHosts    = 16
)

// setupRule starts both tool descriptions.
const setupRule = "This tool changes nothing on its own: only the person can approve the steps, in the console."

const proposeSetupSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["org_id"],
  "properties": {
    "org_id": {"type": "string", "format": "uuid", "description": "The org the project is or will be in (list_orgs)."},
    "project_id": {"type": "string", "format": "uuid", "description": "An existing project of the org. Give this, project_name or projects."},
    "project_name": {"type": "string", "minLength": 1, "maxLength": 100, "description": "Name of a new project to create in the org when the person approves; create_project makes one directly. Give this, project_id or projects."},
    "projects": {"type": "array", "minItems": 1, "maxItems": 16, "description": "Several projects in one link, instead of project_id or project_name. Everything else you give is for all of them.", "items": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "project_id": {"type": "string", "format": "uuid", "description": "An existing project of the org. Give this or project_name."},
        "project_name": {"type": "string", "minLength": 1, "maxLength": 80, "description": "Name of a new project to create when the person approves. Give this or project_id."},
        "domain_pattern": {"type": "string", "maxLength": 253, "description": "This project's name on domain_id, as in domain_pattern."}
      }
    }},
    "host_id": {"type": "string", "format": "uuid", "description": "A host of the org (list_hosts with org_id). Needed by access, images, allow_project, edge and edge_on, unless host_ids is given."},
    "host_ids": {"type": "array", "minItems": 1, "maxItems": 16, "items": {"type": "string", "format": "uuid"}, "description": "Several hosts of the org in one link, instead of host_id. access, images, allow_project, edge and edge_on are for all of them. At most 32 project and host pairs."},
    "access": {"type": "string", "enum": ["deploy", "metrics"], "description": "Give the project, or each of projects, this access to the host. Never lowers access it already has."},
    "images": {"type": "array", "maxItems": 8, "items": {"type": "string", "maxLength": 255}, "description": "Image patterns to add to the host's policy allowlist, such as ghcr.io/acme/api. Prefer a whole repository; * stands for one whole path part."},
    "allow_project": {"type": "boolean", "description": "Add the project's slug, or the slug of each of projects, to the host's policy allowlist."},
    "edge": {"type": "boolean", "description": "Allow the edge in the host's policy (edge = true). Allows only; pass edge_on to turn it on too."},
    "edge_on": {"type": "boolean", "description": "Turn the host's edge on, so the project's routes go live. Also allows the edge in the host's policy when it is not allowed yet. Needs host_id or host_ids."},
    "domain_id": {"type": "string", "format": "uuid", "description": "A verified domain of the org to assign a name on. Needs domain_pattern, here or on entries of projects."},
    "domain_pattern": {"type": "string", "maxLength": 253, "description": "The name relative to the domain: @ (the domain itself), * (one label below it), a name such as ops, or *.dev. Not with projects: each has its own."},
    "reason": {"type": "string", "maxLength": 200, "description": "What you will run and when it goes away, such as: Runs one nginx container to test the install; the machine is deleted today. Shown to the person as your words, not checked, as plain text. At most 200 characters, no line breaks."}
  }
}`

const getSetupRequestSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["request_id"],
  "properties": {
    "request_id": {"type": "string", "description": "The request_id that propose_setup returned."}
  }
}`

func registerSetupRequests(server *mcp.Server, api *apiclient.Client) {
	addTool(server, &mcp.Tool{
		Name:  "propose_setup",
		Title: "Propose a project setup",
		Description: setupRule + " Propose, in one link, the steps that put a project on a host: create the project in the org (project_name), " +
			"give it access to the host (access), add it and its image patterns to the host's policy allowlist (allow_project, images, edge), turn the host's edge on so its routes go live (edge_on), " +
			"and assign it a name on a verified domain of the org (domain_id, domain_pattern). Every step only adds; none removes anything. " +
			"For several projects on one host give projects (up to 16) instead of project_id or project_name: one link, one Approve, and one change to the host's policy for all of them. " +
			"For the same access or policy on several hosts, pass host_ids (up to 16) and post the one link. " +
			"Deploybot makes a link valid for 24 hours that only the person who asked can open; they see every step with its exact values, can untick any, and tap Approve once. " +
			"The result has the link alone on its first line, then request_id, expires_at and steps (each step's id, project and state: proposed, or already when it is already true). " +
			"When every step is already true no request is made and there is no link. Show the link to the person. " +
			"Needs owner or admin of the org. Asking again for the same projects and hosts replaces your earlier link. " +
			"In reason, say what you will run after the approval and when it goes away: the page shows it to the person as your words. Check the outcome with get_setup_request. Does not contact any host.",
		Annotations: requestAnnotations(),
		InputSchema: json.RawMessage(proposeSetupSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		return proposeSetup(ctx, api, raw)
	})

	addTool(server, &mcp.Tool{
		Name:  "get_setup_request",
		Title: "Get a setup request",
		Description: "Read a setup request you made with propose_setup: state (pending, approved, declined, withdrawn or expired), projects (key, as in the step ids; project_id once each one exists, name, slug), project_id for a request with one, " +
			"hosts for a request with several (host_id and name; each host step then has host, and one host that fails does not hold back the others), " +
			"and each step's state: proposed, already, done, skipped (the person unticked it), failed (with error_code and message; the person can tap Approve again), " +
			"or needs_root (the host's root must add the lines in detail.snippet to runner.toml; nothing was done). " +
			"A host_edge step that is done has detail.edge: status applied means the addresses are served; pending means the host has not started the edge yet, with the reason in detail. " +
			"Only the person who asked can read it. Reads stored API data. Does not contact any host.",
		Annotations: readOnlyAnnotations(false),
		InputSchema: json.RawMessage(getSetupRequestSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		var in struct {
			RequestID string `json:"request_id"`
		}
		if err := decodeArgs(raw, &in); err != nil {
			return badRequest(err)
		}
		if !confirmationIDPattern.MatchString(in.RequestID) {
			return badRequest(errors.New("request_id must be the 43-character id from propose_setup"))
		}
		payload, fail := get(ctx, api, idPath("v1", "setup-requests", in.RequestID), nil)
		if fail != nil {
			return fail
		}
		view, err := projectSetupRequest(payload)
		if err != nil {
			return toolError("error", errStatusShape.Error())
		}
		return present(view.raw, view.summary())
	})
}

// setupProjectArgs is one entry of projects.
type setupProjectArgs struct {
	ProjectID     *string `json:"project_id"`
	ProjectName   *string `json:"project_name"`
	DomainPattern *string `json:"domain_pattern"`
}

func (p setupProjectArgs) validate() error {
	if (p.ProjectID == nil) == (p.ProjectName == nil) {
		return errors.New("give exactly one of project_id or project_name for each project")
	}
	if p.ProjectID != nil {
		return requireUUID("project_id", *p.ProjectID)
	}
	return nil
}

// body is the project in the API create body.
func (p setupProjectArgs) body() map[string]any {
	out := map[string]any{}
	if p.ProjectID != nil {
		out["id"] = *p.ProjectID
	} else {
		out["name"] = *p.ProjectName
	}
	if p.DomainPattern != nil {
		out["domain"] = map[string]any{"pattern": *p.DomainPattern}
	}
	return out
}

type proposeSetupArgs struct {
	OrgID         string             `json:"org_id"`
	ProjectID     *string            `json:"project_id"`
	ProjectName   *string            `json:"project_name"`
	Projects      []setupProjectArgs `json:"projects"`
	HostID        *string            `json:"host_id"`
	HostIDs       []string           `json:"host_ids"`
	Access        *string            `json:"access"`
	Images        []string           `json:"images"`
	AllowProject  bool               `json:"allow_project"`
	Edge          bool               `json:"edge"`
	EdgeOn        bool               `json:"edge_on"`
	DomainID      *string            `json:"domain_id"`
	DomainPattern *string            `json:"domain_pattern"`
	Reason        *string            `json:"reason"`
}

func (a proposeSetupArgs) validate() error {
	if err := requireUUID("org_id", a.OrgID); err != nil {
		return err
	}
	if err := a.validateProjects(); err != nil {
		return err
	}
	if err := a.validateHosts(); err != nil {
		return err
	}
	policy := len(a.Images) > 0 || a.AllowProject || a.Edge
	if (a.Access != nil || policy || a.EdgeOn) && a.HostID == nil && a.HostIDs == nil {
		return errors.New("access, images, allow_project, edge and edge_on need host_id or host_ids")
	}
	if a.Access != nil && *a.Access != "deploy" && *a.Access != "metrics" {
		return errors.New("access must be deploy or metrics")
	}
	if len(a.Images) > maxSetupImages {
		return fmt.Errorf("images takes at most %d patterns", maxSetupImages)
	}
	if a.DomainID != nil {
		if err := requireUUID("domain_id", *a.DomainID); err != nil {
			return err
		}
	}
	if a.Reason != nil && !reasonOK(*a.Reason) {
		return errors.New("reason must be at most 200 characters of plain text")
	}
	return nil
}

// validateHosts checks the host or the hosts, and that only one is given.
func (a proposeSetupArgs) validateHosts() error {
	if a.HostID != nil {
		if a.HostIDs != nil {
			return errors.New("give host_id or host_ids, not both")
		}
		return requireUUID("host_id", *a.HostID)
	}
	if a.HostIDs == nil {
		return nil
	}
	if len(a.HostIDs) < 1 || len(a.HostIDs) > maxSetupHosts {
		return fmt.Errorf("host_ids takes 1 to %d hosts", maxSetupHosts)
	}
	for _, id := range a.HostIDs {
		if err := requireUUID("host_ids", id); err != nil {
			return err
		}
	}
	return nil
}

// validateProjects checks who the request is for and where the domain
// patterns are: on the request for one project, on each entry for several.
func (a proposeSetupArgs) validateProjects() error {
	if a.Projects == nil {
		if (a.ProjectID == nil) == (a.ProjectName == nil) {
			return errors.New("give exactly one of project_id, project_name or projects")
		}
		if (a.DomainID == nil) != (a.DomainPattern == nil) {
			return errors.New("domain_id and domain_pattern go together")
		}
		if a.ProjectID != nil {
			return requireUUID("project_id", *a.ProjectID)
		}
		return nil
	}
	if a.ProjectID != nil || a.ProjectName != nil {
		return errors.New("give exactly one of project_id, project_name or projects")
	}
	if len(a.Projects) < 1 || len(a.Projects) > maxSetupProjects {
		return fmt.Errorf("projects takes 1 to %d projects", maxSetupProjects)
	}
	patterns := false
	for _, p := range a.Projects {
		if err := p.validate(); err != nil {
			return err
		}
		patterns = patterns || p.DomainPattern != nil
	}
	if a.DomainPattern != nil || (a.DomainID != nil) != patterns {
		return errors.New("with projects, give domain_id and a domain_pattern on the entries that get a name")
	}
	return nil
}

// body is the API create body.
func (a proposeSetupArgs) body() map[string]any {
	body := map[string]any{}
	if a.Projects != nil {
		projects := make([]map[string]any, len(a.Projects))
		for i, p := range a.Projects {
			projects[i] = p.body()
		}
		body["projects"] = projects
	} else {
		body["project"] = setupProjectArgs{ProjectID: a.ProjectID, ProjectName: a.ProjectName}.body()
	}
	if a.HostID != nil {
		body["host_id"] = *a.HostID
	}
	if a.HostIDs != nil {
		body["hosts"] = a.HostIDs
	}
	if a.Access != nil {
		body["access"] = *a.Access
	}
	if len(a.Images) > 0 || a.AllowProject || a.Edge {
		images := a.Images
		if images == nil {
			images = []string{}
		}
		body["policy"] = map[string]any{"project": a.AllowProject, "images": images, "edge": a.Edge}
	}
	if a.EdgeOn {
		body["edge_on"] = true
	}
	if a.DomainID != nil {
		domain := map[string]any{"domain_id": *a.DomainID}
		if a.DomainPattern != nil {
			domain["pattern"] = *a.DomainPattern
		}
		body["domain"] = domain
	}
	if a.Reason != nil {
		body["reason"] = *a.Reason
	}
	return body
}

func proposeSetup(ctx context.Context, api *apiclient.Client, raw json.RawMessage) *mcp.CallToolResult {
	var in proposeSetupArgs
	if err := decodeArgs(raw, &in); err != nil {
		return badRequest(err)
	}
	if err := in.validate(); err != nil {
		return badRequest(err)
	}
	payload, fail := post(ctx, api, idPath("v1", "orgs", in.OrgID, "setup-requests"), in.body())
	if fail != nil {
		return fail
	}
	var body struct {
		RequestID *string         `json:"request_id"`
		URL       *string         `json:"url"`
		ExpiresAt *string         `json:"expires_at"`
		Steps     json.RawMessage `json:"steps"`
	}
	if json.Unmarshal(payload, &body) != nil {
		return toolError("error", errStatusShape.Error())
	}
	steps, ok := projectSetupSteps(body.Steps)
	if !ok {
		return toolError("error", errStatusShape.Error())
	}
	if body.RequestID == nil {
		out, err := json.Marshal(map[string]any{"request_id": nil, "url": nil, "expires_at": nil, "steps": steps})
		if err != nil {
			return toolError("error", "internal error")
		}
		return present(out, "Nothing to set up: every step is already true ("+stepList(steps)+"). No link was made.")
	}
	id := *body.RequestID
	if !confirmationIDPattern.MatchString(id) || body.URL == nil || !pageURLOK(*body.URL, "/setup/", id) || body.ExpiresAt == nil {
		return toolError("error", errStatusShape.Error())
	}
	out, err := json.Marshal(map[string]any{
		"request_id": id, "url": *body.URL, "expires_at": publicString(*body.ExpiresAt), "steps": steps,
	})
	if err != nil {
		return toolError("error", "internal error")
	}
	var b strings.Builder
	b.WriteString(*body.URL)
	b.WriteString("\n")
	b.WriteString(setupRule)
	fmt.Fprintf(&b, " Setup request %s is pending until %s. Steps: %s.", id, summaryField(*body.ExpiresAt), stepList(steps))
	b.WriteString(" Show the person this link and ask them to open it in their browser, signed in to Deploybot as themselves, check the steps and tap Approve.")
	b.WriteString("\nCheck the outcome with get_setup_request." + takeBackHint)
	return present(out, b.String())
}

// setupStepNames is the closed set of steps and states the API sends.
var (
	setupStepNames  = map[string]bool{"create_project": true, "host_access": true, "domain": true, "host_policy": true, "host_edge": true}
	setupStepStates = map[string]bool{"proposed": true, "already": true, "done": true, "skipped": true, "failed": true, "needs_root": true}
	setupEdgeStatus = map[string]bool{"off": true, "pending": true, "applied": true, "error": true}
	setupStates     = map[string]bool{"pending": true, "approved": true, "declined": true, "withdrawn": true, "expired": true}
)

// setupStepIDPattern is a step's id: its name, and in a request for several
// projects the project's slug after a colon (api-v1 v1.100), in one for several
// hosts the host's id after an @ (v1.105).
var setupStepIDPattern = regexp.MustCompile(`^[a-z_]{1,32}(:[a-z0-9-]{1,80})?(@[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12})?$`)

// projectSetupSteps allowlists the steps: their ids, states, refusal and
// the detail keys the API sends.
func projectSetupSteps(raw json.RawMessage) ([]map[string]any, bool) {
	var steps []struct {
		ID        string         `json:"id"`
		Project   *string        `json:"project"`
		Host      *string        `json:"host"`
		Step      string         `json:"step"`
		State     string         `json:"state"`
		ErrorCode *string        `json:"error_code"`
		Message   *string        `json:"message"`
		Detail    map[string]any `json:"detail"`
	}
	if json.Unmarshal(raw, &steps) != nil {
		return nil, false
	}
	out := make([]map[string]any, 0, len(steps))
	for _, st := range steps {
		if !setupStepNames[st.Step] || !setupStepStates[st.State] {
			return nil, false
		}
		if st.ID == "" {
			st.ID = st.Step // an API before v1.100
		}
		if !setupStepIDPattern.MatchString(st.ID) || (st.Project != nil && !projectSlugPattern.MatchString(*st.Project)) || (st.Host != nil && !uuidPattern.MatchString(*st.Host)) {
			return nil, false
		}
		row := map[string]any{"id": st.ID, "step": st.Step, "state": st.State, "project": st.Project}
		if st.Host != nil {
			row["host"] = *st.Host
		}
		if st.ErrorCode != nil {
			row["error_code"] = publicString(*st.ErrorCode)
		}
		if st.Message != nil {
			row["message"] = publicString(*st.Message)
		}
		detail := map[string]any{}
		for _, key := range []string{"slug", "level", "domain_id", "pattern", "project", "projects", "images", "edge", "snippet"} {
			v, ok := st.Detail[key]
			if !ok {
				continue
			}
			switch x := v.(type) {
			case string:
				if key == "snippet" {
					lines := strings.Split(x, "\n")
					for i, l := range lines {
						lines[i] = publicString(l)
					}
					detail[key] = strings.Join(lines, "\n")
				} else {
					detail[key] = publicString(x)
				}
			case []any:
				items := make([]string, 0, len(x))
				for _, item := range x {
					if s, ok := item.(string); ok {
						items = append(items, publicString(s))
					}
				}
				detail[key] = items
			case bool, nil:
				detail[key] = x
			}
		}
		if edge, ok := st.Detail["edge"].(map[string]any); ok && st.Step == "host_edge" {
			view, ok := projectSetupEdge(edge)
			if !ok {
				return nil, false
			}
			detail["edge"] = view
		}
		row["detail"] = detail
		out = append(out, row)
	}
	return out, true
}

// projectSetupEdge allowlists the state of the host's edge that a host_edge
// step carries (api-v1 v1.111).
func projectSetupEdge(edge map[string]any) (map[string]any, bool) {
	enabled, isBool := edge["enabled"].(bool)
	status, _ := edge["status"].(string)
	if !isBool || !setupEdgeStatus[status] {
		return nil, false
	}
	out := map[string]any{"enabled": enabled, "status": status, "detail": nil}
	if text, ok := edge["detail"].(string); ok {
		out["detail"] = publicString(text)
	}
	return out, true
}

// edgeSentence says what the host's edge does after a done host_edge step,
// empty when the step has no state.
func edgeSentence(st map[string]any) string {
	detail, _ := st["detail"].(map[string]any)
	edge, ok := detail["edge"].(map[string]any)
	if !ok || st["state"] != "done" {
		return ""
	}
	reason := ""
	if text, ok := edge["detail"].(string); ok && text != "" {
		reason = ": " + text
	}
	switch edge["status"] {
	case "applied":
		return fmt.Sprintf(" %s: the edge is on and serves the host's addresses.", st["id"])
	case "pending":
		return fmt.Sprintf(" %s: the edge is on, but the host has not started it yet%s.", st["id"], reason)
	case "error":
		return fmt.Sprintf(" %s: the host could not start the edge%s.", st["id"], reason)
	}
	return fmt.Sprintf(" %s: the edge is off now%s.", st["id"], reason)
}

// stepList is "create_project proposed, host_access already", by step id.
func stepList(steps []map[string]any) string {
	parts := make([]string, 0, len(steps))
	for _, st := range steps {
		parts = append(parts, fmt.Sprintf("%s %s", st["id"], st["state"]))
	}
	return strings.Join(parts, ", ")
}

type setupRequestView struct {
	raw   json.RawMessage
	state string
	steps []map[string]any
}

// setupProjectRow is one project of the SetupRequest object.
type setupProjectRow struct {
	Key       string  `json:"key"`
	ProjectID *string `json:"project_id"`
	Name      string  `json:"name"`
	Slug      string  `json:"slug"`
}

// setupHostRow is one host of the SetupRequest object of several.
type setupHostRow struct {
	HostID string `json:"host_id"`
	Name   string `json:"name"`
}

// projectSetupRequest allowlists the SetupRequest object.
func projectSetupRequest(payload json.RawMessage) (setupRequestView, error) {
	var body struct {
		State       string            `json:"state"`
		OrgID       string            `json:"org_id"`
		ProjectID   *string           `json:"project_id"`
		ProjectName string            `json:"project_name"`
		Projects    []setupProjectRow `json:"projects"`
		HostID      *string           `json:"host_id"`
		Hosts       []setupHostRow    `json:"hosts"`
		CreatedAt   string            `json:"created_at"`
		ExpiresAt   string            `json:"expires_at"`
		DoneAt      *string           `json:"done_at"`
		Steps       json.RawMessage   `json:"steps"`
	}
	if err := json.Unmarshal(payload, &body); err != nil || !setupStates[body.State] || !uuidPattern.MatchString(body.OrgID) {
		return setupRequestView{}, errStatusShape
	}
	for _, id := range []*string{body.ProjectID, body.HostID} {
		if id != nil && !uuidPattern.MatchString(*id) {
			return setupRequestView{}, errStatusShape
		}
	}
	projects := make([]setupProjectRow, 0, len(body.Projects))
	for _, p := range body.Projects {
		if (p.ProjectID != nil && !uuidPattern.MatchString(*p.ProjectID)) || !projectSlugPattern.MatchString(p.Slug) || !projectSlugPattern.MatchString(p.Key) {
			return setupRequestView{}, errStatusShape
		}
		p.Name = publicString(p.Name)
		projects = append(projects, p)
	}
	steps, ok := projectSetupSteps(body.Steps)
	if !ok {
		return setupRequestView{}, errStatusShape
	}
	var done any
	if body.DoneAt != nil {
		done = publicString(*body.DoneAt)
	}
	view := map[string]any{
		"state": body.State, "org_id": body.OrgID, "project_id": body.ProjectID, "project_name": publicString(body.ProjectName),
		"projects": projects, "host_id": body.HostID, "created_at": publicString(body.CreatedAt), "expires_at": publicString(body.ExpiresAt),
		"done_at": done, "steps": steps,
	}
	for i, h := range body.Hosts {
		if !uuidPattern.MatchString(h.HostID) {
			return setupRequestView{}, errStatusShape
		}
		body.Hosts[i].Name = publicString(h.Name)
		view["hosts"] = body.Hosts
	}
	out, err := json.Marshal(view)
	if err != nil {
		return setupRequestView{}, errStatusShape
	}
	return setupRequestView{raw: out, state: body.State, steps: steps}, nil
}

func (v setupRequestView) summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Setup request: %s. Steps: %s.", v.state, stepList(v.steps))
	for _, st := range v.steps {
		switch st["state"] {
		case "done":
			b.WriteString(edgeSentence(st))
		case "failed":
			fmt.Fprintf(&b, " %s failed: %v", st["id"], st["message"])
			if v.state == "pending" {
				b.WriteString(" (the person can fix it and tap Approve again).")
			}
		case "needs_root":
			fmt.Fprintf(&b, " %s needs the host's root: add detail.snippet to /etc/bot-agent/runner.toml and restart bot-agent.", st["id"])
		}
	}
	switch v.state {
	case "pending":
		b.WriteString(" The person has not approved every step yet.")
	case "withdrawn":
		b.WriteString(withdrawnText)
	case "expired":
		b.WriteString(" Ask again with propose_setup if it is still needed.")
	}
	return b.String()
}
