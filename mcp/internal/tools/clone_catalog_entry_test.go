package tools

import (
	"net/http"
	"strings"
	"testing"
)

// api-v1 v1.66: clone_catalog_entry posts …/catalog/{source}/clone and
// returns the plan; confirm shows cloned_from and warnings.

const cloneProject = "3f1c2a8e-5b6d-4e7f-8a9b-0c1d2e3f4a5b"

const clonePlanText = "will clone web as web-2 in Proj (service, image docker.io/library/nginx:1.27); volumes start empty: data → web-2-data; routes, permissions and health checks are not copied"

func TestCloneCatalogEntryPlan(t *testing.T) {
	cs, seen := vrSession(t, nil, func(r *http.Request) (int, string) {
		return http.StatusAccepted, `{"code":"ok","msg":"ok","payload":{"confirmation_id":"cid-1","plan":"` + clonePlanText + `","expires_at":"2026-12-02T05:00:00Z"}}`
	})
	res, text, out := callVR(t, cs, "clone_catalog_entry", map[string]any{
		"project_id": cloneProject, "source": "web", "name": "web-2", "idempotency_key": "clone-1",
	})
	if res.IsError || out["confirmation_id"] != "cid-1" || out["plan"] != clonePlanText || !strings.Contains(text, clonePlanText) {
		t.Fatalf("plan %v %q %v", res.IsError, text, out)
	}
	calls := seen()
	if len(calls) != 1 || calls[0].Method != http.MethodPost || calls[0].Path != "/v1/projects/"+cloneProject+"/catalog/web/clone" ||
		calls[0].Body != `{"name":"web-2","idempotency_key":"clone-1"}` {
		t.Fatalf("calls %#v", calls)
	}

	for _, args := range []map[string]any{
		{"project_id": cloneProject, "source": "Web", "name": "web-2", "idempotency_key": "k"},
		{"project_id": cloneProject, "source": "web", "name": "web 2", "idempotency_key": "k"},
		{"project_id": "nope", "source": "web", "name": "web-2", "idempotency_key": "k"},
		{"project_id": cloneProject, "source": "web", "name": "web-2"},
	} {
		if res, _, _ := callVR(t, cs, "clone_catalog_entry", args); !res.IsError {
			t.Fatalf("accepted %v", args)
		}
	}
	if len(seen()) != 1 {
		t.Fatal("rejected input called the api")
	}
}

func TestCloneConfirmResult(t *testing.T) {
	entry := `{"id":"e1","project_id":"` + cloneProject + `","name":"web-2","kind":"image","spec_hash":"h",` +
		`"command_display":"docker.io/library/nginx:1.27","spec":{"kind":"service","image":"docker.io/library/nginx:1.27",` +
		`"ports":[{"host":8080,"container":80,"public":false}],"env":{"MODE":"prod-value"}},"my_actions":["deploy","logs","status"],` +
		`"cloned_from":"web","warnings":["host port 8080 is also published by web; change it before deploying both on one host"]}`
	cs, _ := vrSession(t, nil, func(r *http.Request) (int, string) {
		return http.StatusCreated, `{"code":"ok","msg":"ok","payload":` + entry + `}`
	})
	res, text, out := callVR(t, cs, "confirm", map[string]any{"confirmation_id": strings.Repeat("a", 43), "idempotency_key": "clone-1"})
	if res.IsError {
		t.Fatalf("confirm %q", text)
	}
	want := "cloned web into catalog entry web-2 (docker.io/library/nginx:1.27). host port 8080 is also published by web; change it before deploying both on one host."
	if !strings.Contains(text, want) {
		t.Fatalf("text %q", text)
	}
	warnings, _ := out["warnings"].([]any)
	if out["cloned_from"] != "web" || out["name"] != "web-2" || len(warnings) != 1 {
		t.Fatalf("out %v", out)
	}
	if strings.Contains(text, "prod-value") {
		t.Fatal("env value shown")
	}
}

func TestCloneDescription(t *testing.T) {
	for _, want := range []string{"Image entries only", "confirm", "not copied", "update_catalog_entry", "deploy_entry", "Does not contact the host", "owners"} {
		if !strings.Contains(cloneCatalogDescription, want) {
			t.Fatalf("description lacks %q", want)
		}
	}
}
