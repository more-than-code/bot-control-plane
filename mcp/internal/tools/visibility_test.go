package tools

import (
	"encoding/json"
	"strings"
	"testing"
)

// The answers the API gives a caller whom only a project's visibility lets in
// (api-v1 v1.126) leave settings out; the tools must not show them as empty.
func TestLimitedAnswers(t *testing.T) {
	const entry = `{"id":"e","name":"web","kind":"image","image":"ghcr.io/a/web:1","my_actions":["status","logs"],"last_deployed_at":null,"limited":true}`
	list, err := projectCatalog(json.RawMessage(`{"items":[` + entry + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	one, summary, err := projectFullCatalogEntry(json.RawMessage(entry))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(summary, "web (reading only") {
		t.Errorf("summary %q", summary)
	}
	for _, body := range []string{string(list), string(one)} {
		for _, want := range []string{`"limited":true`, `"image":"ghcr.io/a/web:1"`, `"my_actions":["status","logs"]`} {
			if !strings.Contains(body, want) {
				t.Errorf("no %s in %s", want, body)
			}
		}
		for _, key := range []string{"env_keys", "health_policy", "command_display", "spec", "ports"} {
			if strings.Contains(body, `"`+key+`"`) {
				t.Errorf("%s shown in %s", key, body)
			}
		}
	}
	const service = `{"items":[{"catalog_entry":"web","host_name":"pi","health":{"status":"up"},"gone_at":null,"limited":true}],"total":1}`
	if got := summarizeServices(json.RawMessage(service), true); !strings.Contains(got, "web") {
		t.Errorf("services %q", got)
	}
	if got := summarizeRoutes("1 routes", []routeRow{{Entry: "web", Hostname: "a.example.com", PathPrefix: "/"}}); got != "1 routes: https://a.example.com/ → web" {
		t.Errorf("routes %q", got)
	}
}

func TestAccountAndVisibilitySummaries(t *testing.T) {
	const me = `{"orgs":[{"id":"1","name":"Jo","role":"owner","personal":true},{"id":"2","name":"Acme","role":"member","personal":false}],
		"projects":[{"name":"site","role":"viewer","org_id":"2","via":"visibility","visibility":"org_view"},{"name":"mine","role":"owner","org_id":"1","via":"member","visibility":"private"}]}`
	if got := summarizeOrgs(json.RawMessage(me)); got != "2 orgs: Jo (own account), Acme (member)" {
		t.Errorf("orgs %q", got)
	}
	if got := summarizeProjects(json.RawMessage(me)); got != "2 projects: site (viewer, reading only) in Acme, mine (owner) in Jo" {
		t.Errorf("projects %q", got)
	}
}
