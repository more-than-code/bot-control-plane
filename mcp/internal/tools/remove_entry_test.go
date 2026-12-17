package tools

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestRemoveEntryPlans is api-v1 v1.79 part 1 (DD f76v): remove_entry only
// reserves a confirmation on the existing catalog remove route.
func TestRemoveEntryPlans(t *testing.T) {
	const host = "22222222-2222-4222-8222-222222222222"
	cs, seen := vrSession(t, nil, func(r *http.Request) (int, string) {
		return http.StatusAccepted, `{"code":"ok","msg":"ok","payload":{"confirmation_id":"` + vrID + `","plan":"remove web from pi4","expires_at":"2026-11-15T10:05:00Z"}}`
	})
	res, text, out := callVR(t, cs, "remove_entry", map[string]any{"project_id": vrProject, "entry": "web", "host_id": host, "idempotency_key": "rm-1"})
	if res.IsError {
		t.Fatalf("error %s", text)
	}
	calls := seen()
	if len(calls) != 1 || calls[0].Method != http.MethodPost || calls[0].Path != "/v1/projects/"+vrProject+"/catalog/web/remove" {
		t.Fatalf("calls %#v", calls)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(calls[0].Body), &body); err != nil || body["host_id"] != host || body["idempotency_key"] != "rm-1" || len(body) != 2 {
		t.Fatalf("body %s", calls[0].Body)
	}
	if out["confirmation_id"] != vrID || !strings.Contains(text, "confirm") {
		t.Fatalf("result %v %s", out, text)
	}
	before := len(seen())
	for name, args := range map[string]map[string]any{
		"entry": {"project_id": vrProject, "entry": "Web", "host_id": host, "idempotency_key": "k"},
		"host":  {"project_id": vrProject, "entry": "web", "host_id": "pi4", "idempotency_key": "k"},
		"key":   {"project_id": vrProject, "entry": "web", "host_id": host},
		"extra": {"project_id": vrProject, "entry": "web", "host_id": host, "idempotency_key": "k", "volumes": true},
	} {
		if res, text, _ := callVR(t, cs, "remove_entry", args); !res.IsError {
			t.Fatalf("%s: %s", name, text)
		}
	}
	if len(seen()) != before {
		t.Fatal("a bad call reached the API")
	}
}

// TestRemoveEntryLeftover: a deleted entry's container is planned on the
// leftover route (api-v1 v1.79 part 3), with the same key.
func TestRemoveEntryLeftover(t *testing.T) {
	const host = "22222222-2222-4222-8222-222222222222"
	cs, seen := vrSession(t, nil, func(r *http.Request) (int, string) {
		if strings.HasSuffix(r.URL.Path, "/catalog/web/remove") {
			return http.StatusNotFound, `{"code":"not_found","msg":"not found","payload":null}`
		}
		return http.StatusAccepted, `{"code":"ok","msg":"ok","payload":{"confirmation_id":"` + vrID + `","plan":"will stop and remove the container of deleted entry web on pi4; its volumes are kept","expires_at":"2026-11-15T10:05:00Z"}}`
	})
	res, text, out := callVR(t, cs, "remove_entry", map[string]any{"project_id": vrProject, "entry": "web", "host_id": host, "idempotency_key": "rm-2"})
	if res.IsError || out["confirmation_id"] != vrID {
		t.Fatalf("result %v %s", out, text)
	}
	calls := seen()
	if len(calls) != 2 || calls[1].Path != "/v1/projects/"+vrProject+"/hosts/"+host+"/services/web/remove" {
		t.Fatalf("calls %#v", calls)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(calls[1].Body), &body); err != nil || body["idempotency_key"] != "rm-2" || len(body) != 1 {
		t.Fatalf("body %s", calls[1].Body)
	}
}

// TestDeleteCatalogEntryRemoveContainers: the flag reaches the API, and a
// confirm that removed containers says where (api-v1 v1.79 part 2).
func TestDeleteCatalogEntryRemoveContainers(t *testing.T) {
	const host = "22222222-2222-4222-8222-222222222222"
	confirmed := `{"code":"ok","msg":"ok","payload":{"deleted":true,"containers_removed":[{"host_id":"` + host + `","host_name":"pi4"}]}}`
	cs, seen := vrSession(t, nil, func(r *http.Request) (int, string) {
		if strings.HasPrefix(r.URL.Path, "/v1/confirmations/") {
			return http.StatusOK, confirmed
		}
		return http.StatusAccepted, `{"code":"ok","msg":"ok","payload":{"confirmation_id":"` + vrID + `","plan":"will delete image entry web; its grants are removed","expires_at":"2026-11-15T10:05:00Z"}}`
	})
	res, text, _ := callVR(t, cs, "delete_catalog_entry", map[string]any{"project_id": vrProject, "name": "web", "idempotency_key": "del-1", "remove_containers": true})
	if res.IsError {
		t.Fatalf("error %s", text)
	}
	calls := seen()
	var body map[string]any
	if err := json.Unmarshal([]byte(calls[0].Body), &body); err != nil || calls[0].Method != http.MethodDelete || body["remove_containers"] != true || body["idempotency_key"] != "del-1" {
		t.Fatalf("delete %s %s", calls[0].Method, calls[0].Body)
	}
	res, text, out := callVR(t, cs, "confirm", map[string]any{"confirmation_id": vrID, "idempotency_key": "del-1"})
	if res.IsError || out["deleted"] != true || !strings.Contains(text, "removed the entry's container on pi4 (volumes kept), then deleted the catalog entry") {
		t.Fatalf("confirm %v %s", out, text)
	}
	confirmed = `{"code":"ok","msg":"ok","payload":{"containers_removed":[{"host_id":"` + host + `","host_name":"pi4"}]}}`
	res, text, out = callVR(t, cs, "confirm", map[string]any{"confirmation_id": vrID, "idempotency_key": "lo-1"})
	if res.IsError || out["deleted"] != false || !strings.Contains(text, "removed the container on pi4; its volumes are kept") {
		t.Fatalf("leftover confirm %v %s", out, text)
	}
	confirmed = `{"code":"ok","msg":"ok","payload":{"containers_removed":[{"host_id":"pi4","host_name":"pi4"}]}}`
	if res, text, _ := callVR(t, cs, "confirm", map[string]any{"confirmation_id": vrID, "idempotency_key": "lo-2"}); !res.IsError {
		t.Fatalf("bad host id accepted %s", text)
	}
}
