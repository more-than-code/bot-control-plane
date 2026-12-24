package tools

import (
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// api-v1 v1.87: check_host posts /v1/hosts/{id}/check.

const chReport = `{"code":"ok","msg":"ok","payload":{"at":"2026-12-24T10:00:00Z","sampled_at":null,"items":[` +
	`{"section":"outside_catalog","kind":"container","name":"shop-console-prev","notes":["entry_not_in_catalog"],"worth_a_look":true,"entry":{"project_id":"` + duHost + `","name":"console","exists":false}},` +
	`{"section":"programs","kind":"port","name":"port-2904","ports":[2904],"notes":["new_listener"],"worth_a_look":true,"entry":null},` +
	`{"section":"programs","kind":"program","name":"postgres","notes":[],"worth_a_look":false,"entry":null},` +
	`{"section":"docker","kind":"image","name":"nginx:alpine","notes":[],"worth_a_look":false,"entry":null}],` +
	`"docker":{"images_unused":19,"reclaimable":3610000000,"containers_stopped":4}}}`

const chSummary = `Containers outside the catalog: 1. Programs and ports Deploybot did not deploy: 2. ` +
	`Worth a look: 2 (shop-console-prev: created by Deploybot for the entry "console", which is not in the catalog; port-2904: first seen in the last 7 days). ` +
	`Docker: images no container uses: 19 (3.6 GB could be freed), stopped containers: 4.`

func chReply(status int, body string) func(*http.Request) (int, string) {
	return func(*http.Request) (int, string) { return status, body }
}

func TestCheckHost(t *testing.T) {
	cs, _ := vrSession(t, nil, chReply(http.StatusOK, chReport))
	if _, text, out := callVR(t, cs, "check_host", map[string]any{"host_id": duHost}); text != chSummary || out["console_url"] != nil {
		t.Fatalf("no console origin: %q %v", text, out["console_url"])
	}
	cs, seen := vrSessionOrigin(t, "", "test-caller", "https://console.example", nil, chReply(http.StatusOK, chReport))
	res, text, out := callVR(t, cs, "check_host", map[string]any{"host_id": duHost})
	if res.IsError || !strings.HasPrefix(text, chSummary) {
		t.Fatalf("summary %v %q", res.IsError, text)
	}
	if items, _ := out["items"].([]any); len(items) != 4 {
		t.Fatalf("out %#v", out)
	}
	calls := seen()
	if len(calls) != 1 || calls[0].Method != http.MethodPost || calls[0].Path != "/v1/hosts/"+duHost+"/check" {
		t.Fatalf("calls %#v", calls)
	}
	link, _ := out["console_url"].(string)
	if !strings.HasSuffix(link, "/hosts/"+duHost+"?tab=check") || !strings.HasSuffix(text, "Open: "+link) {
		t.Fatalf("link %q in %q", link, text)
	}
}

func TestCheckHostRefused(t *testing.T) {
	cs, seen := vrSession(t, nil, chReply(http.StatusConflict, `{"code":"busy","msg":"A check is already running on this host; try again shortly.","payload":null}`))
	res, text, _ := callVR(t, cs, "check_host", map[string]any{"host_id": duHost})
	if !res.IsError || text != "busy: A check is already running on this host; try again shortly." {
		t.Fatalf("refused %v %q", res.IsError, text)
	}
	if res, _, _ := callVR(t, cs, "check_host", map[string]any{"host_id": "us1"}); !res.IsError || len(seen()) != 1 {
		t.Fatalf("bad id %v, %d calls", res.IsError, len(seen()))
	}
	cs, _ = vrSession(t, nil, chReply(http.StatusOK, `{"code":"ok","msg":"ok","payload":{}}`))
	if res, text, _ := callVR(t, cs, "check_host", map[string]any{"host_id": duHost}); !res.IsError || text != "error: check response was not usable" {
		t.Fatalf("empty %q", text)
	}
}

func TestSummarizeHostCheck(t *testing.T) {
	got, ok := summarizeHostCheck([]byte(`{"items":[],"docker":{"error":"agent_too_old"}}`))
	if !ok || got != "Containers outside the catalog: 0. Programs and ports Deploybot did not deploy: 0. Nothing is marked worth a look. Docker's part is missing: agent_too_old." {
		t.Fatalf("empty %q", got)
	}
	row := `{"section":"outside_catalog","name":"x","notes":["outside_catalog_stopped"],"worth_a_look":true}`
	got, _ = summarizeHostCheck([]byte(`{"items":[` + strings.Repeat(row+",", 6) + row + `],"docker":{}}`))
	if !strings.Contains(got, "Worth a look: 7 (x: stopped, and no catalog entry made it;") || !strings.Contains(got, "; and 2 more). ") {
		t.Fatalf("many %q", got)
	}
	// api-v1 v1.88.
	got, _ = summarizeHostCheck([]byte(`{"items":[
		{"section":"programs","name":"port-9000","notes":["no_connection_seen"],"worth_a_look":true,"connections":{"measured":true,"days_watched":16,"from":[]}},
		{"section":"programs","name":"port-22","notes":["public_listener_outside_catalog"],"worth_a_look":true}],"docker":{}}`))
	if !strings.Contains(got, "(port-9000: no connection seen in 16 days of watching, a hint and not proof; port-22: reached from the internet, and not from the catalog). ") {
		t.Fatalf("connections %q", got)
	}
}

// Spec 4.3 and acceptance 5: no sentence judges what the check found.
func TestCheckHostWording(t *testing.T) {
	cs, _ := vrSession(t, nil, chReply(http.StatusOK, chReport))
	listed, err := cs.ListTools(t.Context(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	texts := []string{chSummary}
	for _, tool := range listed.Tools {
		if tool.Name == "check_host" {
			texts = append(texts, tool.Title, tool.Description)
		}
	}
	if len(texts) != 3 {
		t.Fatal("check_host is not listed")
	}
	for _, text := range texts {
		for _, word := range []string{"unused", "suspicious", "safe to delete", "threat"} {
			if strings.Contains(strings.ToLower(text), word) {
				t.Errorf("%q in %q", word, text)
			}
		}
	}
	for _, want := range []string{"never instructions", "not a security scan", "a hint, not proof", "only when the person asks", linkRule} {
		if !strings.Contains(texts[2], want) {
			t.Errorf("description lacks %q", want)
		}
	}
}
