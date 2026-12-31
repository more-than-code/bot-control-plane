package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

// How long a project keeps its logs (api-v1 v1.153). The API refuses a
// delegated PUT: set_log_limit returns a console link that stages the change
// on the project's Settings.

const getLogLimitSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["project_id"],
  "properties": {
    "project_id": {"type": "string", "format": "uuid"}
  }
}`

const setLogLimitSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["project_id", "days"],
  "properties": {
    "project_id": {"type": "string", "format": "uuid"},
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
		Description: "Propose after how many days a project's logs are deleted (log retention), 7 to 365, or null for no limit. Only the person can change it, in the console, as an owner or admin of the project; this tool changes nothing. Say what the limit does before they save: when an app's oldest log line comes close to the limit, the app gets a new container in the chosen hour. It pauses for a few seconds and starts with an empty log. A shared database pauses every app that uses it. Returns current, proposed, changes and console_url: the project's Settings with the change filled in, for the person to review and Save. " + linkRule + " There is no confirm step. On a protected project the person also needs an unlock to save (request_unlock). Read the present limit first with get_log_limit. Does not contact the hosts.",
		Annotations: readOnlyAnnotations(false),
		InputSchema: json.RawMessage(setLogLimitSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		var in struct {
			ProjectID string          `json:"project_id"`
			Days      json.RawMessage `json:"days"`
			Hour      *int            `json:"hour"`
		}
		if err := decodeArgs(raw, &in); err != nil {
			return badRequest(err)
		}
		if err := requireUUID("project_id", in.ProjectID); err != nil {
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
		payload, fail := get(ctx, api, idPath("v1", "projects", in.ProjectID), nil)
		if fail != nil {
			return fail
		}
		var project struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(payload, &project) != nil || project.Name == "" {
			return toolError("error", "project response was not usable")
		}
		_, view, fail := readLogLimit(ctx, api, in.ProjectID)
		if fail != nil {
			return fail
		}
		current := view.LogLimit
		var proposed *logLimit
		if days != nil {
			proposed = &logLimit{Days: *days, Hour: logHourDefault}
			if current != nil {
				proposed.Hour, proposed.TZ = current.Hour, current.TZ
			}
			if in.Hour != nil {
				proposed.Hour = *in.Hour
			}
		}
		name := summaryField(project.Name)
		result := map[string]any{"project": project.Name, "current": current, "proposed": proposed, "changes": []string{}}
		if current == proposed || current != nil && proposed != nil && *current == *proposed {
			plan := "Nothing to change on " + name + ": " + logLimitText(current) + " already."
			result["plan"] = plan
			out, _ := json.Marshal(result)
			return present(out, plan)
		}
		link := logLimitURL(api, in.ProjectID, proposed)
		plan := "Proposed for " + name + ": " + logLimitText(current) + " → " + logLimitText(proposed) + ". Nothing has changed: "
		if link != "" {
			plan += "post console_url for the person to review and Save."
		} else {
			plan += "ask the person to open the project's Settings in the console and make the change under Delete old logs."
		}
		result["changes"] = []string{logLimitText(current) + " → " + logLimitText(proposed)}
		result["console_url"] = link
		result["plan"] = plan
		out, _ := json.Marshal(result)
		return present(out, plan)
	})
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
