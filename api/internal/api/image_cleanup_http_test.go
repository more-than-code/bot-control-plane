package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/agentws"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// api-v1 v1.89, docs/spec-host-check.md section 6.

func imageID(c string) string { return "sha256:" + strings.Repeat(c, 64) }

func unusedImage(id string, pullable bool, refs ...string) map[string]any {
	return map[string]any{"id": id, "refs": refs, "size": 100, "created": "2026-11-01T00:00:00Z", "pullable": pullable}
}

// cleanupAgent answers the two image tasks and docker_usage. remove gives the
// result of each id; nil removes them all.
func cleanupAgent(t *testing.T, fx *accessFixture, images []any, remove func(task map[string]any) map[string]any) <-chan map[string]any {
	t.Helper()
	return dockerAgent(t, fx, "0.2.26", func(task map[string]any) map[string]any {
		switch task["kind"] {
		case "unused_image_list":
			return map[string]any{"type": "task_result", "state": "succeeded", "payload": map[string]any{"outcome": "ok", "images": images, "more": false}}
		case "unused_image_remove":
			if remove != nil {
				return remove(task)
			}
			results := []any{}
			for _, id := range task["spec"].(map[string]any)["ids"].([]any) {
				results = append(results, map[string]any{"id": id, "result": "removed"})
			}
			return map[string]any{"type": "task_result", "state": "succeeded", "payload": map[string]any{"outcome": "ok", "results": results}}
		}
		return dockerOK(task)
	})
}

// allowCleanup stores what the host's hello would say about image_cleanup.
func allowCleanup(t *testing.T, fx *accessFixture, on *bool) {
	t.Helper()
	if err := fx.w.mem.SetHostPrograms(context.Background(), fx.sc.host.ID, &store.HostPrograms{Enabled: true, Images: true, RunAs: []string{}, ImageCleanup: on}); err != nil {
		t.Fatal(err)
	}
}

func cleanupBody(ids ...string) string {
	raw, _ := json.Marshal(map[string]any{"ids": ids})
	return string(raw)
}

type cleanupDetail struct {
	Host   string       `json:"host"`
	Images []auditImage `json:"images"`
}

func cleanupAudits(t *testing.T, w *world) ([]store.AuditEntry, []cleanupDetail) {
	t.Helper()
	var rows []store.AuditEntry
	var details []cleanupDetail
	for _, a := range w.mem.AllAudits() {
		if a.Action != audit.ActionHostImageCleanup {
			continue
		}
		var d cleanupDetail
		if err := json.Unmarshal(a.Detail, &d); err != nil {
			t.Fatal(err)
		}
		rows, details = append(rows, a), append(details, d)
	}
	return rows, details
}

func noTask(t *testing.T, tasks <-chan map[string]any) {
	t.Helper()
	select {
	case task := <-tasks:
		t.Fatalf("task sent: %v", task)
	default:
	}
}

// TestImageCleanupWho: org owners and admins only, and never an MCP session.
func TestImageCleanupWho(t *testing.T) {
	fx := newAccessFixture(t)
	yes := true
	tasks := cleanupAgent(t, fx, []any{}, nil)
	allowCleanup(t, fx, &yes)
	const ok, no, miss = http.StatusOK, http.StatusForbidden, http.StatusNotFound
	want := cellWant(no, ok, no, no, no, miss)
	allowed := 0
	for _, actor := range accessActors {
		code, env := fx.do(actor, http.MethodPost, fx.hostPath("/cleanup/images"), cleanupBody(imageID("a")))
		if code != want[actor] {
			t.Fatalf("%s: %d %s %s, want %d", actor, code, env.Code, env.Msg, want[actor])
		}
		if code == ok {
			allowed++
		}
	}
	for range 2 * allowed {
		<-tasks
	}
	tok := tokenKind(t, fx.w, fx.users[actOwnerOwner].ID, store.KindDelegated)
	code, env := fx.w.do(tok, http.MethodPost, fx.hostPath("/cleanup/images"), cleanupBody(imageID("a")))
	mustHTTP(t, code, env, http.StatusForbidden, "forbidden", "forbidden")
	noTask(t, tasks)
}

