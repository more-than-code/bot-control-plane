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
