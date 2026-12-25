package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

// Moves of databases (api-v1 v1.93, docs/spec-database-backup.md, "Moving a
// database"): the agent may propose one; the person who asked approves it on
// a page of its own.

const requestDatabaseMoveSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["project_id", "name", "from", "mode"],
  "properties": {
    "project_id": {"type": "string", "format": "uuid", "description": "The project of the new database."},
    "name": {"type": "string", "description": "The new database, which takes the data, by its name in list_databases. It must exist in Postgres already and be set up in Deploybot with the same schemas as the old one."},
    "from": {"type": "string", "description": "The old database, whose data moves, by its name in list_databases."},
    "from_project_id": {"type": "string", "format": "uuid", "description": "The old database's project, when it is another one in the same organization."},
    "mode": {"type": "string", "enum": ["rehearsal", "final"], "description": "rehearsal copies while every service keeps running, as often as you like. final stops the services first, and they stay stopped after a good move."},
    "services": {"type": "array", "maxItems": 50, "items": {"type": "string"}, "description": "Final only: catalog entries of the old database's project that write to it, to be stopped. The person can change the choice."},
    "reason": {"type": "string", "maxLength": 200, "description": "Optional short note shown to the person on the approval page, as plain text. At most 200 characters, no line breaks."}
  }
}`

func registerMoves(server *mcp.Server, api *apiclient.Client) {
	addTool(server, &mcp.Tool{
		Name:  "request_database_move",
		Title: "Request a database move",
		Description: databaseRule + " Propose to copy one database into another, on another host or a newer Postgres, and ask the signed-in person to approve it with one link, valid for 24 hours. " +
			"Start with mode rehearsal: it copies while the services keep running and shows how long that takes. " +
			"Mode final stops the chosen services, copies once more and checks that nobody wrote to the old database meanwhile. After a good final move those services stay stopped: point them at the new database with update_env_set or request_env_value, then deploy them with deploy_entry. Do not use run_entry for that: it starts the old container, which still uses the old database. Also switch on the new database's backup schedule. After a failed one they start again and the old database stays in use. " +
			"The new database must be empty in those schemas, or unchanged since a rehearsal from the same old database loaded it. Nothing deletes the old one. " +
			"Read list_databases first; request_database_setup adds the new database. The person must be owner or admin of its project, and for an old database in another project also needs the right to show that project's secrets. " +
			"The result has the link alone on its first line, then request_id and expires_at; post the link to the person. " + severalLinks + " " +
			"Asking again for the same new database replaces your earlier link. Follow the move with get_database_request. Does not contact any host.",
		Annotations: requestAnnotations(),
		InputSchema: json.RawMessage(requestDatabaseMoveSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		return requestDatabaseMove(ctx, api, raw)
	})
}

func requestDatabaseMove(ctx context.Context, api *apiclient.Client, raw json.RawMessage) *mcp.CallToolResult {
	var in struct {
		ProjectID     string   `json:"project_id"`
		Name          string   `json:"name"`
		From          string   `json:"from"`
		FromProjectID string   `json:"from_project_id"`
		Mode          string   `json:"mode"`
		Services      []string `json:"services"`
		Reason        string   `json:"reason"`
	}
	if err := decodeArgs(raw, &in); err != nil {
		return badRequest(err)
	}
	if err := requireDatabase(in.ProjectID, in.Name); err != nil {
		return badRequest(err)
	}
	if !databaseNamePattern.MatchString(in.From) {
		return badRequest(errors.New("from must be the name of a database"))
	}
	if in.FromProjectID != "" {
		if err := requireUUID("from_project_id", in.FromProjectID); err != nil {
			return badRequest(err)
		}
	}
	if in.Mode != "rehearsal" && in.Mode != "final" {
		return badRequest(errors.New("mode must be rehearsal or final"))
	}
	if in.Reason != "" && !reasonOK(in.Reason) {
		return badRequest(errors.New("reason must be at most 200 characters of plain text"))
	}
	payload, fail := post(ctx, api, idPath("v1", "projects", in.ProjectID, "database-requests"), struct {
		Kind          string   `json:"kind"`
		Name          string   `json:"name"`
		From          string   `json:"from"`
		FromProjectID string   `json:"from_project_id,omitempty"`
		Mode          string   `json:"mode"`
		Services      []string `json:"services,omitempty"`
		Reason        string   `json:"reason,omitempty"`
	}{"move", in.Name, in.From, in.FromProjectID, in.Mode, in.Services, in.Reason})
	if fail != nil {
		return fail
	}
	return presentCreatedRequest(payload, "/move/", fmt.Sprintf("for a %s move of database %s to %s", in.Mode, in.From, in.Name),
		"check the two databases and the services, type the new database's name and confirm with their passkey")
}

// databaseMove is the move part of a request.
type databaseMove struct {
	Mode          string             `json:"mode"`
	From          string             `json:"from"`
	FromProjectID *string            `json:"from_project_id"`
	Services      []string           `json:"services"`
	Move          *databaseMoveState `json:"move"`
}

type databaseMoveState struct {
	State      string        `json:"state"`
	Step       string        `json:"step"`
	Reason     *databaseNote `json:"reason"`
	CreatedAt  string        `json:"created_at"`
	FinishedAt *string       `json:"finished_at"`
	Backup     *databaseRun  `json:"backup"`
	Restore    *databaseRun  `json:"restore"`
	Check      *databaseRun  `json:"check"`
}

// moveSteps says what the move does in each step.
var moveSteps = map[string]string{"backup": "backing up the old database", "restore": "loading the new database", "check": "checking the old database for late writes"}

func (m *databaseMove) clean() bool {
	if (m.Mode != "rehearsal" && m.Mode != "final") || (m.From != "" && !databaseNamePattern.MatchString(m.From)) ||
		(m.FromProjectID != nil && !uuidPattern.MatchString(*m.FromProjectID)) {
		return false
	}
	m.Services = publicStrings(m.Services)
	v := m.Move
	if v == nil {
		return true
	}
	if !databaseRunStates[v.State] || moveSteps[v.Step] == "" {
		return false
	}
	for _, run := range []*databaseRun{v.Backup, v.Restore, v.Check} {
		if run != nil && !run.clean() {
			return false
		}
	}
	v.CreatedAt = publicString(v.CreatedAt)
	if v.FinishedAt != nil {
		at := publicString(*v.FinishedAt)
		v.FinishedAt = &at
	}
	v.Reason.clean()
	return true
}

// text says how an approved move stands.
func (m databaseMove) text() string {
	v := m.Move
	if v == nil {
		return " Its runs are no longer recorded."
	}
	var out string
	switch {
	case v.State == "running":
		out = " It is " + moveSteps[v.Step] + "."
		for _, run := range []*databaseRun{v.Check, v.Restore, v.Backup} {
			if run != nil {
				if run.State == "queued" {
					out += " That step is " + run.text() + "."
				}
				break
			}
		}
		return out + " Ask again in about a minute."
	case v.State == "failed":
		out = " The move failed"
		if v.Reason != nil {
			out += ": " + summaryField(v.Reason.Msg)
			for _, run := range []*databaseRun{v.Check, v.Restore, v.Backup} {
				if run != nil && len(run.ReasonNames) > 0 {
					out += fmt.Sprintf(" (%s)", summaryField(strings.Join(run.ReasonNames, ", ")))
					break
				}
			}
		}
		out += ". The old database was not changed and stays the one in use."
	case m.Mode == "rehearsal":
		return " The rehearsal worked: the new database holds a copy, and the old one is still in use. Do not write to the new one before the final move, which replaces that copy."
	default:
		out = " The data moved, and nobody wrote to the old database meanwhile. Point the services at the new database, then deploy them with deploy_entry; the ones that were stopped stay stopped until then. Do not use run_entry: it starts the old container, which still uses the old database. If the new database has no backup schedule yet, set one with request_database_setup."
	}
	if v.Backup != nil {
		for _, s := range v.Backup.Services {
			switch s.State {
			case "stopped":
				out += " " + s.Name + " on " + s.HostName + " is being started again."
			case "not_started":
				out += " " + s.Name + " on " + s.HostName + " could not be started again: check it with entry_logs and run_entry."
			}
		}
	}
	return out
}