// TestImageCleanup: the host gets exactly the ids ticked, and the audit row
// keeps each image's names, which come from the host, and its result.
func TestImageCleanup(t *testing.T) {
	fx := newAccessFixture(t)
	yes := true
	a, b, c := imageID("a"), imageID("b"), imageID("c")
	tasks := cleanupAgent(t, fx, []any{unusedImage(a, true, "nginx:1", "nginx:stable"), unusedImage(b, false), unusedImage(imageID("d"), true, "kept:1")},
		func(map[string]any) map[string]any {
			return map[string]any{"type": "task_result", "state": "succeeded", "payload": map[string]any{"outcome": "ok", "results": []any{
				map[string]any{"id": a, "result": "removed"}, map[string]any{"id": b, "result": "refused"}, map[string]any{"id": c, "result": "in_use"},
			}}}
		})
	allowCleanup(t, fx, &yes)
	code, env := fx.do(actOwnerAdmin, http.MethodPost, fx.hostPath("/cleanup/images"), cleanupBody(a, b, c))
	mustHTTP(t, code, env, http.StatusOK, "ok", "ok")
	got, _ := json.Marshal(env.Payload)
	if want := `{"results":[{"id":"` + a + `","result":"removed"},{"id":"` + b + `","result":"refused"},{"id":"` + c + `","result":"in_use"}]}`; string(got) != want {
		t.Fatalf("payload %s", got)
	}
	if first := <-tasks; first["kind"] != "unused_image_list" {
		t.Fatalf("first task %v", first)
	}
	second := <-tasks
	spec, _ := json.Marshal(second["spec"])
	if second["kind"] != "unused_image_remove" || string(spec) != cleanupBody(a, b, c) || second["timeout_sec"] != float64(60) {
		t.Fatalf("second task %v", second)
	}
	noTask(t, tasks)
	rows, details := cleanupAudits(t, fx.w)
	if len(rows) != 1 || rows[0].Decision != audit.DecisionAllowed || *rows[0].Result != "succeeded" || rows[0].ErrorCode != nil {
		t.Fatalf("audit %+v", rows)
	}
	im := details[0].Images
	if details[0].Host != fx.sc.host.Name || len(im) != 3 || im[0].ID != a || strings.Join(im[0].Names, ",") != "nginx:1,nginx:stable" || im[0].Result != "removed" ||
		len(im[1].Names) != 0 || im[1].Result != "refused" || im[2].Result != "in_use" {
		t.Fatalf("detail %+v", details[0])
	}
}

