package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

// How long a project keeps its logs (api-v1 v1.153). The API refuses a
// delegated PUT: set_log_limit returns the link of a page where the person
// saves the change (save_links.go).

const getLogLimitSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["project_id"],
  "properties": {
    "project_id": {"type": "string", "format": "uuid"}
  }
}`

var setLogLimitSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["days"],
  "properties": {
    "project_id": {"type": "string", "format": "uuid"},
    "project_ids": {"type": "array", "minItems": 1, "maxItems": ` + strconv.Itoa(saveTargetsMax) + `, "items": {"type": "string", "format": "uuid"}, "description": "Instead of project_id: the same limit for several projects, with one link."},
    "days": {"type": ["integer", "null"], "minimum": 7, "maximum": 365, "description": "Days a log line is kept, or null for no limit."},
    "hour": {"type": "integer", "minimum": 0, "maximum": 23, "description": "The hour of the day, in the person's time zone, in which an app may pause for a few seconds. Leave it out to keep the present hour, or 3 AM."}
  }
}`

// The bounds and the hour of a new limit, as the API and the console have them.
const (
	logDaysMin     = 7
	logDaysMax     = 365
	logHourDefault = 3
)

type logLimit struct {
	Days int    `json:"days"`
	Hour int    `json:"hour"`
	TZ   string `json:"tz,omitempty"`
}

type logLimitState struct {
	State  string `json:"state"`
	Since  string `json:"since"`
	Entry  string `json:"entry"`
	Reason string `json:"reason"`
}

type logLimitView struct {
	LogLimit   *logLimit `json:"log_limit"`
	DeployDays int       `json:"deploy_days"`
	Hosts      []struct {
		Name string `json:"name"`
		logLimitState
		Web *logLimitState `json:"web"`
	} `json:"hosts"`
}

