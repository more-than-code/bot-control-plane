package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// listTools registers every tool and reads tools/list over an in-memory session.
func listTools(t *testing.T) []*mcp.Tool {
	t.Helper()
	ctx := context.Background()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	Register(server, nil)
	serverT, clientT := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, serverT, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "0"}, nil)
	cs, err := client.Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	return res.Tools
}

func listToolDescriptions(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, tool := range listTools(t) {
		out[tool.Name] = tool.Description
	}
	return out
}

// The Claude Connectors Directory review wants a title, a read-only or a
// destructive hint, and a name of at most 64 characters on every tool (DD fnzk).
func TestToolTitlesAndHints(t *testing.T) {
	tools := listTools(t)
	if len(tools) == 0 {
		t.Fatal("no tools registered")
	}
	titles := map[string]string{}
	for _, tool := range tools {
		if len(tool.Name) > 64 {
			t.Errorf("%s: name is %d characters, want at most 64", tool.Name, len(tool.Name))
		}
		if n := utf8.RuneCountInString(tool.Title); n < 5 || n > 40 || strings.TrimSpace(tool.Title) != tool.Title || strings.Contains(tool.Title, "_") {
			t.Errorf("%s: title %q is not 5 to 40 characters of plain words", tool.Name, tool.Title)
		}
		if other, ok := titles[tool.Title]; ok {
			t.Errorf("%s and %s share the title %q", tool.Name, other, tool.Title)
		}
		titles[tool.Title] = tool.Name
		a := tool.Annotations
		if a == nil {
			t.Errorf("%s has no annotations", tool.Name)
			continue
		}
		if a.Title != tool.Title {
			t.Errorf("%s: annotations title %q, tool title %q", tool.Name, a.Title, tool.Title)
		}
		destructive := a.DestructiveHint != nil && *a.DestructiveHint
		if a.ReadOnlyHint == destructive {
			t.Errorf("%s: readOnlyHint %v and destructiveHint %v, want exactly one", tool.Name, a.ReadOnlyHint, destructive)
		}
	}
}

// Brief program-entries-over-mcp item A: agents read the first words first.
func TestCatalogWriteToolsSayImageEntriesOnly(t *testing.T) {
	desc := listToolDescriptions(t)
	for _, name := range []string{"create_catalog_entry", "update_catalog_entry", "delete_catalog_entry"} {
		d, ok := desc[name]
		if !ok {
			t.Fatalf("%s not registered", name)
		}
		if !strings.HasPrefix(d, "Image entries only. ") {
			t.Errorf("%s description starts %q", name, d[:min(len(d), 40)])
		}
		if !strings.Contains(d, "in the console") {
			t.Errorf("%s description does not send program entries to the console", name)
		}
	}
}

// Brief item E: a program confirm can answer before the host reports ports.
func TestConfirmDescriptionSaysProgramPortsComeLater(t *testing.T) {
	d := listToolDescriptions(t)["confirm"]
	if !strings.Contains(d, "ports and started_at can still be empty") || !strings.Contains(d, "entry_status") {
		t.Errorf("confirm description lacks the ports note: %q", d)
	}
}

// Organizations spec §4.4: the read tools say how orgs fit, and no tool
// but create_org writes orgs, members, join tokens or host access.
func TestOrgToolDescriptions(t *testing.T) {
	desc := listToolDescriptions(t)
	for name, phrases := range map[string][]string{
		"list_orgs":     {"organizations", "Read-only", "in the console"},
		"list_projects": {"organization", "org_id", "via", "protected", "request_unlock"},
		"list_hosts":    {"exactly one of project_id or org_id", "access_level", "owners and admins only", "removed (archived) hosts are not listed", "request_removal"},
	} {
		d, ok := desc[name]
		if !ok {
			t.Fatalf("%s not registered", name)
		}
		for _, phrase := range phrases {
			if !strings.Contains(d, phrase) {
				t.Errorf("%s description lacks %q: %q", name, phrase, d)
			}
		}
	}
	for name := range desc {
		for _, word := range []string{"org", "member", "token", "access", "grant", "invite"} {
			// image_access reads registry access for an image, and
			// request_sql_access asks to read a database: not org or host access.
			if strings.Contains(name, word) && name != "list_orgs" && name != "create_org" && name != "image_access" && name != "request_sql_access" {
				t.Errorf("tool %s looks like an org, membership, token or access tool", name)
			}
		}
	}
}

