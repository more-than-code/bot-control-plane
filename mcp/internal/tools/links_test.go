package tools

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

const (
	lnProject = "11111111-1111-4111-8111-111111111111"
	lnHost    = "22222222-2222-4222-8222-222222222222"
	lnOrg     = "33333333-3333-4333-8333-333333333333"
)

func linkClient(t *testing.T, origin string) *apiclient.Client {
	t.Helper()
	c, err := apiclient.New("https://api.example", false)
	if err != nil {
		t.Fatal(err)
	}
	c.SetConsoleOrigin(origin)
	return c
}

func TestFixURL(t *testing.T) {
	api := linkClient(t, "https://console.example/")
	for _, tc := range []struct {
		fix  map[string]any
		want string
	}{
		{map[string]any{"action": "connect_github", "registry": "ghcr.io"}, "https://console.example/projects/" + lnProject + "?tab=settings#registries"},
		{map[string]any{"action": "add_registry_login", "registry": "quay.io"}, "https://console.example/projects/" + lnProject + "?tab=settings#registries"},
		{map[string]any{"action": "create_env_set", "set": "web"}, "https://console.example/projects/" + lnProject + "?tab=settings#env-sets"},
		{map[string]any{"action": "fill_value", "set": "@web", "key": "K"}, "https://console.example/projects/" + lnProject + "?tab=catalog&catalog.q=web&catalog.key=K"},
		{map[string]any{"action": "add_file", "name": "tls.pem"}, "https://console.example/projects/" + lnProject + "?tab=settings#files"},
		{map[string]any{"action": "verify_domain", "org_id": lnOrg}, "https://console.example/orgs/" + lnOrg + "?tab=settings#domains"},
		{map[string]any{"action": "verify_domain", "org_id": "not-a-uuid"}, ""},
		// One approval link of propose_setup does these, never a page to look through.
		{map[string]any{"action": "grant_deploy_access", "host_id": lnHost}, ""},
		{map[string]any{"action": "allow_project", "host_id": lnHost, "project": "skill-forge"}, ""},
		{map[string]any{"action": "turn_on_edge", "host_id": lnHost}, ""},
		{map[string]any{"action": "none"}, ""},
	} {
		if got := fixURL(api, tc.fix, lnProject); got != tc.want {
			t.Errorf("%v: %q, want %q", tc.fix, got, tc.want)
		}
	}
	// No origin, no links.
	if got := fixURL(linkClient(t, ""), map[string]any{"action": "add_registry_login"}, lnProject); got != "" {
		t.Fatalf("%q", got)
	}
	if got := fixURL(nil, map[string]any{"action": "add_registry_login"}, lnProject); got != "" {
		t.Fatalf("%q", got)
	}
}

