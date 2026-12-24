package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

const removeEntrySchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["project_id", "entry", "host_id", "idempotency_key"],
  "properties": {
    "project_id": {"type": "string", "format": "uuid"},
    "entry": {"type": "string", "pattern": "^[a-z0-9][a-z0-9-]{0,47}$"},
    "host_id": {"type": "string", "format": "uuid"},
    "idempotency_key": {"type": "string", "pattern": "^[A-Za-z0-9._:-]{1,128}$"}
  }
}`

// registerRemoveEntry is api-v1 v1.79 part 1 (DD f76v): the existing
// catalog remove route, plan then confirm, one host per call.
func registerRemoveEntry(server *mcp.Server, api *apiclient.Client) {
	addTool(server, &mcp.Tool{
		Name:        "remove_entry",
		Title:       "Remove an entry from a host",
		Description: "Stop and remove a catalog image entry's container on one host, and the previous copy a deploy leaves there (when the plan says so: it needs a recent bot-agent), so a later rollback_entry pulls that version from the registry again; its volumes are kept, and the entry stays in the catalog (deploy_entry runs it again). Use it to take an entry off one host; to delete an entry with its containers, use delete_catalog_entry with remove_containers. It also removes the container a deleted entry left behind (list_services still shows it on that host): pass the deleted entry's name, also for a container listed as <project>-<entry>-prev, the entry's previous copy; that needs project owner or admin. Otherwise it requires the deploy permission. The host must be online and run containers. The action is real and is audited. Nothing runs until a second confirm call with the returned confirmation id, after the user agrees. This call does not contact the host.",
		Annotations: mutatingAnnotations(false),
		InputSchema: json.RawMessage(removeEntrySchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		var in struct {
			ProjectID      string `json:"project_id"`
			Entry          string `json:"entry"`
			HostID         string `json:"host_id"`
			IdempotencyKey string `json:"idempotency_key"`
		}
		if err := decodeArgs(raw, &in); err != nil {
			return badRequest(err)
		}
		if err := validateEntryAction(in.ProjectID, in.Entry, in.HostID, in.IdempotencyKey); err != nil {
			return badRequest(err)
		}
		// This POST only reserves a confirmation; confirm removes.
		path := idPath("v1", "projects", in.ProjectID, "catalog", in.Entry, "remove")
		body := struct {
			HostID         string `json:"host_id"`
			IdempotencyKey string `json:"idempotency_key"`
		}{HostID: in.HostID, IdempotencyKey: in.IdempotencyKey}
		status, payload, fail, apiErr := callStatusErr(ctx, api, http.MethodPost, path, nil, body)
		if apiErr != nil && apiErr.Status == http.StatusNotFound {
			// api-v1 v1.79: the entry is gone; remove its leftover
			// container on that host. That route claims the key only
			// when the host still reports the container.
			leftover := idPath("v1", "projects", in.ProjectID, "hosts", in.HostID, "services", in.Entry, "remove")
			status, payload, fail = postStatus(ctx, api, leftover, struct {
				IdempotencyKey string `json:"idempotency_key"`
			}{IdempotencyKey: in.IdempotencyKey})
		}
		if fail != nil {
			return fail
		}
		return withConfirmHint(confirmationOnly(status, payload))
	})
}

// containersRemoved presents a confirm that removed containers (api-v1
// v1.79): a delete with remove_containers ({"deleted": true,
// "containers_removed": [...]}) or a deleted entry's leftover
// ({"containers_removed": [...]}). Host names are shown as data.
func containersRemoved(payload json.RawMessage) (*mcp.CallToolResult, bool) {
	var body struct {
		Deleted bool `json:"deleted"`
		Removed *[]struct {
			HostID   string `json:"host_id"`
			HostName string `json:"host_name"`
		} `json:"containers_removed"`
	}
	if json.Unmarshal(payload, &body) != nil || body.Removed == nil {
		return nil, false
	}
	type host struct {
		HostID   string `json:"host_id"`
		HostName string `json:"host_name"`
	}
	hosts := []host{}
	names := make([]string, 0, len(*body.Removed))
	for _, h := range *body.Removed {
		if requireUUID("host_id", h.HostID) != nil {
			return toolError("error", "remove response was not usable"), true
		}
		hosts = append(hosts, host{HostID: h.HostID, HostName: h.HostName})
		names = append(names, summaryField(h.HostName))
	}
	where := strings.Join(names, ", ")
	var text string
	switch {
	case body.Deleted && len(names) == 0:
		text = "deleted the catalog entry; no host reported a container of it."
	case body.Deleted:
		text = "removed the entry's container on " + where + " (volumes kept), then deleted the catalog entry."
	default:
		text = "removed the container on " + where + "; its volumes are kept."
	}
	out, _ := json.Marshal(map[string]any{"deleted": body.Deleted, "containers_removed": hosts})
	return present(out, text), true
}
