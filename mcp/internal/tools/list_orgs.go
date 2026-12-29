package tools

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

const listOrgsSchema = `{"type":"object","additionalProperties":false}`

func registerListOrgs(server *mcp.Server, api *apiclient.Client) {
	addTool(server, &mcp.Tool{
		Name:        "list_orgs",
		Title:       "List organizations",
		Description: "List the organizations the signed-in user belongs to (id, name, handle, slug, role, personal). personal true is the person's own account, where projects are theirs alone until they turn it into an organization, on a project's Members tab in the console. name is free text that several organizations can share; handle is the unique name, or null when its owner has not picked one. An organization owns hosts and contains projects; its owners and admins act as admin on every project in it and can list all of its hosts with list_hosts org_id. Also returns enrol_server_url, this Deploybot server's address for hosts: when you run or hand over the bot-agent enrol command (install.sh enroll --approve), put exactly this value in --server and never another. Reads the caller's profile from stored API data. Read-only: create_org makes a new organization; its name, members, host approval and host access are managed in the console. best_way names the tool to call when you do not know the best way (how_to). Does not contact any host.",
		Annotations: readOnlyAnnotations(false),
		InputSchema: json.RawMessage(listOrgsSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		var in struct{}
		if err := decodeArgs(raw, &in); err != nil {
			return badRequest(err)
		}
		payload, fail := get(ctx, api, "/v1/me", nil)
		if fail != nil {
			return fail
		}
		orgs, found, err := projectOrgs(payload)
		if err != nil {
			return toolError("error", errStatusShape.Error())
		}
		if !found {
			return present(orgs, "0 orgs: this API predates organizations")
		}
		summary := summarizeOrgs(orgs)
		if server := enrolServerURL(payload); server != "" {
			summary += "\nEnrol server URL (from this Deploybot server): " + server
		}
		return present(withHowTo(orgs), summary)
	})
}

// projectOrgs keeps only the orgs list and the enrol server URL from a /v1/me
// body, so list_orgs does not repeat the profile and projects that
// list_projects returns.
// found is false when the body has no orgs key (an API older than v1.24);
// the list is then empty. A body that is not an object, or whose orgs is not
// an array of objects, is an error and is not shown.
func projectOrgs(payload json.RawMessage) (out json.RawMessage, found bool, err error) {
	var body map[string]json.RawMessage
	if err := json.Unmarshal(payload, &body); err != nil || body == nil {
		return nil, false, errStatusShape
	}
	raw, found := body["orgs"]
	if !found {
		return json.RawMessage(`{"orgs":[]}`), false, nil
	}
	var orgs []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &orgs); err != nil || orgs == nil {
		return nil, true, errStatusShape
	}
	for _, o := range orgs {
		if o == nil {
			return nil, true, errStatusShape
		}
	}
	out, err = json.Marshal(struct {
		Orgs           json.RawMessage `json:"orgs"`
		EnrolServerURL string          `json:"enrol_server_url,omitempty"`
	}{raw, enrolServerURL(payload)})
	if err != nil {
		return nil, true, errStatusShape
	}
	return out, true, nil
}

// enrolServerURL is agent_server_url from a /v1/me body (api-v1 v1.71), or ""
// when it is absent (an older API) or not a plain ws(s) URL that is safe
// inside single quotes in a shell command.
func enrolServerURL(payload json.RawMessage) string {
	var body struct {
		URL string `json:"agent_server_url"`
	}
	if json.Unmarshal(payload, &body) != nil || !safeServerURL(body.URL) {
		return ""
	}
	return body.URL
}

func safeServerURL(raw string) bool {
	if raw == "" || len(raw) > 2048 {
		return false
	}
	for _, r := range raw {
		if r <= ' ' || r > '~' || strings.ContainsRune(`'"$\`+"`", r) {
			return false
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Host == "" {
		return false
	}
	return u.Scheme == "wss" || u.Scheme == "ws"
}