// TestImageCleanupRefusals: each refusal comes before any task, and deletes
// nothing.
func TestImageCleanupRefusals(t *testing.T) {
	yes, no := true, false
	many := make([]string, agentws.MaxImageCleanup+1)
	for i := range many {
		many[i] = "sha256:" + strings.Repeat("0", 62) + string("0123456789abcdef"[i/16]) + string("0123456789abcdef"[i%16])
	}
	a := imageID("a")
	for _, tc := range []struct {
		name    string
		cleanup *bool
		body    string
		status  int
		code    string
		msg     string
		audited bool
	}{
		{"switch off", &no, cleanupBody(a), http.StatusConflict, "cleanup_disabled", msgCleanupDisabled, true},
		{"older agent", nil, cleanupBody(a), http.StatusConflict, "agent_too_old", msgCleanupOld, true},
		{"no id", &yes, `{"ids":[]}`, http.StatusBadRequest, "bad_request", msgCleanupIDs, false},
		{"too many", &yes, cleanupBody(many...), http.StatusBadRequest, "bad_request", msgCleanupIDs, false},
		{"twice the same", &yes, cleanupBody(a, a), http.StatusBadRequest, "bad_request", msgCleanupIDs, false},
		{"a name among ids", &yes, cleanupBody(a, "nginx:1"), http.StatusBadRequest, "bad_request", msgCleanupIDs, false},
		{"a short id", &yes, cleanupBody("sha256:abc"), http.StatusBadRequest, "bad_request", msgCleanupIDs, false},
		{"a path", &yes, cleanupBody(a + "/../x"), http.StatusBadRequest, "bad_request", msgCleanupIDs, false},
		{"another key", &yes, `{"ids":["` + a + `"],"force":true}`, http.StatusBadRequest, "bad_request", "invalid json", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newAccessFixture(t)
			tasks := cleanupAgent(t, fx, []any{}, nil)
			allowCleanup(t, fx, tc.cleanup)
			code, env := fx.do(actOwnerOwner, http.MethodPost, fx.hostPath("/cleanup/images"), tc.body)
			mustHTTP(t, code, env, tc.status, tc.code, tc.msg)
			noTask(t, tasks)
			rows, _ := cleanupAudits(t, fx.w)
			if tc.audited != (len(rows) == 1) || (tc.audited && (rows[0].Decision != audit.DecisionDenied || *rows[0].ErrorCode != tc.code)) {
				t.Fatalf("audit %+v", rows)
			}
		})
	}
	t.Run("offline", func(t *testing.T) {
		fx := newAccessFixture(t)
		allowCleanup(t, fx, &yes)
		code, env := fx.do(actOwnerOwner, http.MethodPost, fx.hostPath("/cleanup/images"), cleanupBody(a))
		mustHTTP(t, code, env, http.StatusServiceUnavailable, "host_offline", "host unavailable")
	})
	t.Run("a deploy is running", func(t *testing.T) {
		fx := newAccessFixture(t)
		tasks := cleanupAgent(t, fx, []any{}, nil)
		allowCleanup(t, fx, &yes)
		putCheckEntry(t, fx, "web2", "service")
		ctx := context.Background()
		entry, err := fx.w.mem.GetCatalogEntry(ctx, fx.sc.project.ID, "web2")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fx.w.mem.BeginImageOp(ctx, entry.ID, fx.sc.host.ID, "h", fx.users[actOwnerOwner].ID, "console", fx.w.now, fx.w.now.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		code, env := fx.do(actOwnerOwner, http.MethodPost, fx.hostPath("/cleanup/images"), cleanupBody(a))
		mustHTTP(t, code, env, http.StatusConflict, "busy", msgCleanupDeploy)
		noTask(t, tasks)
	})
	t.Run("one at a time", func(t *testing.T) {
		fx := newAccessFixture(t)
		release := make(chan struct{})
		tasks := cleanupAgent(t, fx, []any{}, func(map[string]any) map[string]any {
			<-release
			return map[string]any{"type": "task_result", "state": "succeeded", "payload": map[string]any{"outcome": "ok", "results": []any{map[string]any{"id": a, "result": "missing"}}}}
		})
		allowCleanup(t, fx, &yes)
		first := make(chan httpResult, 1)
		go func() {
			code, env := fx.do(actOwnerOwner, http.MethodPost, fx.hostPath("/cleanup/images"), cleanupBody(a))
			first <- httpResult{code, env}
		}()
		<-tasks
		<-tasks
		code, env := fx.do(actOwnerAdmin, http.MethodPost, fx.hostPath("/cleanup/images"), cleanupBody(a))
		mustHTTP(t, code, env, http.StatusConflict, "busy", msgCleanupBusy)
		close(release)
		got := <-first
		mustHTTP(t, got.status, got.env, http.StatusOK, "ok", "ok")
	})
}

// TestImageCleanupFailures: what the host could not do is said in fixed
// words, and the audit row says that the result is not known.
func TestImageCleanupFailures(t *testing.T) {
	yes := true
	a := imageID("a")
	failed := func(reason string) map[string]any {
		return map[string]any{"type": "task_result", "state": "failed", "error_code": reason, "payload": map[string]any{"outcome": "failed", "reason": reason}}
	}
	ok := func(results ...any) map[string]any {
		return map[string]any{"type": "task_result", "state": "succeeded", "payload": map[string]any{"outcome": "ok", "results": results}}
	}
	for _, tc := range []struct {
		name   string
		reply  map[string]any
		status int
		code   string
		msg    string
	}{
		{"switched off since", failed("policy_denied"), http.StatusConflict, "cleanup_disabled", msgCleanupDisabled},
		{"agent upgrade", failed("busy"), http.StatusConflict, "busy", msgCleanupAgent},
		{"timeout", failed("timeout"), http.StatusGatewayTimeout, "timeout", msgCleanupTimeout},
		{"docker down", failed("docker_unavailable"), http.StatusBadGateway, "docker_unavailable", msgDockerUsageUnavailable},
		{"too few results", ok(), http.StatusBadGateway, "bad_gateway", msgCleanupFailed},
		{"another id", ok(map[string]any{"id": imageID("b"), "result": "removed"}), http.StatusBadGateway, "bad_gateway", msgCleanupFailed},
		{"an unknown result", ok(map[string]any{"id": a, "result": "gone <b>"}), http.StatusBadGateway, "bad_gateway", msgCleanupFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newAccessFixture(t)
			cleanupAgent(t, fx, []any{unusedImage(a, true, "nginx:1")}, func(map[string]any) map[string]any { return tc.reply })
			allowCleanup(t, fx, &yes)
			code, env := fx.do(actOwnerOwner, http.MethodPost, fx.hostPath("/cleanup/images"), cleanupBody(a))
			mustHTTP(t, code, env, tc.status, tc.code, tc.msg)
			rows, details := cleanupAudits(t, fx.w)
			if len(rows) != 1 || rows[0].Decision != audit.DecisionAllowed || *rows[0].ErrorCode != tc.code ||
				details[0].Images[0].Result != imageResultUnknown || details[0].Images[0].Names[0] != "nginx:1" {
				t.Fatalf("audit %+v %+v", rows, details)
			}
		})
	}
	// Without the names, nothing is deleted.
	t.Run("no list", func(t *testing.T) {
		fx := newAccessFixture(t)
		tasks := dockerAgent(t, fx, "0.2.26", func(map[string]any) map[string]any { return failed("docker_unavailable") })
		allowCleanup(t, fx, &yes)
		code, env := fx.do(actOwnerOwner, http.MethodPost, fx.hostPath("/cleanup/images"), cleanupBody(a))
		mustHTTP(t, code, env, http.StatusBadGateway, "docker_unavailable", msgDockerUsageUnavailable)
		if task := <-tasks; task["kind"] != "unused_image_list" {
			t.Fatalf("task %v", task)
		}
		noTask(t, tasks)
	})
}

