package tools

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

func TestSummarizeProblems(t *testing.T) {
	payload, _ := json.Marshal(map[string]any{"items": []any{
		map[string]any{"kind": "host_offline", "level": "needs_action", "title": "pi2-2 is offline", "opened_at": "2026-11-21T08:00:00Z", "resolved_at": nil},
		map[string]any{"kind": "deploy", "level": "heads_up", "title": "web deploy rolled back on pi1\u0007", "opened_at": "2026-11-21T09:30:00Z", "resolved_at": nil},
		map[string]any{"kind": "deploy", "level": "heads_up", "title": "old", "opened_at": "2026-11-20T09:30:00Z", "resolved_at": "2026-11-20T10:00:00Z"},
	}})
	text := summarizeProblems(payload)
	for _, want := range []string{
		"2 open problems: pi2-2 is offline since 2026-11-21 08:00 UTC (needs_action) — check the machine and its bot-agent service",
		"web deploy rolled back on pi1� since 2026-11-21 09:30 UTC (heads_up) — read deploy_history for the reason",
		"1 resolved.",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("summary %q lacks %q", text, want)
		}
	}
	empty, _ := json.Marshal(map[string]any{"items": []any{}})
	if got := summarizeProblems(empty); got != "No open problems." {
		t.Fatalf("empty %q", got)
	}
}

// api-v1 v1.44: a host_file problem names the console tab; no file content goes over MCP.
func TestSummarizeHostFileProblem(t *testing.T) {
	payload, _ := json.Marshal(map[string]any{"items": []any{
		map[string]any{"kind": "host_file", "level": "needs_action", "title": "dd-policy on pi1 could not be restored", "opened_at": "2026-11-22T08:00:00Z", "resolved_at": nil},
	}})
	if text := summarizeProblems(payload); !strings.Contains(text, "dd-policy on pi1 could not be restored since 2026-11-22 08:00 UTC (needs_action) — only an organization owner or admin can fix it, on the host's Config files tab") {
		t.Fatalf("summary %q", text)
	}
}

// api-v1 v1.58: a metrics_retention problem points at the database host.
func TestSummarizeMetricsRetentionProblem(t *testing.T) {
	payload, _ := json.Marshal(map[string]any{"items": []any{
		map[string]any{"kind": "metrics_retention", "level": "heads_up", "title": "Metrics retention isn't running on this server", "opened_at": "2026-11-24T05:00:00Z", "resolved_at": nil},
	}})
	if text := summarizeProblems(payload); !strings.Contains(text, "Metrics retention isn't running on this server since 2026-11-24 05:00 UTC (heads_up) — the database host's TimescaleDB retention jobs fail or do not run") {
		t.Fatalf("summary %q", text)
	}
}

// TestProblemConsoleURL: each problem carries console_url built from its
// href on the console origin (DD 9h8s); with no origin, none.
func TestProblemConsoleURL(t *testing.T) {
	payload := json.RawMessage(`{"items":[{"kind":"deploy","href":"/projects/p?tab=catalog"},{"kind":"deploy","href":"//evil.example/x"}]}`)
	api, err := apiclient.New("http://127.0.0.1:1", false)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(withProblemLinks(api, payload)); strings.Contains(got, "console_url") {
		t.Fatalf("no origin, got %s", got)
	}
	api.SetConsoleOrigin("https://console.example")
	var out struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(withProblemLinks(api, payload), &out); err != nil {
		t.Fatal(err)
	}
	if out.Items[0]["console_url"] != "https://console.example/projects/p?tab=catalog" || out.Items[0]["href"] != "/projects/p?tab=catalog" {
		t.Fatalf("item 0 %v", out.Items[0])
	}
	if _, ok := out.Items[1]["console_url"]; ok {
		t.Fatalf("item 1 %v", out.Items[1])
	}
}
