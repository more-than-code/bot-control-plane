package tools

import (
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestPlanKeptHint: a host refusal at confirm that kept the plan names
// check_readiness (DD h22e); other errors are left as they are.
func TestPlanKeptHint(t *testing.T) {
	kept := toolError("unsupported_agent", "the host's bot-agent is too old. Nothing ran on the host, so this plan is kept: after fixing the cause outside the entry, confirm it again with the same confirmation_id and idempotency_key until 12:05 UTC")
	got := withPlanKeptHint(kept).Content[0].(*mcp.TextContent).Text
	if !strings.HasSuffix(got, "\n"+readinessHint) {
		t.Fatalf("kept plan text %q", got)
	}
	other := toolError("conflict", "idempotency_key does not match")
	if got := withPlanKeptHint(other).Content[0].(*mcp.TextContent).Text; strings.Contains(got, "check_readiness") {
		t.Fatalf("other error got the hint: %q", got)
	}
}

// TestReadinessRowsWithoutFixGetNextStep: a missing network or host_images
// row with fix none still says what to do (DD h22e).
func TestReadinessRowsWithoutFixGetNextStep(t *testing.T) {
	const project = "11111111-1111-4111-8111-111111111111"
	payload := []byte(`{"ready":false,"checks":[
		{"check":"host_images","status":"missing","message":"this host does not run containers","fix":{"action":"none"}},
		{"check":"networks","status":"missing","message":"shared network dd is not open to this project; the host's root opens it in runner.toml","fix":{"action":"none"}}
	]}`)
	_, summary, err := projectReadiness(payload, project, "web")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"install.sh install --runner", "call shared_network_snippet with project_id " + project} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary lacks %q: %s", want, summary)
		}
	}
	hostNet := []byte(`{"ready":false,"checks":[{"check":"networks","status":"missing","message":"this host does not allow host networking (runner.toml host_network_projects)","fix":{"action":"none"}}]}`)
	_, summary, err = projectReadiness(hostNet, project, "web")
	if err != nil || !strings.Contains(summary, "host_network_projects in /etc/bot-agent/runner.toml") || strings.Contains(summary, "shared_network_snippet") {
		t.Fatalf("host network: %v %s", err, summary)
	}
}

// TestPresentTextCopyIsCompact: the JSON text copy carries no indentation
// (DD qlu1).
func TestPresentTextCopyIsCompact(t *testing.T) {
	res := present([]byte("{\n  \"id\": \"a\",\n  \"items\": [1, 2]\n}"), "summary")
	if len(res.Content) != 2 || res.Content[1].(*mcp.TextContent).Text != `{"id":"a","items":[1,2]}` {
		t.Fatalf("text copy %#v", res.Content)
	}
}

// TestReadinessPrivatePorts is api-v1 v1.83: each private port refusal gets
// the step that fixes it, and a host_policy row of another kind none of them.
func TestReadinessPrivatePorts(t *testing.T) {
	for message, want := range map[string]string{
		"this host's agent does not support private ports; upgrade bot-agent":                                "upgrade bot-agent on this host",
		"this host does not allow private ports; its root adds private_interface to runner.toml":             "call host_policy_snippet with private_interface",
		"this host's private interface tailscale0 has no address; check the private network on the host":     "bring the private network up on the host",
		"the host's runner.toml does not enable images; an org admin turns them on on the host's Policy tab": "",
	} {
		got := checkStep("host_policy", message, "p")
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%s: %q", message, got)
		}
	}
}

// TestReadinessAgentGateAndManaged is api-v1 v1.77 (DD mkds, h22e part 3):
// the upgrade_agent fix names the tool, and a host fix's managed flag picks
// the one step that works on that host.
func TestReadinessAgentGateAndManaged(t *testing.T) {
	const project = "11111111-1111-4111-8111-111111111111"
	const host = "22222222-2222-4222-8222-222222222222"
	payload := []byte(`{"ready":false,"checks":[
		{"check":"host_images","status":"missing","message":"this host's agent must be upgraded to use on_unhealthy with the image's own health check","fix":{"action":"upgrade_agent","host_id":"` + host + `"}},
		{"check":"host_policy","status":"missing","message":"this host does not allow image ghcr.io/joe/app","fix":{"action":"host_policy_snippet","host_id":"` + host + `","image_pattern":"ghcr.io/joe/app","managed":false}},
		{"check":"host_projects","status":"missing","message":"this host does not allow project proj; the host's root changes it in /etc/bot-agent/runner.toml","fix":{"action":"allow_project","host_id":"` + host + `","project":"proj","managed":false}}
	]}`)
	out, summary, err := projectReadiness(payload, project, "web")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"call upgrade_agent with host_id " + host + ", then confirm",
		"call host_policy_snippet with project_id " + project + ", entry web and host_id " + host,
		"the host's root adds proj to projects in /etc/bot-agent/runner.toml",
	} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary lacks %q: %s", want, summary)
		}
	}
	// The rows carry the API's own unmanaged-host messages (api-v1 v1.77).
	if !strings.Contains(summary, "(this host does not allow project proj; the host's root changes it in /etc/bot-agent/runner.toml)") {
		t.Errorf("message not passed: %s", summary)
	}
	if strings.Contains(summary, "Policy tab") || strings.Contains(summary, "console_policy") {
		t.Errorf("unmanaged host got the Policy tab: %s", summary)
	}
	if !strings.Contains(string(out), `"managed":false`) || !strings.Contains(string(out), `"action":"upgrade_agent"`) {
		t.Errorf("projection %s", out)
	}

	managed := []byte(`{"ready":false,"checks":[
		{"check":"host_policy","status":"missing","message":"this host does not allow image ghcr.io/joe/app; an org admin allows it on the host's Policy tab","fix":{"action":"host_policy_snippet","host_id":"` + host + `","image_pattern":"ghcr.io/joe/app","managed":true}},
		{"check":"routes","status":"warn","message":"the edge is not allowed on pi4; an org admin turns it on on the host's Policy tab","fix":{"action":"allow_edge","host_id":"` + host + `","managed":true}}
	]}`)
	_, summary, err = projectReadiness(managed, project, "web")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(summary, "host_policy_snippet with") || strings.Contains(summary, "runner.toml") || !strings.Contains(summary, "allow the image on the host's Policy tab") {
		t.Errorf("managed host got the snippet: %s", summary)
	}

	// A fix without host_id cannot name the host to upgrade.
	if fix := projectFix(map[string]any{"action": "upgrade_agent"}); fix["action"] != "none" {
		t.Errorf("upgrade_agent without host_id %v", fix)
	}
}