func registerLogLimit(server *mcp.Server, api *apiclient.Client) {
	addTool(server, &mcp.Tool{
		Name:        "get_log_limit",
		Title:       "Get how long logs are kept",
		Description: "Read after how many days a project's logs are deleted (log retention). log_limit is null when there is no limit by age: a container's log then goes only by size, or with the container. Otherwise it has days, hour and tz: the hour in which an app whose oldest line comes close to the limit gets a new container with an empty log and pauses for a few seconds. deploy_days is how long the lines saved with each deploy stay, also without a limit. hosts says for each server, and for its web server (web) when the project has an address there, whether the limit holds: state is holds (since that time), waiting (first check still to come), upgrade (the agent there is too old: upgrade_agent), failed (entry and reason) or stale (no check for days). Covers container logs only: not what an app writes to its own files or database, and not backups. Any member of the project may read it. Does not contact the hosts.",
		Annotations: readOnlyAnnotations(false),
		InputSchema: json.RawMessage(getLogLimitSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		var in struct {
			ProjectID string `json:"project_id"`
		}
		if err := decodeArgs(raw, &in); err != nil {
			return badRequest(err)
		}
		if err := requireUUID("project_id", in.ProjectID); err != nil {
			return badRequest(err)
		}
		payload, view, fail := readLogLimit(ctx, api, in.ProjectID)
		if fail != nil {
			return fail
		}
		return present(payload, summarizeLogLimit(view))
	})
	addTool(server, &mcp.Tool{
		Name:        "set_log_limit",
		Title:       "Propose how long logs are kept",
		Description: "Propose after how many days a project's logs are deleted (log retention), 7 to 365, or null for no limit. Only the person can change it, in the console, as an owner or admin of the project; this tool changes nothing. Say what the limit does before they save: when an app's oldest log line comes close to the limit, the app gets a new container in the chosen hour. It pauses for a few seconds and starts with an empty log. A shared database pauses every app that uses it. For the same limit on several projects pass project_ids instead of project_id: one link for all of them, never one link each. Returns current, proposed, changes (for several, in projects, one row each) and console_url: a page with only this change, for the person to review and Save. " + linkRule + " There is no confirm step, and no unlock to ask for: a protected project asks for the person's passkey when they save. Read the present limit first with get_log_limit. Does not contact the hosts.",
		Annotations: readOnlyAnnotations(false),
		InputSchema: json.RawMessage(setLogLimitSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		var in struct {
			ProjectID  string          `json:"project_id"`
			ProjectIDs []string        `json:"project_ids"`
			Days       json.RawMessage `json:"days"`
			Hour       *int            `json:"hour"`
		}
		if err := decodeArgs(raw, &in); err != nil {
			return badRequest(err)
		}
		ids, err := logLimitProjects(in.ProjectID, in.ProjectIDs)
		if err != nil {
			return badRequest(err)
		}
		if len(in.Days) == 0 {
			// A missing value would silently propose no limit.
			return badRequest(errors.New("days is required: a number, or null for no limit"))
		}
		var days *int
		if json.Unmarshal(in.Days, &days) != nil || days != nil && (*days < logDaysMin || *days > logDaysMax) {
			return badRequest(fmt.Errorf("days must be %d–%d or null", logDaysMin, logDaysMax))
		}
		if in.Hour != nil && (days == nil || *in.Hour < 0 || *in.Hour > 23) {
			return badRequest(errors.New("hour must be 0–23, and only with a number of days"))
		}
		rows := make([]logLimitProposal, 0, len(ids))
		var change []string
		for _, id := range ids {
			row, fail := proposeLogLimit(ctx, api, id, days, in.Hour)
			if fail != nil {
				if len(ids) > 1 {
					fail.Content = append(fail.Content, &mcp.TextContent{Text: "That was project " + id + ". Nothing was proposed."})
				}
				return fail
			}
			if len(row.Changes) > 0 {
				change = append(change, id)
			}
			rows = append(rows, row)
		}
		link := ""
		if len(change) > 0 {
			link = saveLogLimitURL(api, change, days, in.Hour)
		}
		result, plan := map[string]any{"projects": rows}, logLimitPlan(rows, link)
		if in.ProjectID != "" {
			result = map[string]any{"project": rows[0].Project, "current": rows[0].Current, "proposed": rows[0].Proposed, "changes": rows[0].Changes}
		}
		if len(change) > 0 {
			result["console_url"] = link
		}
		result["plan"] = plan
		out, _ := json.Marshal(result)
		return present(out, plan)
	})
}

// logLimitProjects is the projects of a proposal, each once.
func logLimitProjects(one string, several []string) ([]string, error) {
	if (one == "") == (several == nil) {
		return nil, errors.New("give exactly one of project_id or project_ids")
	}
	if one != "" {
		return []string{one}, requireUUID("project_id", one)
	}
	if len(several) < 1 || len(several) > saveTargetsMax {
		return nil, fmt.Errorf("project_ids takes 1 to %d projects", saveTargetsMax)
	}
	var ids []string
	for _, id := range several {
		if err := requireUUID("project_ids", id); err != nil {
			return nil, err
		}
		if id = strings.ToLower(id); !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// logLimitProposal is one project's limit now and as proposed; no changes
// when it is so already.
type logLimitProposal struct {
	ProjectID string    `json:"project_id"`
	Project   string    `json:"project"`
	Current   *logLimit `json:"current"`
	Proposed  *logLimit `json:"proposed"`
	Changes   []string  `json:"changes"`
}

func proposeLogLimit(ctx context.Context, api *apiclient.Client, id string, days, hour *int) (logLimitProposal, *mcp.CallToolResult) {
	row := logLimitProposal{ProjectID: id, Changes: []string{}}
	payload, fail := get(ctx, api, idPath("v1", "projects", id), nil)
	if fail != nil {
		return row, fail
	}
	var project struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(payload, &project) != nil || project.Name == "" {
		return row, toolError("error", "project response was not usable")
	}
	row.Project = project.Name
	_, view, fail := readLogLimit(ctx, api, id)
	if fail != nil {
		return row, fail
	}
	row.Current = view.LogLimit
	if days != nil {
		next := logLimit{Days: *days, Hour: logHourDefault}
		if row.Current != nil {
			next.Hour, next.TZ = row.Current.Hour, row.Current.TZ
		}
		if hour != nil {
			next.Hour = *hour
		}
		row.Proposed = &next
	}
	same := row.Current == nil && row.Proposed == nil || row.Current != nil && row.Proposed != nil && *row.Current == *row.Proposed
	if !same {
		row.Changes = append(row.Changes, logLimitText(row.Current)+" → "+logLimitText(row.Proposed))
	}
	return row, nil
}

// logLimitPlan says what the link proposes, and which projects have this
// limit already and are left out of it.
func logLimitPlan(rows []logLimitProposal, link string) string {
	var changes, same []string
	for _, row := range rows {
		name := summaryField(row.Project)
		if len(row.Changes) == 0 {
			same = append(same, name+": "+logLimitText(row.Current)+" already")
			continue
		}
		changes = append(changes, name+": "+row.Changes[0])
	}
	if len(changes) == 0 {
		return "Nothing to change on " + strings.Join(same, "; ") + "."
	}
	plan := "Proposed for " + strings.Join(changes, "; ") + ". "
	if len(same) > 0 {
		plan += "Nothing to change on " + strings.Join(same, "; ") + ". "
	}
	if link == "" {
		return plan + "Nothing has changed: ask the person to open the project's Settings in the console and make the change under Delete old logs."
	}
	return plan + "Nothing has changed: post console_url for the person to review and Save."
}

func readLogLimit(ctx context.Context, api *apiclient.Client, projectID string) (json.RawMessage, logLimitView, *mcp.CallToolResult) {
	var view logLimitView
	payload, fail := get(ctx, api, idPath("v1", "projects", projectID, "log-limit"), nil)
	if fail != nil {
		return nil, view, fail
	}
	if json.Unmarshal(payload, &view) != nil || view.DeployDays == 0 {
		return nil, view, toolError("error", "log limit response was not usable")
	}
	return payload, view, nil
}

func logLimitText(l *logLimit) string {
	if l == nil {
		return "no limit by age"
	}
	return fmt.Sprintf("logs deleted after %d days (pause at %02d:00)", l.Days, l.Hour)
}

// summarizeLogLimit is "Logs deleted after 30 days (pause at 03:00). us1:
// holds since …; pi1: agent too old, …".
func summarizeLogLimit(v logLimitView) string {
	deploys := "Lines saved with deploys are kept " + strconv.Itoa(v.DeployDays) + " days."
	if v.LogLimit == nil {
		return "No limit by age. " + deploys
	}
	text := logLimitText(v.LogLimit)
	out := strings.ToUpper(text[:1]) + text[1:] + ". " + deploys
	var hosts []string
	for _, h := range v.Hosts {
		line := summaryField(h.Name) + ": " + h.text()
		if h.Web != nil {
			line += ", web server " + h.Web.text()
		}
		hosts = append(hosts, line)
	}
	if len(hosts) > 0 {
		out += " " + strings.Join(hosts, "; ") + "."
	}
	return out
}

func (s logLimitState) text() string {
	switch s.State {
	case "holds":
		return "holds since " + summaryField(s.Since)
	case "waiting":
		return "first check still to come"
	case "upgrade":
		return "agent too old, does not count yet (upgrade_agent)"
	case "stale":
		return "no check for days"
	case "failed":
		if s.Entry == "" {
			return "last check failed (" + summaryField(s.Reason) + ")"
		}
		return "last check failed for " + summaryField(s.Entry) + " (" + summaryField(s.Reason) + ")"
	}
	return "unknown"
}
