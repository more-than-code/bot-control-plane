package tools

import (
	"context"
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

func registerDeleteCatalogEntry(server *mcp.Server, api *apiclient.Client) {
	addTool(server, catalogWriteTool(
		"delete_catalog_entry",
		"Delete a catalog entry",
		"Image entries only. Delete an image catalog entry. Nothing changes until confirm after the user agrees. Program entries are deleted in the console. Pass remove_containers true to stop and remove the entry's container on every host that still reports one before the delete (its previous copy goes too when the plan says so; volumes are kept); if a host cannot, the entry is kept and the error names the host. Without it the containers are not stopped or removed, and the plan names the hosts that still have one. Does not contact the host; only the confirm of a plan with remove_containers does.",
		catalogDeleteSchema,
	), func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		var in catalogDeleteArgs
		if err := decodeArgs(raw, &in); err != nil {
			return badRequest(err)
		}
		if err := validateCatalogDelete(in.ProjectID, in.Name, in.IdempotencyKey); err != nil {
			return badRequest(err)
		}
		path := idPath("v1", "projects", in.ProjectID, "catalog", in.Name)
		status, payload, fail := deleteStatus(ctx, api, path, catalogDeleteBody{IdempotencyKey: in.IdempotencyKey, RemoveContainers: in.RemoveContainers})
		if fail != nil {
			return fail
		}
		return confirmationCatalog(status, payload)
	})
}
