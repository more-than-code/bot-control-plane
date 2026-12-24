package tools

import (
	"context"
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

func registerUpdateCatalogEntry(server *mcp.Server, api *apiclient.Client) {
	addTool(server, catalogWriteTool(
		"update_catalog_entry",
		"Replace a catalog entry",
		"Image entries only. Replace an image catalog entry. An owner or admin may replace it. Nothing changes until confirm after the user agrees. The spec replaces the whole entry, so read it with get_catalog_entry first and send every field you keep; to change only the image, use set_entry_image. Program entries are edited in the console. Secret env values never go in spec.env; they live in env sets: spec.secret_env names a key of a shared env set (\"<set>.<KEY>\"), or keeps a secret only this entry uses as {\"fill\": true} (then call request_env_value with entry and key) or {\"generate\": {\"kind\": \"hex\"}}, stored in the entry's private set @<entry>; pair keys (a client ID and its secret) belong in one place. spec.healthcheck is optional; when set, test is required and the API checks the remaining rules and fills defaults. healthcheck.test is the command and its arguments, e.g. [\"redis-cli\",\"ping\"]; Deploybot adds Docker's CMD, so do not include CMD or CMD-SHELL; for a shell use [\"sh\",\"-c\",\"…\"]. spec.logging is optional; Deploybot defaults to 10 MB × 3 files, and an override sets both max_size_mb (1–100) and max_files (1–10). spec.health_policy is optional and for services only: on_deploy_failure rollback (default), stop or keep; on_unhealthy none (default), restart or rollback, which acts when Docker reports the container unhealthy (from spec.healthcheck, or else the image's own HEALTHCHECK; a deploy fails if neither exists, and a host whose agent is too old refuses it without spec.healthcheck) and cannot be combined with on_deploy_failure keep; unhealthy_after_sec (15–600, default 45) and max_actions_per_hour (1–10, default 3). A host whose agent lacks health policy support refuses a non-default policy at deploy time. spec.networks is optional: 1–4 shared network names the host's administrator (root) opened to this project in runner.toml (list_hosts shows them); other members reach the container by its name <project>-<entry>. spec.network is optional: \"host\" runs the container on the host's network (it binds the host's loopback; ports are not published, ports[].host is the loopback port its health check uses), cannot be combined with spec.networks, and deploy, rollback and run are refused unless the host's root allows the project in runner.toml host_network_projects. Does not contact the host.",
		catalogWriteSchema,
	), func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		var in catalogWriteArgs
		if err := decodeArgs(raw, &in); err != nil {
			return badRequest(err)
		}
		if err := validateCatalogWrite(in.ProjectID, in.Name, in.IdempotencyKey, in.Spec); err != nil {
			return badRequest(err)
		}
		path := idPath("v1", "projects", in.ProjectID, "catalog", in.Name)
		body := catalogReplaceBody{Kind: "image", Spec: in.Spec, IdempotencyKey: in.IdempotencyKey}
		status, payload, fail := putStatus(ctx, api, path, body)
		if fail != nil {
			return fail
		}
		return confirmationCatalog(status, payload)
	})
}
