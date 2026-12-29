package tools

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/more-than-code/product-kit/server/handle"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

// create_org and create_project (api-v1 v1.99, spec
// docs/spec-mcp-create-org-project.md): the agent makes them itself, because
// a new one is empty and grants nothing. Host access, host policy and
// domains stay the person's, through propose_setup.

const createOrgSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["name"],
  "properties": {
    "name": {"type": "string", "minLength": 1, "maxLength": 80, "description": "The organization's name, free text such as Acme Tools."},
    "handle": {"type": "string", "minLength": 1, "maxLength": 39, "description": "Optional unique name such as acme-tools: lowercase letters, digits and single hyphens. First come, first served across this server."}
  }
}`

const createProjectSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["org_id", "name"],
  "properties": {
    "org_id": {"type": "string", "format": "uuid", "description": "The organization to create it in (create_org or list_orgs)."},
    "name": {"type": "string", "minLength": 1, "maxLength": 80, "description": "The project's name. Its slug is made from it: Demo S01 becomes demo-s01."}
  }
}`

var errCreatedShape = errors.New("create response was not usable")

func registerCreateOrgProject(server *mcp.Server, api *apiclient.Client) {
	addTool(server, &mcp.Tool{
		Name:  "create_org",
		Title: "Create an organization",
		Description: "Create an empty organization owned by the signed-in person. Ask the person for its name, and for its unique name (handle) if they want one now. " +
			"Returns the organization (id, name, handle), console_url, its page, and already, true when they already own one with that handle, or with that name when no handle is given: nothing new is made then, so calling again is safe. " +
			"An organization owns hosts and contains projects. Next: create_project. " +
			"Only the person renames or deletes it and adds hosts and members, in the console. The server limits how many organizations a person's agents create in a day; over that the answer has a link to the filled-in form for the person. Does not contact any host.",
		Annotations: mutatingAnnotations(false),
		InputSchema: json.RawMessage(createOrgSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		var in struct {
			Name   string  `json:"name"`
			Handle *string `json:"handle"`
		}
		if err := decodeArgs(raw, &in); err != nil {
			return badRequest(err)
		}
		name, err := createName(in.Name)
		if err != nil {
			return badRequest(err)
		}
		uniqueName := ""
		if in.Handle != nil {
			if uniqueName, err = handle.Clean(*in.Handle); err != nil {
				return badRequest(errors.New("handle must be 1 to 39 lowercase letters, digits and single hyphens"))
			}
		}
		return createOrg(ctx, api, name, uniqueName)
	})

	addTool(server, &mcp.Tool{
		Name:  "create_project",
		Title: "Create a project",
		Description: "Create an empty project in an organization. Needs owner or admin of the organization. " +
			"Returns the project (id, name, slug, org_id) and already, true when the organization already has a project with that slug: that one is returned and nothing new is made, so calling again is safe. " +
			"A new project has no host, secret or catalog entry. Next: propose_setup with its id as project_id, for the person to approve host access, the host's allowlist and a domain. " +
			"Only the person renames or deletes it and adds members, in the console. The server limits how many projects a person's agents create in an hour; over that use propose_setup with project_name. Does not contact any host.",
		Annotations: mutatingAnnotations(false),
		InputSchema: json.RawMessage(createProjectSchema),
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
		name, err := createName(in.Name)
		if err != nil {
			return badRequest(err)
		}
		return createProject(ctx, api, in.OrgID, name)
	})
}

// createName is the API's name rule: 1 to 80 characters once trimmed, no
// control characters.
func createName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if n := utf8.RuneCountInString(name); n < 1 || n > 80 || strings.ContainsFunc(name, unicode.IsControl) {
		return "", errors.New("name must be 1 to 80 characters with no control characters")
	}
	return name, nil
}

// createLimited is the refusal of a create over the agent limit, with the
// way for the person to do it now. It is not clipped: a link must be whole.
func createLimited(rest string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "rate_limited: Deploybot does not take " + rest}}}
}

type createdOrg struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Handle *string `json:"handle"`
	Role   string  `json:"role,omitempty"`
}