// Spec agent-usability-1 F1: each request tool's result has the link alone
// on its first line, and each description names the several-links habit.
func TestRequestToolsLinkFirst(t *testing.T) {
	desc := listToolDescriptions(t)
	for _, name := range []string{"request_env_value", "request_file", "connect_registry"} {
		if !strings.Contains(desc[name], severalLinks) || !strings.Contains(desc[name], "alone on its first line") {
			t.Errorf("%s description lacks the several-links habit: %q", name, desc[name])
		}
	}
	for _, c := range []struct {
		tool  string
		args  map[string]any
		reply func(*http.Request) (int, string)
		url   string
	}{
		{"request_env_value", vrArgs, createdReply, vrURL},
		{"request_file", frArgs, fileCreatedReply, frURL},
		{"connect_registry", crArgs, crReply("pending"), crURL},
	} {
		cs, _ := vrSession(t, nil, c.reply)
		res, text, _ := callVR(t, cs, c.tool, c.args)
		if res.IsError {
			t.Fatalf("%s error %s", c.tool, text)
		}
		first, rest, _ := strings.Cut(text, "\n")
		if first != c.url || strings.Contains(rest, c.url) {
			t.Errorf("%s text does not lead with the link alone: %q", c.tool, text)
		}
	}
}

// api-v1 v1.41 item 5: list_problems names its scope, kinds and fixes (deploy_history since v1.47).
func TestListProblemsDescription(t *testing.T) {
	d := listToolDescriptions(t)["list_problems"]
	for _, phrase := range []string{"exactly one of project_id or org_id", "host_offline", "registry_login", "deploy", "needs_action", "connect_registry", "deploy_history", "Does not contact", "metrics_retention", "for metrics retention"} {
		if !strings.Contains(d, phrase) {
			t.Errorf("list_problems description lacks %q: %q", phrase, d)
		}
	}
}

// spec-deploy-stuck §2.4: a confirm past its wait names the end time and
// points at deploy_history, not entry_status or deploy_entry (DD ez2c).
func TestConfirmDescriptionNamesDeployHistory(t *testing.T) {
	d := listToolDescriptions(t)["confirm"]
	if !strings.Contains(d, "ends by at the latest") || !strings.Contains(d, "call deploy_history for that entry and host") || !strings.Contains(d, "not an error") ||
		strings.Contains(d, "deploy_entry for that host") || strings.Contains(d, "check entry_status for the outcome") {
		t.Errorf("confirm description: %q", d)
	}
}

// TestImageSpecSchemaBounds: restart, user and the timings carry the API's
// rules (DD 5jel), so an agent does not guess them.
func TestImageSpecSchemaBounds(t *testing.T) {
	var schema struct {
		Properties struct {
			Spec struct {
				Properties map[string]map[string]any `json:"properties"`
			} `json:"spec"`
		} `json:"properties"`
	}
	if err := json.Unmarshal([]byte(catalogWriteSchema), &schema); err != nil {
		t.Fatal(err)
	}
	p := schema.Properties.Spec.Properties
	if fmt.Sprint(p["restart"]["enum"]) != "[no on-failure unless-stopped]" {
		t.Errorf("restart enum %v", p["restart"]["enum"])
	}
	for field, bounds := range map[string][2]float64{"healthy_after_sec": {0, 600}, "memory_mb": {16, 65536}, "timeout_sec": {0, 3600}} {
		if p[field]["minimum"] != bounds[0] || p[field]["maximum"] != bounds[1] {
			t.Errorf("%s bounds %v %v", field, p[field]["minimum"], p[field]["maximum"])
		}
	}
	for _, field := range []string{"restart", "user", "healthy_after_sec", "memory_mb", "timeout_sec"} {
		if d, _ := p[field]["description"].(string); d == "" {
			t.Errorf("%s has no description", field)
		}
	}
}
