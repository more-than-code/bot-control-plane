package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

// set_routes and list_routes (api-v1 v1.35 item 6). Routes are an entry's
// public addresses (hostname and path to a port) served by the host's
// Deploybot edge. Domains and the edge switch are console only.

const maxRoutes = 16

var (
	routeHostPattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	routePathPattern = regexp.MustCompile(`^/$|^(/[A-Za-z0-9._~-]+){1,16}$`)
	noStorePattern   = regexp.MustCompile(`^(/[A-Za-z0-9._~-]+){1,16}/?$`)
)

const setRoutesSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["project_id", "entry", "routes", "idempotency_key"],
  "properties": {
    "project_id": {"type": "string", "format": "uuid"},
    "entry": {"type": "string", "pattern": "^[a-z0-9][a-z0-9-]{0,47}$"},
    "idempotency_key": {"type": "string", "pattern": "^[A-Za-z0-9._:-]{1,128}$"},
    "routes": {
      "type": "array",
      "maxItems": 16,
      "description": "The entry's complete list of routes; it replaces the current one. [] removes them all.",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["hostname", "port"],
        "properties": {
          "hostname": {"type": "string", "maxLength": 253, "description": "Lowercase, under a verified domain an org admin assigned to the project."},
          "path_prefix": {"type": "string", "description": "/ (default) or /seg[/seg…]."},
          "port": {"type": "integer", "minimum": 1, "maximum": 65535, "description": "For an image entry, a container port the entry publishes in ports (127.0.0.1 is enough). For a program, the port it listens on."},
          "client_ip_from": {"type": "string", "enum": ["cloudflare"], "description": "Only when the site sits behind Cloudflare: trust CF-Connecting-IP from Cloudflare's ranges."},
          "no_store_paths": {"type": "array", "maxItems": 8, "items": {"type": "string"}, "description": "Path prefixes whose responses get Cache-Control: private, no-store."}
        }
      }
    }
  }
}`

const listRoutesSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["project_id"],
  "properties": {
    "project_id": {"type": "string", "format": "uuid"},
    "entry": {"type": "string", "pattern": "^[a-z0-9][a-z0-9-]{0,47}$", "description": "One entry's routes; omit for the whole project."}
  }
}`

type routeArg struct {
	Hostname     string   `json:"hostname"`
	PathPrefix   *string  `json:"path_prefix,omitempty"`
	Port         int      `json:"port"`
	ClientIPFrom *string  `json:"client_ip_from,omitempty"`
	NoStorePaths []string `json:"no_store_paths,omitempty"`
}

// confirmationRoutes is confirmationCatalog for a routes plan, whose API
// text puts each address that goes live or stops on its own line: the
// line breaks are kept, every other control character is replaced.
func confirmationRoutes(status int, payload json.RawMessage) *mcp.CallToolResult {
	if status != http.StatusAccepted {
		return toolError("error", "expected a confirmation")
	}
	var body map[string]any
	if err := json.Unmarshal(payload, &body); err != nil || body == nil {
		return toolError("error", errConfirmationShape.Error())
	}
	plan, _ := body["plan"].(string)
	lines := strings.Split(plan, "\n")
	for i, line := range lines {
		lines[i] = replaceControls(line)
	}
	out := map[string]any{}
	if v, ok := body["confirmation_id"].(string); ok {
		out["confirmation_id"] = publicString(v)
	}
	if v, ok := body["expires_at"].(string); ok {
		out["expires_at"] = publicString(v)
	}
	if plan != "" {
		out["plan"] = strings.Join(lines, "\n")
	}
	if len([]rune(plan)) > maxCatalogPlanRunes {
		return toolError("error", "plan too long to show")
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return toolError("error", errConfirmationShape.Error())
	}
	return finishConfirmation(encoded, nil)
}