// TestHostCheckImages: an agent with the task sends every image no container
// uses, whether or not deleting is on; without it Docker usage's largest stay.
func TestHostCheckImages(t *testing.T) {
	yes, no := true, false
	images := []any{unusedImage(imageID("a"), true, "nginx:1", "nginx:stable"), unusedImage(imageID("b"), false),
		unusedImage("sha256:short", true, "bad:1"), unusedImage(imageID("a"), true, "twice:1"), nil}
	for name, tc := range map[string]struct {
		cleanup *bool
		state   string
	}{"on": {&yes, "on"}, "off": {&no, "off"}} {
		t.Run(name, func(t *testing.T) {
			fx := newAccessFixture(t)
			cleanupAgent(t, fx, images, nil)
			allowCleanup(t, fx, tc.cleanup)
			r := runCheck(t, fx)
			if r.ImageCleanup != (hostCheckCleanup{State: tc.state}) || len(r.Items) != 2 {
				t.Fatalf("cleanup %+v items %+v", r.ImageCleanup, r.Items)
			}
			named := checkItem(t, r, "nginx:1")
			if named.Image == nil || named.Image.ID != imageID("a") || !named.Image.Pullable || len(named.Image.Refs) != 2 || named.Image.Created == nil || *named.Size != 100 {
				t.Fatalf("named %+v", named.Image)
			}
			bare := checkItem(t, r, strings.Repeat("b", 12))
			if bare.Image == nil || bare.Image.Pullable || len(bare.Image.Refs) != 0 || bare.WorthALook {
				t.Fatalf("bare %+v", bare.Image)
			}
		})
	}
	t.Run("the list failed", func(t *testing.T) {
		fx := newAccessFixture(t)
		dockerAgent(t, fx, "0.2.26", func(task map[string]any) map[string]any {
			if task["kind"] == "docker_usage" {
				return checkDockerReply([]any{map[string]any{"ref": "app:1", "id": "aaaaaaaaaaaa", "size": 9, "containers": 0}}, []any{})(task)
			}
			return map[string]any{"type": "task_result", "state": "failed", "error_code": "timeout"}
		})
		allowCleanup(t, fx, &yes)
		r := runCheck(t, fx)
		if r.ImageCleanup.Error == nil || *r.ImageCleanup.Error != "timeout" || checkItem(t, r, "app:1").Image != nil {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("an older agent", func(t *testing.T) {
		fx := newAccessFixture(t)
		tasks := dockerAgent(t, fx, "0.2.17", dockerOK)
		if r := runCheck(t, fx); r.ImageCleanup.State != cleanupOld {
			t.Fatalf("%+v", r.ImageCleanup)
		}
		<-tasks
		noTask(t, tasks)
	})
}

// TestHostHidesImageCleanup: the hello key is kept apart (absent, false,
// true) and is never on a Host answer.
func TestHostHidesImageCleanup(t *testing.T) {
	fx := newAccessFixture(t)
	yes := true
	allowCleanup(t, fx, &yes)
	code, env := fx.do(actOwnerOwner, http.MethodGet, fx.hostPath(""), "")
	mustHTTP(t, code, env, http.StatusOK, "ok", "ok")
	if raw, _ := json.Marshal(env.Payload); strings.Contains(string(raw), "image_cleanup") {
		t.Fatalf("host answer %s", raw)
	}
}
