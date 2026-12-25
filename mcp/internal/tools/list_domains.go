package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

// list_domains (api-v1 v1.82, DD 3zrs): an org's domains with their state
// and the DNS TXT record to add, so an agent never reads the console for
// it. add_domain and verify_domain (add_domain.go) are the agent's steps;
// assigning takes the person's approval and deleting stays console only.

const listDomainsSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["org_id"],
  "properties": {
    "org_id": {"type": "string", "format": "uuid", "description": "The organization (list_orgs, or a project's org_id in list_projects)."}
  }
}`

// txtValuePattern is the API's TXT value: the fixed prefix and a base64url
// token. It is published in public DNS by design, so it is shown exactly.
var txtValuePattern = regexp.MustCompile(`^deploybot-verify=[A-Za-z0-9_-]{16,128}$`)

var domainStatuses = map[string]bool{"pending": true, "verified": true, "lapsed": true}

type domainAssignment struct {
	ProjectID   string `json:"project_id"`
	ProjectName string `json:"project_name"`
	Pattern     string `json:"pattern"`
	Name        string `json:"name"`
}

type domainItem struct {
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	Status      string             `json:"status"`
	TXTName     string             `json:"txt_name"`
	TXTValue    string             `json:"txt_value"`
	VerifiedAt  any                `json:"verified_at"`
	LastCheckAt any                `json:"last_check_at"`
	Assignments []domainAssignment `json:"assignments"`
	Next        string             `json:"next"`
}

func registerListDomains(server *mcp.Server, api *apiclient.Client) {
	addTool(server, &mcp.Tool{
		Name:  "list_domains",
		Title: "List domains",
		Description: "List an organization's domains (org owners and admins only): id, name, status (pending: its TXT record is not found yet; verified; lapsed: the daily check stopped finding it), txt_name and txt_value (the exact DNS TXT record that proves the org controls the domain), verified_at, last_check_at, the assignments (project and pattern, with the name written out) and next, the step for each domain. " +
			"For a pending or lapsed domain, add the TXT record at the domain's DNS provider (with a DNS tool you have, or ask the person), then call verify_domain. add_domain adds a new one. A verified domain is assigned to a project with propose_setup (domain_id and domain_pattern), which the person approves; set_routes then takes hostnames under it. " +
			"console_url is the organization's Domains page, for a person who wants to do a step by hand and for deleting a domain, which is console only. Changes nothing. Reads stored API data. Does not contact any host or DNS server.",
		Annotations: readOnlyAnnotations(false),
		InputSchema: json.RawMessage(listDomainsSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		var in struct {
			OrgID string `json:"org_id"`
		}
		if err := decodeArgs(raw, &in); err != nil {
			return badRequest(err)
		}
		if err := requireUUID("org_id", in.OrgID); err != nil {
			return badRequest(err)
		}
		items, fail := readDomains(ctx, api, in.OrgID)
		if fail != nil {
			return fail
		}
		link := orgDomainsURL(api, in.OrgID)
		out, err := json.Marshal(struct {
			Items      []domainItem `json:"items"`
			ConsoleURL string       `json:"console_url,omitempty"`
		}{items, link})
		if err != nil {
			return toolError("error", "domains response was not usable")
		}
		return present(out, summarizeDomains(items, link))
	})
}

// readDomains reads the org's domains, each rebuilt from checked fields.
func readDomains(ctx context.Context, api *apiclient.Client, orgID string) ([]domainItem, *mcp.CallToolResult) {
	payload, fail := get(ctx, api, idPath("v1", "orgs", orgID, "domains"), nil)
	if fail != nil {
		return nil, fail
	}
	var body struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		return nil, toolError("error", "domains response was not usable")
	}
	items := make([]domainItem, 0, len(body.Items))
	for _, row := range body.Items {
		if d, ok := projectDomain(row); ok {
			items = append(items, d)
		}
	}
	return items, nil
}

// projectDomain rebuilds one API item from checked fields. An item whose
// id, name, status or TXT record breaks its rule is left out.
func projectDomain(row map[string]any) (domainItem, bool) {
	d := domainItem{
		ID:       stringField(row, "id"),
		Name:     stringField(row, "name"),
		Status:   stringField(row, "status"),
		TXTName:  stringField(row, "txt_name"),
		TXTValue: stringField(row, "txt_value"),
	}
	if !uuidPattern.MatchString(d.ID) || len(d.Name) > 253 || !routeHostPattern.MatchString(d.Name) ||
		!domainStatuses[d.Status] || d.TXTName != "_deploybot."+d.Name || !txtValuePattern.MatchString(d.TXTValue) {
		return domainItem{}, false
	}
	d.VerifiedAt = rfc3339OrNil(row, "verified_at")
	d.LastCheckAt = rfc3339OrNil(row, "last_check_at")
	d.Assignments = []domainAssignment{}
	rows, _ := row["assignments"].([]any)
	for _, r := range rows {
		a, _ := r.(map[string]any)
		pattern := stringField(a, "pattern")
		projectID := stringField(a, "project_id")
		if !uuidPattern.MatchString(projectID) || len(pattern) > 253 || !assignLinkPattern.MatchString(pattern) {
			continue
		}
		d.Assignments = append(d.Assignments, domainAssignment{
			ProjectID:   projectID,
			ProjectName: publicString(stringField(a, "project_name")),
			Pattern:     pattern,
			Name:        patternFullName(d.Name, pattern),
		})
	}
	d.Next = domainNext(d)
	return d, true
}

// rfc3339OrNil keeps an RFC 3339 time string; anything else is null.
func rfc3339OrNil(row map[string]any, key string) any {
	s, ok := row[key].(string)
	if !ok {
		return nil
	}
	if _, err := time.Parse(time.RFC3339, s); err != nil {
		return nil
	}
	return s
}

// domainNext is the agent's next step for one domain.
func domainNext(d domainItem) string {
	record := fmt.Sprintf("add the DNS TXT record %s with value %s at the domain's DNS provider", d.TXTName, d.TXTValue)
	switch {
	case d.Status == "pending":
		return "A" + record[1:] + ", then call verify_domain with domain_id " + d.ID + "."
	case d.Status == "lapsed":
		return "The last check did not find the TXT record, so new routes under it are refused: " + record + " again, then call verify_domain with domain_id " + d.ID + "."
	case len(d.Assignments) == 0:
		return fmt.Sprintf("Verified but not assigned to any project: call propose_setup with domain_id %s and domain_pattern (@, *, or a name below %s) for the person to approve.", d.ID, d.Name)
	default:
		return "Verified and assigned: set_routes takes hostnames under it in the assigned projects. Another project or name takes a propose_setup with domain_id " + d.ID + "."
	}
}

func summarizeDomains(items []domainItem, link string) string {
	if len(items) == 0 {
		return withLink("0 domains. Add one with add_domain, or an org owner or admin adds it on the Domains page.", link)
	}
	parts := make([]string, 0, len(items))
	steps := make([]string, 0, len(items))
	for _, d := range items {
		parts = append(parts, fmt.Sprintf("%s (%s)", d.Name, d.Status))
		steps = append(steps, d.Name+": "+d.Next)
	}
	text := withPreview(fmt.Sprintf("%d domains", len(items)), parts) + "\n" + strings.Join(steps, "\n")
	return withLink(text+"\nA person can also do these steps on the Domains page.", link)
}