// readRows is check_readiness's answer for these checks, with the org lnOrg.
func readRows(t *testing.T, api *apiclient.Client, rows ...any) ([]readyRow, string) {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"ready": false, "checks": rows})
	raw, text, err := projectReadinessLinks(api, payload, lnProject, "site", func() string { return lnOrg })
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Checks []readyRow `json:"checks"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	return body.Checks, text
}

func missingRow(check, action, host string, more map[string]any) map[string]any {
	fix := map[string]any{"action": action, "host_id": host}
	for k, v := range more {
		fix[k] = v
	}
	return map[string]any{"check": check, "status": "missing", "message": "missing", "fix": fix}
}

// check_readiness puts console_url on a person's fix and names it in Next.
func TestReadinessConsoleURL(t *testing.T) {
	rows, _ := readRows(t, linkClient(t, "https://console.example"),
		missingRow("registry", "add_registry_login", "", map[string]any{"registry": "quay.io"}),
		map[string]any{"check": "env_sets", "status": "ok", "message": "fine", "fix": map[string]any{"action": "add_registry_login"}})
	want := "https://console.example/projects/" + lnProject + "?tab=settings#registries"
	if rows[0].Fix["console_url"] != want || !strings.HasSuffix(rows[0].Next, want) {
		t.Fatalf("%+v", rows[0])
	}
	if _, ok := rows[1].Fix["console_url"]; ok {
		t.Fatal("an ok check got a link")
	}
}

// DD xh4e: one propose_setup call per host holds every step its approval link
// covers, and none of these fixes carries a link to a page of the console.
func TestReadinessOneSetupCallPerHost(t *testing.T) {
	api := linkClient(t, "https://console.example")
	access := missingRow("host_access", "grant_deploy_access", lnHost, nil)
	image := missingRow("host_policy", "host_policy_snippet", lnHost, map[string]any{"image_pattern": "docker.io/library/python", "managed": true})
	project := missingRow("host_projects", "allow_project", lnHost, map[string]any{"project": "skill-forge", "managed": true})
	edge := missingRow("routes", "turn_on_edge", lnHost, nil)
	domain := missingRow("routes", "assign_domain", "", map[string]any{"org_id": lnOrg, "domain_id": lnHost, "pattern": "app"})
	args := "call propose_setup with org_id " + lnOrg + ", project_id " + lnProject + ", host_id " + lnHost + ", access deploy, images docker.io/library/python, allow_project true"

	rows, text := readRows(t, api, access, image, project, edge, domain)
	for _, row := range rows {
		if !strings.HasPrefix(row.Next, args+", edge_on true, domain_id "+lnHost+" and domain_pattern app, and post its link") || !strings.HasSuffix(row.Next, "Then run check_readiness again.") {
			t.Errorf("%s: %s", row.Check, row.Next)
		}
		if strings.Contains(row.Next, "runner.toml") {
			t.Errorf("a managed host got its root's step: %s", row.Next)
		}
	}
	if strings.Contains(text, "console.example") || strings.Contains(text, "Policy tab") {
		t.Errorf("a link to the console: %s", text)
	}

	// A check that is fine asks for nothing.
	project["status"] = "ok"
	rows, _ = readRows(t, api, access, image, project)
	if !strings.Contains(rows[0].Next, ", access deploy and images docker.io/library/python, and post") || rows[2].Next != "" {
		t.Errorf("%+v", rows)
	}

	// Another host is another call, and a domain then has its own.
	other := missingRow("host_policy", "host_policy_snippet", lnOrg, map[string]any{"image_pattern": "docker.io/library/python", "managed": true})
	rows, _ = readRows(t, api, access, other, domain)
	if strings.Contains(rows[0].Next, "images") || !strings.Contains(rows[1].Next, "host_id "+lnOrg+" and images") || strings.Contains(rows[2].Next, "host_id") {
		t.Errorf("%+v", rows)
	}
}

// Only the host's root changes the policy of a host without console_policy;
// the other steps still go into the call. An API before v1.77 doesn't say.
func TestReadinessRootHosts(t *testing.T) {
	image := map[string]any{"image_pattern": "docker.io/library/python", "managed": false}
	rows, _ := readRows(t, nil, missingRow("host_access", "grant_deploy_access", lnHost, nil), missingRow("host_policy", "host_policy_snippet", lnHost, image),
		missingRow("routes", "allow_edge", lnHost, map[string]any{"managed": false}))
	if !strings.Contains(rows[0].Next, "access deploy and edge_on true") || strings.Contains(rows[0].Next, "images") {
		t.Errorf("access %s", rows[0].Next)
	}
	if strings.Contains(rows[1].Next, "propose_setup") || !strings.Contains(rows[1].Next, "call host_policy_snippet with project_id "+lnProject+", entry site and host_id "+lnHost) {
		t.Errorf("image %s", rows[1].Next)
	}
	if !strings.Contains(rows[2].Next, "edge = true") || !strings.Contains(rows[2].Next, "edge_on true") {
		t.Errorf("edge %s", rows[2].Next)
	}
	delete(image, "managed")
	rows, _ = readRows(t, nil, missingRow("host_policy", "host_policy_snippet", lnHost, image))
	if !strings.Contains(rows[0].Next, "images docker.io/library/python") || !strings.Contains(rows[0].Next, "needs_root, call host_policy_snippet") {
		t.Errorf("not said %s", rows[0].Next)
	}
}

// api-v1 v1.72: allow_project keeps only a valid host and slug.
func TestReadinessAllowProject(t *testing.T) {
	if got := projectFix(map[string]any{"action": "allow_project", "host_id": lnHost, "project": "Bad Slug"}); got["action"] != "none" {
		t.Fatalf("bad slug kept %v", got)
	}
	if got := projectFix(map[string]any{"action": "allow_project", "project": "proj"}); got["action"] != "none" {
		t.Fatalf("no host kept %v", got)
	}
	if got := projectFix(map[string]any{"action": "allow_project", "host_id": lnHost, "project": "proj", "extra": "x"}); got["project"] != "proj" || got["extra"] != nil {
		t.Fatalf("%v", got)
	}
}

func TestHostAndProblemLinks(t *testing.T) {
	api := linkClient(t, "https://console.example")
	hosts := json.RawMessage(`{"items":[{"id":"` + lnHost + `","name":"bot-ops-vm"},{"id":"bad","name":"x"}]}`)
	if got := hostLinks(api, hosts); got != "\nHost pages: bot-ops-vm https://console.example/hosts/"+lnHost {
		t.Fatalf("%q", got)
	}
	if hostLinks(linkClient(t, ""), hosts) != "" {
		t.Fatal("links with no origin")
	}
	probs := json.RawMessage(`{"items":[{"title":"pi4 offline","href":"/hosts/` + lnHost + `"},{"title":"x","href":"//evil.example/"},{"title":"old","href":"/a","resolved_at":"2026-11-23T00:00:00Z"}]}`)
	if got := problemLinks(api, probs); got != "\nOpen in the console: pi4 offline: https://console.example/hosts/"+lnHost {
		t.Fatalf("%q", got)
	}
}

// A person's console step names the page to send; a tool step gets none.
func TestNextStepPersonLinks(t *testing.T) {
	login := map[string]any{"action": "add_registry_login", "registry": "registry.example.com"}
	if !personStep(login) {
		t.Fatal("a registry login is the person's")
	}
	if s := nextStep(login, lnProject, "web", "https://c.example/x"); !strings.Contains(s, "send the person this link") || !strings.HasSuffix(s, "https://c.example/x") {
		t.Fatalf("%s", s)
	}
	if s := nextStep(login, lnProject, "web", ""); !strings.Contains(s, "in the console (project Settings, Registries)") {
		t.Fatalf("%s", s)
	}
	for _, fix := range []map[string]any{
		{"action": "create_env_set", "set": "app"},
		{"action": "connect_github"},
		{"action": "fill_value", "set": "app", "key": "TOKEN"},
	} {
		if personStep(fix) {
			t.Fatalf("%v is a tool step", fix)
		}
	}
}

func TestPlaceholderStep(t *testing.T) {
	if s := placeholderStep("env TOKEN in set app has no value yet; set it in the console"); !strings.Contains(s, "set app and key TOKEN") {
		t.Fatalf("%s", s)
	}
	if s := placeholderStep("env TOKEN in set @web has no value yet; set it in the console"); !strings.Contains(s, "entry web and key TOKEN") {
		t.Fatalf("%s", s)
	}
	if placeholderStep("something else") != "" {
		t.Fatal("other text got a step")
	}
}

// list_env_sets: a secret key with a value links to its console button,
// Reveal once while pending, else Regenerate for a generated value only
// (v1.56); a private key links to its entry; plain keys, placeholders and
// hand-entered secrets get none (api-v1 v1.54).
func TestEnvKeyLinks(t *testing.T) {
	sets := []envSetView{
		{Name: "mos-dev-secrets", Keys: []envSetKeyView{
			{Key: "MOS_SEED_PASSWORD", IsSecret: true, Generated: true},
			{Key: "NEW_TOKEN", IsSecret: true, RevealPending: true, Generated: true},
			{Key: "HOST", IsSecret: false},
			{Key: "LATER", IsSecret: true, NeedsValue: true},
			{Key: "ANTHROPIC_API_KEY", IsSecret: true},
		}},
		{Name: "@web", Entry: "web", Keys: []envSetKeyView{{Key: "KEY", IsSecret: true}}},
	}
	withEnvLinks(linkClient(t, "https://console.example"), lnProject, sets)
	base := "https://console.example/projects/" + lnProject + "?"
	keys := sets[0].Keys
	if keys[0].ConsoleURL != base+"env.do=regenerate&env.key=MOS_SEED_PASSWORD&env.set=mos-dev-secrets&tab=settings#env-sets" {
		t.Fatalf("regenerate %q", keys[0].ConsoleURL)
	}
	if keys[1].ConsoleURL != base+"env.do=reveal&env.key=NEW_TOKEN&env.set=mos-dev-secrets&tab=settings#env-sets" {
		t.Fatalf("reveal %q", keys[1].ConsoleURL)
	}
	if keys[2].ConsoleURL != "" || keys[3].ConsoleURL != "" || keys[4].ConsoleURL != "" {
		t.Fatalf("plain, placeholder or hand-entered secret got a link: %+v", keys)
	}
	// api-v1 v1.81: reveal_url on every secret key with a value, hand-entered too.
	reveal := func(key string) string {
		return base + "env.do=reveal&env.key=" + key + "&env.set=mos-dev-secrets&tab=settings#env-sets"
	}
	if keys[0].RevealURL != reveal("MOS_SEED_PASSWORD") || keys[1].RevealURL != reveal("NEW_TOKEN") || keys[4].RevealURL != reveal("ANTHROPIC_API_KEY") {
		t.Fatalf("reveal_url %+v", keys)
	}
	if keys[2].RevealURL != "" || keys[3].RevealURL != "" {
		t.Fatalf("plain key or placeholder got reveal_url: %+v", keys)
	}
	if sets[1].Keys[0].RevealURL != base+"tab=catalog&catalog.q=web&catalog.key=KEY" {
		t.Fatalf("private reveal_url %q", sets[1].Keys[0].RevealURL)
	}
	if sets[1].Keys[0].ConsoleURL != base+"tab=catalog&catalog.q=web&catalog.key=KEY" {
		t.Fatalf("private %q", sets[1].Keys[0].ConsoleURL)
	}
	text := summarizeEnvSets(sets)
	if !strings.Contains(text, "1 generated value has not been shown yet") {
		t.Fatalf("%s", text)
	}
	// No origin, no links, and console_url is left out of the JSON.
	plain := []envSetView{{Name: "s", Keys: []envSetKeyView{{Key: "K", IsSecret: true}}}}
	withEnvLinks(linkClient(t, ""), lnProject, plain)
	out, _ := json.Marshal(plain)
	if strings.Contains(string(out), "console_url") || strings.Contains(string(out), "reveal_url") {
		t.Fatalf("%s", out)
	}
}