func createOrg(ctx context.Context, api *apiclient.Client, name, uniqueName string) *mcp.CallToolResult {
	// Organization names are not unique, so only this read stops a retry from
	// making a second one.
	payload, fail := get(ctx, api, "/v1/me", nil)
	if fail != nil {
		return fail
	}
	var me struct {
		Orgs []createdOrg `json:"orgs"`
	}
	if json.Unmarshal(payload, &me) != nil {
		return toolError("error", errStatusShape.Error())
	}
	for _, o := range me.Orgs {
		same := o.Name == name
		if uniqueName != "" {
			same = o.Handle != nil && *o.Handle == uniqueName
		}
		if o.Role == "owner" && same {
			return presentCreatedOrg(api, o, true)
		}
	}
	body := map[string]string{"name": name}
	if uniqueName != "" {
		body["handle"] = uniqueName
	}
	_, payload, fail, apiErr := callStatusErr(ctx, api, http.MethodPost, "/v1/orgs", nil, body)
	if fail != nil {
		if link := newOrgURL(api, name, uniqueName); link != "" && apiErr != nil && apiErr.Code == "rate_limited" {
			return createLimited("more organizations through an agent now. Give the person this link: it opens the New organization form filled in, and they tap Create. " +
				"Then call create_org again with the same arguments to get its id. Open: " + link)
		}
		return fail
	}
	var o createdOrg
	if json.Unmarshal(payload, &o) != nil {
		return toolError("error", errCreatedShape.Error())
	}
	return presentCreatedOrg(api, o, false)
}

func presentCreatedOrg(api *apiclient.Client, o createdOrg, already bool) *mcp.CallToolResult {
	if !uuidPattern.MatchString(o.ID) || o.Name == "" {
		return toolError("error", errCreatedShape.Error())
	}
	link := orgURL(api, o.ID)
	out := map[string]any{"id": o.ID, "name": o.Name, "handle": o.Handle, "already": already}
	if link != "" {
		out["console_url"] = link
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return toolError("error", errCreatedShape.Error())
	}
	summary := "Created organization " + summaryField(o.Name) + "."
	if already {
		summary = "Organization " + summaryField(o.Name) + " already exists; nothing new was made."
	}
	return present(raw, withLink(summary+" Next: create_project with org_id "+o.ID+".", link))
}

type createdProject struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Slug  string `json:"slug"`
	OrgID string `json:"org_id"`
}

func createProject(ctx context.Context, api *apiclient.Client, orgID, name string) *mcp.CallToolResult {
	path := idPath("v1", "orgs", orgID, "projects")
	// The API gives a taken slug a number (demo-s01-2), so only this read
	// stops a retry from making a second project.
	payload, fail := get(ctx, api, path, nil)
	if fail != nil {
		return fail
	}
	var list struct {
		Items []createdProject `json:"items"`
	}
	if json.Unmarshal(payload, &list) != nil {
		return toolError("error", errStatusShape.Error())
	}
	slug := projectSlug(name)
	for _, p := range list.Items {
		if p.Slug == slug {
			return presentCreatedProject(p, orgID, true)
		}
	}
	_, payload, fail, apiErr := callStatusErr(ctx, api, http.MethodPost, path, nil, map[string]string{"name": name})
	if fail != nil {
		if apiErr != nil && apiErr.Code == "rate_limited" {
			return createLimited("more projects through an agent now. Call propose_setup with project_name, or projects for several: the person creates them with one Approve.")
		}
		return fail
	}
	var p createdProject
	if json.Unmarshal(payload, &p) != nil {
		return toolError("error", errCreatedShape.Error())
	}
	return presentCreatedProject(p, orgID, false)
}

func presentCreatedProject(p createdProject, orgID string, already bool) *mcp.CallToolResult {
	if !uuidPattern.MatchString(p.ID) || !strings.EqualFold(p.OrgID, orgID) || !projectSlugPattern.MatchString(p.Slug) {
		return toolError("error", errCreatedShape.Error())
	}
	raw, err := json.Marshal(struct {
		createdProject
		Already bool `json:"already"`
	}{p, already})
	if err != nil {
		return toolError("error", errCreatedShape.Error())
	}
	label := summaryField(p.Name) + " (" + p.Slug + ")"
	summary := "Created project " + label + "."
	if already {
		summary = "Project " + label + " already exists; nothing new was made."
	}
	return present(raw, summary+" Next: propose_setup with project_id "+p.ID+" for host access, the host's allowlist and a domain.")
}

// projectSlug is the API's store.Slug, which this package cannot import: the
// slug a project name gets.
func projectSlug(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if s := b.String(); s != "" && !strings.HasSuffix(s, "-") {
			b.WriteByte('-')
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > 80 {
		s = strings.Trim(s[:80], "-")
	}
	if s == "" {
		return "project"
	}
	return s
}
