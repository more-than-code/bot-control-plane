package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// edgeLogsAgent connects the fixture's host as an agent that has edge_logs and
// answers each task with reply.
func edgeLogsAgent(t *testing.T, fx *accessFixture, reply func(map[string]any) map[string]any) <-chan map[string]any {
	t.Helper()
	tasks := dockerAgent(t, fx, "0.2.32", reply)
	setPrograms(t, fx.w, fx.sc.host.ID, &store.HostPrograms{EdgeLogs: true, Edge: &store.HostEdgePolicy{Enabled: true}})
	return tasks
}

func edgeLogsOK(map[string]any) map[string]any {
	return map[string]any{"type": "task_result", "state": "succeeded", "payload": map[string]any{
		"lines": []any{`{"level":"info","msg":"serving"}`, `{"level":"error","msg":"dial tcp 127.0.0.1:3000: connect: connection refused"}`}, "truncated": true,
	}}
}

// TestEdgeLogsWho: only owners and admins of the host's organization read the
// edge's log; a refusal is audited and sends no task.
func TestEdgeLogsWho(t *testing.T) {
	fx := newAccessFixture(t)
	tasks := edgeLogsAgent(t, fx, edgeLogsOK)
	const ok, no, miss = http.StatusOK, http.StatusForbidden, http.StatusNotFound
	want := cellWant(no, ok, no, no, no, miss)
	allowed := 0
	for _, actor := range accessActors {
		code, env := fx.do(actor, http.MethodPost, fx.hostPath("/edge/logs"), `{"lines":5}`)
		if code != want[actor] {
			t.Fatalf("%s: %d %s %s, want %d", actor, code, env.Code, env.Msg, want[actor])
		}
		if code == ok {
			allowed++
		} else if env.Payload != nil {
			t.Fatalf("%s: payload %#v", actor, env.Payload)
		}
	}
	tok := tokenKind(t, fx.w, fx.users[actOwnerOwner].ID, store.KindDelegated)
	code, env := fx.w.do(tok, http.MethodPost, fx.hostPath("/edge/logs"), `{"lines":5}`)
	mustHTTP(t, code, env, http.StatusForbidden, "forbidden", env.Msg)
	if len(tasks) != allowed {
		t.Fatalf("%d tasks for %d allowed reads", len(tasks), allowed)
	}
	denied := 0
	for _, a := range fx.w.mem.AllAudits() {
		if a.Action != audit.ActionEdgeLogs {
			continue
		}
		if a.Decision != audit.DecisionDenied {
			t.Fatalf("audited a read %+v", a)
		}
		denied++
	}
	if denied == 0 {
		t.Fatal("no refusal audited")
	}
}

// TestEdgeLogsAnswer: the task frame, the default of 200 lines and the answer.
func TestEdgeLogsAnswer(t *testing.T) {
	fx := newAccessFixture(t)
	tasks := edgeLogsAgent(t, fx, edgeLogsOK)
	for body, lines := range map[string]float64{`{}`: 200, `{"lines":1}`: 1, `{"lines":1000}`: 1000} {
		code, env := fx.do(actOwnerAdmin, http.MethodPost, fx.hostPath("/edge/logs"), body)
		mustHTTP(t, code, env, http.StatusOK, "ok", "ok")
		raw, _ := json.Marshal(env.Payload)
		want := `{"container":"deploybot-edge","lines":["{\"level\":\"info\",\"msg\":\"serving\"}","{\"level\":\"error\",\"msg\":\"dial tcp 127.0.0.1:3000: connect: connection refused\"}"],"truncated":true}`
		if string(raw) != want {
			t.Fatalf("payload %s", raw)
		}
		task := <-tasks
		spec, _ := task["spec"].(map[string]any)
		if task["kind"] != "edge_logs" || len(spec) != 1 || spec["lines"] != lines || task["service"] != nil {
			t.Fatalf("task %#v", task)
		}
	}
	for _, body := range []string{`{"lines":0}`, `{"lines":1001}`, `{"lines":5,"container":"x"}`} {
		if code, env := fx.do(actOwnerAdmin, http.MethodPost, fx.hostPath("/edge/logs"), body); code != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", body, code, env.Code)
		}
	}
	if len(tasks) != 0 {
		t.Fatal("a refused body sent a task")
	}
}

// TestEdgeLogsRefusals: an agent without the task is never asked, and each
// failure is a sentence of the API's own.
func TestEdgeLogsRefusals(t *testing.T) {
	fx := newAccessFixture(t)
	ask := func() (int, envelope) {
		return fx.do(actOwnerAdmin, http.MethodPost, fx.hostPath("/edge/logs"), `{"lines":5}`)
	}
	answer := map[string]any{}
	tasks := edgeLogsAgent(t, fx, func(map[string]any) map[string]any { return answer })
	setPrograms(t, fx.w, fx.sc.host.ID, &store.HostPrograms{Edge: &store.HostEdgePolicy{Enabled: true}})
	code, env := ask()
	mustHTTP(t, code, env, http.StatusConflict, "unsupported_agent", msgEdgeLogsOld)
	if len(tasks) != 0 {
		t.Fatal("an old agent was asked")
	}
	setPrograms(t, fx.w, fx.sc.host.ID, &store.HostPrograms{EdgeLogs: true})
	for _, tc := range []struct {
		agent  string
		status int
		code   string
		msg    string
	}{
		{"log_outdated", http.StatusConflict, "conflict", msgEdgeLogsOutdated},
		{"conflict", http.StatusInternalServerError, "error", edgeAgentErrors["conflict"]},
		{"docker_unavailable", http.StatusInternalServerError, "error", edgeAgentErrors["docker_unavailable"]},
		{"something 203.0.113.7", http.StatusInternalServerError, "error", msgEdgeLogsFailed},
	} {
		answer = map[string]any{"type": "task_result", "state": "failed", "error_code": tc.agent, "payload": map[string]any{"outcome": tc.agent, "detail": "203.0.113.7"}}
		code, env := ask()
		mustHTTP(t, code, env, tc.status, tc.code, tc.msg)
		if raw, _ := json.Marshal(env); strings.Contains(string(raw), "203.0.113.7") {
			t.Fatalf("%s: agent text in %s", tc.agent, raw)
		}
	}
	answer = map[string]any{"type": "task_result", "state": "succeeded", "payload": map[string]any{"truncated": false}}
	if code, env := ask(); code != http.StatusInternalServerError {
		t.Fatalf("an answer without lines: %d %s", code, env.Code)
	}
}

// TestHostReadsSayEdgeLogs: host reads say edge.logs, and never the hello flag.
func TestHostReadsSayEdgeLogs(t *testing.T) {
	fx := newAccessFixture(t)
	for _, has := range []bool{true, false} {
		setPrograms(t, fx.w, fx.sc.host.ID, &store.HostPrograms{EdgeLogs: has, Edge: &store.HostEdgePolicy{Enabled: true}})
		code, env := fx.do(actOwnerAdmin, http.MethodGet, fx.hostPath(""), "")
		mustHTTP(t, code, env, http.StatusOK, "ok", "ok")
		p := objectPayload(t, env)
		edge, _ := p["edge"].(map[string]any)
		programs, _ := p["programs"].(map[string]any)
		if edge["logs"] != has {
			t.Fatalf("edge %#v", edge)
		}
		if _, ok := programs["edge_logs"]; ok || programs == nil {
			t.Fatalf("programs %#v", programs)
		}
	}
}
