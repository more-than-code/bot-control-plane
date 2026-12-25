package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

// Restore tests and restores (api-v1 v1.92, docs/spec-database-backup.md).
// The agent may test a backup, which touches no database, and may propose a
// restore; the person who asked approves that on a page of its own.

const listDatabaseBackupsSchema = runDatabaseBackupSchema

const requestRestoreSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["project_id", "name"],
  "properties": {
    "project_id": {"type": "string", "format": "uuid", "description": "The project of the database to replace."},
    "name": {"type": "string", "description": "The database to replace, by its name in list_databases."},
    "run_id": {"type": "string", "format": "uuid", "description": "The backup to restore: an id from list_database_backups, of this database or of another one in the same organization. Left out: this database's newest good backup."},
    "services": {"type": "array", "maxItems": 50, "items": {"type": "string"}, "description": "Catalog entries of the project that use the database, to be stopped while it is replaced and started again afterwards. The person can change the choice."},
    "reason": {"type": "string", "maxLength": 200, "description": "Optional short note shown to the person on the approval page, as plain text. At most 200 characters, no line breaks."}
  }
}`

// storedBackups is how many backups list_database_backups asks for.
const storedBackups = "100"

func registerRestores(server *mcp.Server, api *apiclient.Client) {
	addTool(server, &mcp.Tool{
		Name:  "list_database_backups",
		Title: "List a database's stored backups",
		Description: "List the backups of one database that are still stored and can be restored, newest first, at most 100: id, kind, created_at, bytes, tables and rows. " +
			"Kind backup is an ordinary backup. Kind restore is the safety copy that a restore made of the data it replaced; restoring it undoes that restore. " +
			"Pass an id to request_restore as run_id. Any project member may read it. Reads stored API data. Does not contact any host.",
		Annotations: readOnlyAnnotations(false),
		InputSchema: json.RawMessage(listDatabaseBackupsSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		projectID, name, err := databaseArgs(raw)
		if err != nil {
			return badRequest(err)
		}
		payload, fail := get(ctx, api, idPath("v1", "projects", projectID, "databases", name, "runs"), url.Values{"stored": {"true"}, "limit": {storedBackups}})
		if fail != nil {
			return fail
		}
		return presentBackups(payload, name)
	})

	addTool(server, &mcp.Tool{
		Name:  "run_restore_test",
		Title: "Test a database's newest backup",
		Description: "Prove that a database's newest good backup can be restored: its host loads the backup into a temporary Postgres inside one container, compares the row counts and removes it. " +
			"It changes nothing in the database and never connects to it. Deploybot does this by itself once a week unless the database's setting test is off. " +
			"Returns the queued run at once; list_databases shows how it ended in last_test. Shares the limit of 6 an hour with run_database_backup, and is refused while another run of the database is waiting or running. " +
			"Needs the owner or admin role on the project. The host runs it when it is online and has free memory.",
		Annotations: backupAnnotations(),
		InputSchema: json.RawMessage(runDatabaseBackupSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		projectID, name, err := databaseArgs(raw)
		if err != nil {
			return badRequest(err)
		}
		return startDatabaseRun(ctx, api, projectID, name, "test", "Restore test of "+name, "last_test")
	})

	addTool(server, &mcp.Tool{
		Name:  "request_restore",
		Title: "Request a database restore",
		Description: databaseRule + " Propose to replace the data of a database with a stored backup, and ask the signed-in person to approve it with one link, valid for 24 hours. " +
			"Everything written to the database since that backup is lost, so tell the person which backup it is and how old. " +
			"They type the database's name and confirm with their passkey. Deploybot then stops the chosen services, makes a safety copy of the current data, replaces the backup's schemas all at once or not at all, and starts the services again. " +
			"Read list_databases first, and list_database_backups to choose an older backup. The person must be owner or admin of the project; a backup of another project also needs the right to show that project's secrets. " +
			"The result has the link alone on its first line, then request_id and expires_at; post the link to the person. " + severalLinks + " " +
			"Asking again for the same database replaces your earlier link. Check the outcome with get_database_request. Does not contact any host.",
		Annotations: requestAnnotations(),
		InputSchema: json.RawMessage(requestRestoreSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		return requestRestore(ctx, api, raw)
	})
}

func databaseArgs(raw json.RawMessage) (projectID, name string, err error) {
	var in struct {
		ProjectID string `json:"project_id"`
		Name      string `json:"name"`
	}
	if err := decodeArgs(raw, &in); err != nil {
		return "", "", err
	}
	return in.ProjectID, in.Name, requireDatabase(in.ProjectID, in.Name)
}

// startDatabaseRun asks for one run now. field is where list_databases shows it.
func startDatabaseRun(ctx context.Context, api *apiclient.Client, projectID, name, route, what, field string) *mcp.CallToolResult {
	payload, fail := post(ctx, api, idPath("v1", "projects", projectID, "databases", name, route), nil)
	if fail != nil {
		return fail
	}
	var run databaseRun
	if json.Unmarshal(payload, &run) != nil || !run.clean() {
		return toolError("error", errStatusShape.Error())
	}
	out, err := json.Marshal(run)
	if err != nil {
		return toolError("error", "internal error")
	}
	return present(out, fmt.Sprintf("%s: %s. Read list_databases in about a minute to see in %s how it ended.", what, run.text(), field))
}

func presentBackups(payload json.RawMessage, name string) *mcp.CallToolResult {
	var body struct {
		Items []databaseRun `json:"items"`
	}
	if json.Unmarshal(payload, &body) != nil || body.Items == nil {
		return toolError("error", errStatusShape.Error())
	}
	lines := []string{fmt.Sprintf("%d stored backups of %s.", len(body.Items), name)}
	for i := range body.Items {
		run := &body.Items[i]
		if !run.clean() || !run.Stored {
			return toolError("error", errStatusShape.Error())
		}
		what := "backup"
		if run.Kind == "restore" {
			what = "safety copy made by a restore"
		}
		lines = append(lines, fmt.Sprintf("%s: %s of %s (%s)", run.ID, what, summaryField(run.CreatedAt), decimalBytes(run.Bytes)))
	}
	out, err := json.Marshal(body)
	if err != nil {
		return toolError("error", "internal error")
	}
	return present(out, strings.Join(lines, "\n"))
}

func requestRestore(ctx context.Context, api *apiclient.Client, raw json.RawMessage) *mcp.CallToolResult {
	var in struct {
		ProjectID string   `json:"project_id"`
		Name      string   `json:"name"`
		RunID     string   `json:"run_id"`
		Services  []string `json:"services"`
		Reason    string   `json:"reason"`
	}
	if err := decodeArgs(raw, &in); err != nil {
		return badRequest(err)
	}
	if err := requireDatabase(in.ProjectID, in.Name); err != nil {
		return badRequest(err)
	}
	if in.RunID != "" {
		if err := requireUUID("run_id", in.RunID); err != nil {
			return badRequest(err)
		}
	}
	if in.Reason != "" && !reasonOK(in.Reason) {
		return badRequest(errors.New("reason must be at most 200 characters of plain text"))
	}
	payload, fail := post(ctx, api, idPath("v1", "projects", in.ProjectID, "database-requests"), struct {
		Kind     string   `json:"kind"`
		Name     string   `json:"name"`
		RunID    string   `json:"run_id,omitempty"`
		Services []string `json:"services,omitempty"`
		Reason   string   `json:"reason,omitempty"`
	}{"restore", in.Name, in.RunID, in.Services, in.Reason})
	if fail != nil {
		return fail
	}
	return presentCreatedRequest(payload, "/restore/", "to restore database "+in.Name,
		"check the backup and the services, type the database's name and confirm with their passkey")
}

// databaseRestore is the restore part of a request.
type databaseRestore struct {
	RunID    string       `json:"run_id"`
	Services []string     `json:"services"`
	Run      *databaseRun `json:"run"`
}

func (r *databaseRestore) clean() bool {
	if !uuidPattern.MatchString(r.RunID) || r.Run != nil && !r.Run.clean() {
		return false
	}
	r.Services = publicStrings(r.Services)
	return true
}

// text says how an approved restore stands.
func (r databaseRestore) text() string {
	run := r.Run
	if run == nil {
		return " Its run is no longer recorded."
	}
	var out string
	switch {
	case run.Checking:
		out = " The connection was lost at the last moment, so Deploybot is finding out which data the database holds. The services stay stopped until then. Do not start another restore."
	case run.State == "succeeded":
		out = fmt.Sprintf(" The database now holds the backup. To undo it, use request_restore with run_id %s, the safety copy of the data before.", run.ID)
		if !run.Stored {
			out = " The database now holds the backup."
		}
	case run.State == "failed" && run.Reason != nil && run.Reason.Code == "unknown":
		out = " It ended without a clear outcome: check which data the database holds before anything else."
	case run.State == "failed":
		out = " The restore " + run.text() + ". The database still holds the data from before."
	default:
		out = " The restore is " + run.text() + ". Ask again in about a minute."
	}
	for _, s := range run.Services {
		if s.State == "not_started" {
			out += " " + s.Name + " on " + s.HostName + " could not be started again: check it with entry_logs and run_entry."
		}
	}
	return out
}
