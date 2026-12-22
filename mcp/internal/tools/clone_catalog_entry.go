package tools

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

// clone_catalog_entry (api-v1 v1.66): POST …/catalog/{source}/clone
// returns a plan; confirm applies it.

const cloneCatalogDescription = "Image entries only. Clone a service or job: copy the definition of catalog entry source into a new entry name in the same project (image, command, env, env sets, secret_env, files, ports, health check and policy, logging, networks). The entry's own secrets (its private set) are copied with their values on the server; values are never shown. Volumes get the new entry's name as a prefix (data becomes <name>-data), so the clone starts with empty volumes. Host ports are copied; the plan warns when both would clash on one host. Routes, permissions and health checks are not copied. Returns the plan and confirmation_id. Nothing changes until confirm after the user agrees; confirm returns the new entry with cloned_from and warnings. Change ports or anything else afterwards with update_catalog_entry, then deploy with deploy_entry. Project owners only. Program entries are cloned in the console. Does not contact the host."

const cloneCatalogSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["project_id", "source", "name", "idempotency_key"],
  "properties": {
    "project_id": {"type": "string", "format": "uuid"},
    "source": {"type": "string", "pattern": "^[a-z0-9][a-z0-9-]{0,47}$", "description": "the entry to copy"},
    "name": {"type": "string", "pattern": "^[a-z0-9][a-z0-9-]{0,47}$", "description": "the new entry's name"},
    "idempotency_key": {"type": "string", "pattern": "^[A-Za-z0-9._:-]{1,128}$"}
  }
}`

type cloneCatalogArgs struct {
	ProjectID      string `json:"project_id"`
	Source         string `json:"source"`
	Name           string `json:"name"`
	IdempotencyKey string `json:"idempotency_key"`
}

type cloneCatalogBody struct {
	Name           string `json:"name"`
	IdempotencyKey string `json:"idempotency_key"`
}

func registerCloneCatalogEntry(server *mcp.Server, api *apiclient.Client) {
	addTool(server, catalogWriteTool("clone_catalog_entry", "Clone a catalog entry", cloneCatalogDescription, cloneCatalogSchema),
		func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
			var in cloneCatalogArgs
			if err := decodeArgs(raw, &in); err != nil {
				return badRequest(err)
			}
			if err := validateCatalogDelete(in.ProjectID, in.Name, in.IdempotencyKey); err != nil {
				return badRequest(err)
			}
			if !entryNamePattern.MatchString(in.Source) {
				return badRequest(errors.New("source must be a lowercase catalog name of at most 48 characters"))
			}
			path := idPath("v1", "projects", in.ProjectID, "catalog", in.Source, "clone")
			status, payload, fail := postStatus(ctx, api, path, cloneCatalogBody{Name: in.Name, IdempotencyKey: in.IdempotencyKey})
			if fail != nil {
				return fail
			}
			return confirmationCatalog(status, payload)
		})
}

// withClone adds cloned_from and warnings (api-v1 v1.66) to a projected
// catalog entry when the API answer carried them. Strings only, with
// control characters replaced.
func withClone(raw, projected json.RawMessage) (json.RawMessage, string, []any) {
	var answer struct {
		ClonedFrom *string `json:"cloned_from"`
		Warnings   []any   `json:"warnings"`
	}
	if json.Unmarshal(raw, &answer) != nil || answer.ClonedFrom == nil {
		return projected, "", nil
	}
	var row map[string]any
	if json.Unmarshal(projected, &row) != nil {
		return projected, "", nil
	}
	source := replaceControls(*answer.ClonedFrom)
	warnings := stringList(answer.Warnings)
	row["cloned_from"] = source
	row["warnings"] = warnings
	out, err := json.Marshal(row)
	if err != nil {
		return projected, "", nil
	}
	return out, source, warnings
}
