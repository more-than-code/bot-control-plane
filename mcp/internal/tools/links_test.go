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
		{map[string]any{"action": "grant_deploy_access", "host_id": lnHost}, "https://console.example/hosts/" + lnHost + "?tab=policy#access"},
		{map[string]any{"action": "host_policy_snippet", "host_id": lnHost, "image_pattern": "ghcr.io/kea-studio/marketing-os-prototype"},
			"https://console.example/hosts/" + lnHost + "?tab=policy&policy.add_image=ghcr.io%2Fkea-studio%2Fmarketing-os-prototype"},
		{map[string]any{"action": "allow_edge", "host_id": lnHost}, "https://console.example/hosts/" + lnHost + "?tab=policy&policy.edge=on"},
		{map[string]any{"action": "allow_project", "host_id": lnHost, "project": "skill-forge"}, "https://console.example/hosts/" + lnHost + "?tab=policy&policy.add_project=skill-forge"},
		{map[string]any{"action": "allow_project", "host_id": lnHost, "project": "Bad Slug"}, "https://console.example/hosts/" + lnHost + "?tab=policy"},
		{map[string]any{"action": "turn_on_edge", "host_id": lnHost}, "https://console.example/hosts/" + lnHost + "?tab=policy#edge"},
		{map[string]any{"action": "verify_domain", "org_id": lnOrg}, "https://console.example/orgs/" + lnOrg + "?tab=settings#domains"},
		{map[string]any{"action": "grant_deploy_access", "host_id": "not-a-uuid"}, ""},
		{map[string]any{"action": "none"}, ""},
	} {
		if got := fixURL(api, tc.fix, lnProject); got != tc.want {
			t.Errorf("%v: %q, want %q", tc.fix, got, tc.want)
		}
	}
	// No origin, no links.
	if got := fixURL(linkClient(t, ""), map[string]any{"action": "allow_edge", "host_id": lnHost}, lnProject); got != "" {
		t.Fatalf("%q", got)
	}
	if got := fixURL(nil, map[string]any{"action": "allow_edge", "host_id": lnHost}, lnProject); got != "" {
		t.Fatalf("%q", got)
	}
}

// check_readiness puts console_url on a person's fix and names it in Next.
func TestReadinessConsoleURL(t *testing.T) {
	payload, _ := json.Marshal(map[string]any{
		"ready": false,
		"checks": []any{
			map[string]any{"check": "host_policy", "status": "missing", "message": "this host does not allow image ghcr.io/kea/site",
				"fix": map[string]any{"action": "host_policy_snippet", "host_id": lnHost, "image_pattern": "ghcr.io/kea/site"}},
			map[string]any{"check": "routes", "status": "warn", "message": "the edge is not allowed on vm",
				"fix": map[string]any{"action": "allow_edge", "host_id": lnHost}},
			map[string]any{"check": "env_sets", "status": "ok", "message": "fine", "fix": map[string]any{"action": "none"}},
		},
	})
	out, text, err := projectReadinessLinks(linkClient(t, "https://console.example"), payload, lnProject, "site")
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Checks []struct {
			Fix  map[string]any `json:"fix"`
			Next string         `json:"next"`
		} `json:"checks"`
	}
	if err := json.Unmarshal(out, &body); err != nil {
		t.Fatal(err)
	}
	want := "https://console.example/hosts/" + lnHost + "?tab=policy&policy.add_image=ghcr.io%2Fkea%2Fsite"
	if body.Checks[0].Fix["console_url"] != want || !strings.Contains(body.Checks[0].Next, "this link, which opens the page for it, to allow the image on the host's Policy tab: "+want) {
		t.Fatalf("%+v", body.Checks[0])
	}
	if body.Checks[1].Fix["console_url"] != "https://console.example/hosts/"+lnHost+"?tab=policy&policy.edge=on" {
		t.Fatalf("%+v", body.Checks[1])
	}
	if _, ok := body.Checks[2].Fix["console_url"]; ok {
		t.Fatal("an ok check got a link")
	}
	if !strings.Contains(text, "Policy tab") {
		t.Fatalf("%s", text)
	}
}

// api-v1 v1.72: allow_project keeps only a valid host and slug; with the
// image also missing on that host, both links stage both changes.
func TestReadinessAllowProject(t *testing.T) {
	if got := projectFix(map[string]any{"action": "allow_project", "host_id": lnHost, "project": "Bad Slug"}); got["action"] != "none" {
		t.Fatalf("bad slug kept %v", got)
	}
	if got := projectFix(map[string]any{"action": "allow_project", "project": "proj"}); got["action"] != "none" {
		t.Fatalf("no host kept %v", got)
	}
	projectRow := map[string]any{"check": "host_projects", "status": "missing", "message": "this host does not allow project skill-forge; an org admin allows it on the host's Policy tab",
		"fix": map[string]any{"action": "allow_project", "host_id": lnHost, "project": "skill-forge", "extra": "x"}}
	imageRow := map[string]any{"check": "host_policy", "status": "missing", "message": "this host does not allow image docker.io/library/python",
		"fix": map[string]any{"action": "host_policy_snippet", "host_id": lnHost, "image_pattern": "docker.io/library/python"}}
	type out struct {
		Checks []struct {
			Message string         `json:"message"`
			Fix     map[string]any `json:"fix"`
			Next    string         `json:"next"`
		} `json:"checks"`
	}
	read := func(api *apiclient.Client, rows ...any) (out, string) {
		payload, _ := json.Marshal(map[string]any{"ready": false, "checks": rows})
		raw, text, err := projectReadinessLinks(api, payload, lnProject, "scram-verifier")
		if err != nil {
			t.Fatal(err)
		}
		var body out
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatal(err)
		}
		return body, text
	}
	api := linkClient(t, "https://console.example")
	alone := "https://console.example/hosts/" + lnHost + "?tab=policy&policy.add_project=skill-forge"
	body, text := read(api, projectRow)
	c := body.Checks[0]
	if c.Fix["console_url"] != alone || c.Fix["project"] != "skill-forge" || c.Fix["extra"] != nil || c.Message != projectRow["message"] ||
		!strings.Contains(c.Next, "allow project skill-forge on the host's Policy tab: "+alone) || !strings.Contains(c.Next, "run check_readiness again") ||
		!strings.Contains(text, "host_projects: missing") {
		t.Fatalf("%+v\n%s", c, text)
	}
	both := "https://console.example/hosts/" + lnHost + "?tab=policy&policy.add_image=docker.io%2Flibrary%2Fpython&policy.add_project=skill-forge"
	body, _ = read(api, projectRow, imageRow)
	if body.Checks[0].Fix["console_url"] != both || body.Checks[1].Fix["console_url"] != both {
		t.Fatalf("combined %+v", body.Checks)
	}
	// Another host's image is not staged with this host's project.
	other := map[string]any{"check": "host_policy", "status": "missing", "message": "m",
		"fix": map[string]any{"action": "host_policy_snippet", "host_id": lnOrg, "image_pattern": "docker.io/library/python"}}
	if body, _ = read(api, projectRow, other); body.Checks[0].Fix["console_url"] != alone {
		t.Fatalf("other host %+v", body.Checks[0])
	}
	// No console origin: the step names the place, no link.
	body, _ = read(linkClient(t, ""), projectRow, imageRow)
	if body.Checks[0].Fix["console_url"] != nil || !strings.Contains(body.Checks[0].Next, "in the console (the host's Policy tab)") {
		t.Fatalf("no origin %+v", body.Checks[0])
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