// assignLinkPattern is an assignment pattern of the refusal payload: "@",
// "*", a relative name or "*." and one.
var assignLinkPattern = regexp.MustCompile(`^@$|^(\*\.)?[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

// assignLinkSentence reads the payload of an unassigned-hostname refusal
// (api-v1 v1.52) and returns the sentence that tells the agent who assigns
// that one name, with console_url's link when BOT_MCP_CONSOLE_ORIGIN is
// set. Assigning a domain is console only, so the agent never does it: it
// posts the link. The link is built here from checked ids, never taken from
// the payload.
func assignLinkSentence(api *apiclient.Client, payload json.RawMessage, projectID string) string {
	var in struct {
		Hostname string `json:"hostname"`
		Domain   string `json:"domain"`
		DomainID string `json:"domain_id"`
		OrgID    string `json:"org_id"`
		Pattern  string `json:"pattern"`
		Name     string `json:"name"`
	}
	if len(payload) == 0 || json.Unmarshal(payload, &in) != nil {
		return ""
	}
	if !routeHostPattern.MatchString(in.Hostname) || !routeHostPattern.MatchString(in.Domain) ||
		!assignLinkPattern.MatchString(in.Pattern) || len(in.Pattern) > 253 ||
		in.Name != patternFullName(in.Domain, in.Pattern) ||
		!uuidPattern.MatchString(in.DomainID) || !uuidPattern.MatchString(in.OrgID) {
		return ""
	}
	text := fmt.Sprintf(" %s is under domain %s, which an org owner or admin can assign to this project (assigning a domain is console only): ask the person to assign %s, then set the routes again.", in.Hostname, in.Domain, in.Name)
	return withLink(text, domainAssignURL(api, in.OrgID, in.DomainID, projectID, in.Pattern))
}

// domainStepSentence is the person's next step when set_routes is refused
// because no verified domain of the org covers a hostname (DD dcae): add the
// domain, or verify the one already added. "" for any other refusal, and
// when the project's org cannot be read. Links are built from checked ids.
func domainStepSentence(ctx context.Context, api *apiclient.Client, projectID string, routes []routeArg, msg string) string {
	i := slices.IndexFunc(routes, func(r routeArg) bool {
		return msg == r.Hostname+" is not under a verified domain assigned to this project"
	})
	lapsed := lapsedDomainMsg.MatchString(msg)
	if i < 0 && !lapsed {
		return ""
	}
	orgID := projectOrgID(ctx, api, projectID)
	if orgID == "" {
		return ""
	}
	if lapsed {
		return withLink(". "+verifyDomainStep, orgDomainsURL(api, orgID))
	}
	hostname := routes[i].Hostname
	if name := unverifiedDomainFor(ctx, api, orgID, hostname); name != "" {
		return withLink(fmt.Sprintf(". Domain %s is added but not verified. %s", name, verifyDomainStep), orgDomainsURL(api, orgID))
	}
	return withLink(". Ask an org owner or admin to add the domain (adding one is console only): the link opens the form with the name filled in. Then list_domains gives the DNS TXT record to add.", domainAddURL(api, orgID, hostname))
}

// lapsedDomainMsg is the API's refusal of a new route under a lapsed domain.
var lapsedDomainMsg = regexp.MustCompile(`^domain [a-z0-9.-]{1,253} has lapsed; verify it again before adding routes under it$`)

const verifyDomainStep = "list_domains gives the DNS TXT record to add; then ask an org owner or admin to click Verify on the Domains page (console only)."

// unverifiedDomainFor is the most specific pending or lapsed domain of the
// org that hostname is under, or "" when there is none or the caller may not
// read the org's domains (org owners and admins only).
func unverifiedDomainFor(ctx context.Context, api *apiclient.Client, orgID, hostname string) string {
	payload, fail := get(ctx, api, idPath("v1", "orgs", orgID, "domains"), nil)
	if fail != nil {
		return ""
	}
	var body struct {
		Items []map[string]any `json:"items"`
	}
	if json.Unmarshal(payload, &body) != nil {
		return ""
	}
	best := ""
	for _, row := range body.Items {
		d, ok := projectDomain(row)
		if ok && d.Status != "verified" && len(d.Name) > len(best) && (hostname == d.Name || strings.HasSuffix(hostname, "."+d.Name)) {
			best = d.Name
		}
	}
	return best
}

// patternFullName writes an assignment pattern out, as the API does.
func patternFullName(domain, pattern string) string {
	if pattern == "@" {
		return domain
	}
	return pattern + "." + domain
}

func validateRoutes(routes []routeArg) error {
	if routes == nil {
		return errors.New("routes is required; [] removes all routes")
	}
	if len(routes) > maxRoutes {
		return fmt.Errorf("at most %d routes per entry", maxRoutes)
	}
	for _, r := range routes {
		if len(r.Hostname) > 253 || !routeHostPattern.MatchString(r.Hostname) {
			return errors.New("invalid hostname: a lowercase name such as app.example.com")
		}
		if r.PathPrefix != nil && !routePathPattern.MatchString(*r.PathPrefix) {
			return errors.New("invalid path_prefix: / or /seg[/seg…]")
		}
		if r.Port < 1 || r.Port > 65535 {
			return errors.New("invalid port")
		}
		if r.ClientIPFrom != nil && *r.ClientIPFrom != "cloudflare" {
			return errors.New("client_ip_from must be cloudflare or absent")
		}
		if len(r.NoStorePaths) > 8 {
			return errors.New("at most 8 no_store_paths per route")
		}
		for _, p := range r.NoStorePaths {
			if !noStorePattern.MatchString(p) {
				return errors.New("invalid no_store_paths: path prefixes such as /evidence/")
			}
		}
	}
	return nil
}

func registerRoutes(server *mcp.Server, api *apiclient.Client) {
	addTool(server, &mcp.Tool{
		Name:  "set_routes",
		Title: "Set an entry's routes",
		Description: "Replace a catalog entry's public routes (hostname and optional path to a port), served over HTTPS with automatic certificates by the Deploybot edge on the host where the entry runs. Nothing changes until confirm after the user agrees; the plan names every address that goes live or stops, one per line. " +
			"Each hostname must be under a domain an org admin verified and assigned to the project in the console (domains and turning the edge on are console only). A hostname that is under a verified domain of the org but not assigned yet is refused with a console link an org owner or admin opens to assign that one name; one under no verified domain is refused with a link that opens the Add domain form with the name filled in, or the Domains page when the domain is added but not verified. Show them the link, and never try to add or assign a domain yourself. For an image entry the port is a container port the entry publishes in ports (127.0.0.1 is enough). " +
			"A hostname and path already routed elsewhere is refused. A route stays pending until the entry runs on a host whose edge is on; check_readiness reports what is missing. Routes never change the entry's spec or restart it. " +
			"Needs project owner or admin. Does not contact any host; after confirm the API updates the host's edge.",
		Annotations: mutatingAnnotations(false),
		InputSchema: json.RawMessage(setRoutesSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		var in struct {
			ProjectID      string     `json:"project_id"`
			Entry          string     `json:"entry"`
			Routes         []routeArg `json:"routes"`
			IdempotencyKey string     `json:"idempotency_key"`
		}
		if err := decodeArgs(raw, &in); err != nil {
			return badRequest(err)
		}
		if err := requireUUID("project_id", in.ProjectID); err != nil {
			return badRequest(err)
		}
		if err := requireEntryName(in.Entry); err != nil {
			return badRequest(err)
		}
		if err := requireIdempotencyKey(in.IdempotencyKey); err != nil {
			return badRequest(err)
		}
		if err := validateRoutes(in.Routes); err != nil {
			return badRequest(err)
		}
		body := struct {
			Routes         []routeArg `json:"routes"`
			IdempotencyKey string     `json:"idempotency_key"`
		}{in.Routes, in.IdempotencyKey}
		status, payload, fail, apiErr := callStatusErr(ctx, api, http.MethodPut, idPath("v1", "projects", in.ProjectID, "catalog", in.Entry, "routes"), nil, body)
		if fail != nil {
			if apiErr != nil && apiErr.Code == "bad_request" {
				if link := assignLinkSentence(api, apiErr.Payload, in.ProjectID); link != "" {
					return toolError(apiErr.Code, redactText(apiErr.Msg)+link)
				}
				if step := domainStepSentence(ctx, api, in.ProjectID, in.Routes, apiErr.Msg); step != "" {
					return toolError(apiErr.Code, redactText(apiErr.Msg)+step)
				}
			}
			return fail
		}
		return confirmationRoutes(status, payload)
	})

	addTool(server, &mcp.Tool{
		Name:        "list_routes",
		Title:       "List routes",
		Description: "List a project's routes, or one entry's: hostname, path_prefix, port, options, the host and the state (live, pending until the entry runs on a host whose edge is on and the config is applied, or error). With no routes yet, console_url is the org's Domains page, where an org owner or admin adds, verifies and assigns the project's first domain. Reads stored API data. Does not contact any host.",
		Annotations: readOnlyAnnotations(false),
		InputSchema: json.RawMessage(listRoutesSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		var in struct {
			ProjectID string `json:"project_id"`
			Entry     string `json:"entry"`
		}
		if err := decodeArgs(raw, &in); err != nil {
			return badRequest(err)
		}
		if err := requireUUID("project_id", in.ProjectID); err != nil {
			return badRequest(err)
		}
		path := idPath("v1", "projects", in.ProjectID, "routes")
		if in.Entry != "" {
			if err := requireEntryName(in.Entry); err != nil {
				return badRequest(err)
			}
			path = idPath("v1", "projects", in.ProjectID, "catalog", in.Entry, "routes")
		}
		payload, fail := get(ctx, api, path, nil)
		if fail != nil {
			return fail
		}
		var body struct {
			Items []routeRow `json:"items"`
		}
		if err := json.Unmarshal(payload, &body); err != nil {
			return toolError("error", "routes response was not usable")
		}
		summary := summarizeRoutes(fmt.Sprintf("%d routes", len(body.Items)), body.Items)
		if len(body.Items) == 0 {
			if link := projectDomainsURL(ctx, api, in.ProjectID); link != "" {
				payload = withConsoleURL(payload, link)
				summary += ". A route's hostname must be under a domain an org owner or admin verified and assigned to this project; for a first domain, console_url opens the org's Domains page, where they add, verify and assign it, and list_domains shows each domain's state and the DNS TXT record to add. " + linkRule
			}
		}
		return present(payload, summary)
	})
}

// projectDomainsURL is the Domains page of the project's org, or "" when
// the project or its org cannot be read. Before a project's first route,
// no other result links there (DD 3g3q).
func projectDomainsURL(ctx context.Context, api *apiclient.Client, projectID string) string {
	return orgDomainsURL(api, projectOrgID(ctx, api, projectID))
}

// projectOrgID is the id of the project's org, or "" when it cannot be read.
func projectOrgID(ctx context.Context, api *apiclient.Client, projectID string) string {
	payload, fail := get(ctx, api, idPath("v1", "projects", projectID), nil)
	if fail != nil {
		return ""
	}
	var p struct {
		OrgID string `json:"org_id"`
	}
	if json.Unmarshal(payload, &p) != nil || !uuidPattern.MatchString(p.OrgID) {
		return ""
	}
	return p.OrgID
}

// withConsoleURL adds console_url to a JSON object payload; any other
// payload is returned unchanged.
func withConsoleURL(payload json.RawMessage, link string) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(payload, &m) != nil || m == nil {
		return payload
	}
	m["console_url"], _ = json.Marshal(link)
	b, err := json.Marshal(m)
	if err != nil {
		return payload
	}
	return b
}

type routeRow struct {
	Entry      string `json:"entry"`
	Hostname   string `json:"hostname"`
	PathPrefix string `json:"path_prefix"`
	Port       int    `json:"port"`
	State      string `json:"state"`
}

func summarizeRoutes(head string, rows []routeRow) string {
	parts := make([]string, 0, len(rows))
	for _, r := range rows {
		parts = append(parts, fmt.Sprintf("https://%s%s → %s port %d (%s)", summaryField(r.Hostname), summaryField(r.PathPrefix), summaryField(r.Entry), r.Port, summaryField(r.State)))
	}
	return withPreview(head, parts)
}

// routesConfirmed is the confirm result of a routes plan: {"entry","routes"}.
func routesConfirmed(payload json.RawMessage) (*mcp.CallToolResult, bool) {
	var body struct {
		Entry  *string    `json:"entry"`
		Routes []routeRow `json:"routes"`
	}
	if json.Unmarshal(payload, &body) != nil || body.Entry == nil || body.Routes == nil {
		return nil, false
	}
	return present(payload, summarizeRoutes("routes for "+summaryField(*body.Entry)+" set: "+fmt.Sprintf("%d routes", len(body.Routes)), body.Routes)), true
}
