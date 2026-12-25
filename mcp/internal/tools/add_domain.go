package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

// add_domain and verify_domain (api-v1 v1.94, spec
// docs/spec-mcp-add-verify-domain.md): the agent adds a domain and has its
// TXT record checked. Neither lets a project use a name: assigning it stays
// the person's, through propose_setup.

const addDomainSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["org_id", "name"],
  "properties": {
    "org_id": {"type": "string", "format": "uuid", "description": "The organization (list_orgs, or a project's org_id in list_projects)."},
    "name": {"type": "string", "maxLength": 253, "description": "The domain, lowercase, such as example.com or app.example.com."}
  }
}`

const verifyDomainSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["org_id", "domain_id"],
  "properties": {
    "org_id": {"type": "string", "format": "uuid", "description": "The organization the domain is in."},
    "domain_id": {"type": "string", "format": "uuid", "description": "The domain's id (add_domain or list_domains)."}
  }
}`

// domainRule starts both tool descriptions.
const domainRule = "This does not let any project use the name: only the person can approve that, through propose_setup."

var errDomainShape = errors.New("domain response was not usable")

func registerDomainSteps(server *mcp.Server, api *apiclient.Client) {
	addTool(server, &mcp.Tool{
		Name:  "add_domain",
		Title: "Add a domain",
		Description: domainRule + " Add a domain to an organization, so that its hostnames can be routed later. Call list_domains first: a name under a domain that is already verified needs no add, only propose_setup. " +
			"Returns the domain (id, name, status, txt_name, txt_value, next) and already, true when the organization had it before; calling again is safe and never changes the TXT value. " +
			"A new domain is pending: add the DNS TXT record txt_name with value txt_value at its DNS provider (with a DNS tool you have, or ask the person), then call verify_domain. " +
			"Needs owner or admin of the organization. Only the person deletes a domain, on the console's Domains page. Does not contact any host or DNS server.",
		Annotations: mutatingAnnotations(false),
		InputSchema: json.RawMessage(addDomainSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		var in struct {
			OrgID string `json:"org_id"`
			Name  string `json:"name"`
		}
		if err := decodeArgs(raw, &in); err != nil {
			return badRequest(err)
		}
		if err := requireUUID("org_id", in.OrgID); err != nil {
			return badRequest(err)
		}
		if len(in.Name) > 253 || !routeHostPattern.MatchString(in.Name) {
			return badRequest(errors.New("invalid name: a lowercase domain such as example.com"))
		}
		return addDomain(ctx, api, in.OrgID, in.Name)
	})

	addTool(server, &mcp.Tool{
		Name:  "verify_domain",
		Title: "Verify a domain",
		Description: domainRule + " Check a domain's DNS TXT record now, once. Returns the domain (id, name, status, txt_name, txt_value, next) and verified. " +
			"verified false means the record is not visible yet, which is not a failure: DNS changes can take a few minutes, so check the record against txt_name and txt_value and call again in a minute or two. " +
			"Once verified, call propose_setup with its domain_id for the person to approve which project uses which name. " +
			"Needs owner or admin of the organization. Looks up public DNS. Does not contact any host.",
		Annotations: mutatingAnnotations(true),
		InputSchema: json.RawMessage(verifyDomainSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		var in struct {
			OrgID    string `json:"org_id"`
			DomainID string `json:"domain_id"`
		}
		if err := decodeArgs(raw, &in); err != nil {
			return badRequest(err)
		}
		if err := requireUUID("org_id", in.OrgID); err != nil {
			return badRequest(err)
		}
		if err := requireUUID("domain_id", in.DomainID); err != nil {
			return badRequest(err)
		}
		return verifyDomain(ctx, api, in.OrgID, in.DomainID)
	})
}

func addDomain(ctx context.Context, api *apiclient.Client, orgID, name string) *mcp.CallToolResult {
	_, payload, fail, apiErr := callStatusErr(ctx, api, http.MethodPost, idPath("v1", "orgs", orgID, "domains"), nil, map[string]string{"name": name})
	if fail == nil {
		var row map[string]any
		if json.Unmarshal(payload, &row) != nil {
			return toolError("error", errDomainShape.Error())
		}
		d, ok := projectDomain(row)
		if !ok || d.Name != name {
			return toolError("error", errDomainShape.Error())
		}
		return presentDomainStep(d, "already", false, "Added "+d.Name+".")
	}
	// A conflict may be the domain the org already has: a retry gets it back.
	if apiErr != nil && apiErr.Code == "conflict" {
		if d, ok := findDomain(ctx, api, orgID, func(d domainItem) bool { return d.Name == name }); ok {
			return presentDomainStep(d, "already", true, d.Name+" was already added ("+d.Status+").")
		}
	}
	return fail
}

func verifyDomain(ctx context.Context, api *apiclient.Client, orgID, domainID string) *mcp.CallToolResult {
	_, payload, fail, apiErr := callStatusErr(ctx, api, http.MethodPost, idPath("v1", "orgs", orgID, "domains", domainID, "verify"), nil, nil)
	if fail == nil {
		var row map[string]any
		if json.Unmarshal(payload, &row) != nil {
			return toolError("error", errDomainShape.Error())
		}
		d, ok := projectDomain(row)
		if !ok || d.ID != domainID || d.Status != "verified" {
			return toolError("error", errDomainShape.Error())
		}
		return presentDomainStep(d, "verified", true, d.Name+" is verified.")
	}
	if apiErr == nil || !txtNotFound(apiErr) {
		return fail
	}
	// Not visible yet is an answer, not an error.
	d, ok := findDomain(ctx, api, orgID, func(d domainItem) bool { return d.ID == domainID })
	if !ok {
		return fail
	}
	return presentDomainStep(d, "verified", false,
		fmt.Sprintf("%s: the TXT record is not visible yet (status %s). This is not a failure: DNS changes can take a few minutes, so call verify_domain again in a minute or two.", d.Name, d.Status))
}

// txtNotFound reports a verify refused because the record is not there yet;
// a name another organization holds is the same code without this payload.
func txtNotFound(err *apiclient.Error) bool {
	var p struct {
		Found *bool `json:"txt_found"`
	}
	return err.Code == "conflict" && json.Unmarshal(err.Payload, &p) == nil && p.Found != nil && !*p.Found
}

// findDomain reads the org's list for one domain.
func findDomain(ctx context.Context, api *apiclient.Client, orgID string, match func(domainItem) bool) (domainItem, bool) {
	items, fail := readDomains(ctx, api, orgID)
	if fail != nil {
		return domainItem{}, false
	}
	for _, d := range items {
		if match(d) {
			return d, true
		}
	}
	return domainItem{}, false
}

// presentDomainStep is one domain with a flag, its summary and next step.
func presentDomainStep(d domainItem, flag string, value bool, summary string) *mcp.CallToolResult {
	raw, err := json.Marshal(d)
	if err != nil {
		return toolError("error", errDomainShape.Error())
	}
	var out map[string]any
	if json.Unmarshal(raw, &out) != nil {
		return toolError("error", errDomainShape.Error())
	}
	out[flag] = value
	if raw, err = json.Marshal(out); err != nil {
		return toolError("error", errDomainShape.Error())
	}
	return present(raw, summary+"\n"+d.Next)
}
