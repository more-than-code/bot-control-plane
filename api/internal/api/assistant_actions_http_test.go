package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/passkey/passkeytest"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Changes by card (api-v1 v1.124, docs/spec-deploy-agent.md, step 2).

// actionWorld has the entries "web" (an image that ran twice) and "job" (a
// program) on a host that answers, and a chat of the project's owner.
type actionWorld struct {
	*assistantWorld
	tasks         *taskLog
	project, host string
	turn          *assistantTurn
	hold          chan struct{} // when set, the host's next answers wait for it
	reply         func(map[string]any) map[string]any
}

func newActionWorld(t *testing.T, mode string) *actionWorld {
	t.Helper()
	aw := &actionWorld{assistantWorld: newAssistantWorld(t, func(o *AssistantOptions) { o.Actions = mode })}
	aw.srv.Secrets = testBox(t)
	aw.project, aw.host = aw.sc.project.ID.String(), aw.sc.host.ID.String()
	putEnv(t, aw.world, aw.tok, aw.project, "vault", "API_KEY="+testSaved+"\n")
	createImage(t, aw.world, aw.tok, aw.sc.project.ID, "web", `{"kind":"service","image":"ghcr.io/acme/web:1.2","env_sets":["vault"],
		"ports":[{"host":8080,"container":80}],"command":["serve"],"volumes":[{"name":"data","target":"/v"}]}`)
	createProgram(t, aw.world, aw.tok, aw.sc.project.ID, "job", "pnpm", false)
	programs := allowPrograms(false)
	programs["images"], programs["docker"] = true, true
	aw.tasks = watchTasks(t, helloAgent(t, aw.world, aw.sc.host, aw.sc.credPlain, aw.sc.credID, programs, nil), func(msg map[string]any) map[string]any {
		if aw.hold != nil {
			<-aw.hold
		}
		if aw.reply != nil {
			return aw.reply(msg)
		}
		return imageDeployReply(msg, shaDigest(byte(4+aw.tasks.count())))
	})
	for _, key := range []string{"d1", "d2"} {
		status, env, _ := postImage(t, aw.world, aw.tok, aw.project, "web", "deploy", aw.host, key, nil)
		mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	}
	aw.turn = aw.newTurn(t)
	return aw
}

func (aw *actionWorld) newTurn(t *testing.T) *assistantTurn {
	t.Helper()
	turn := aw.turnOf(t, aw.person)
	turn.mayPrepare = aw.srv.mayPrepare(aw.as(t.Context(), turn.p), turn.p)
	if err := aw.mem.StartAssistantChat(t.Context(), aw.person.ID, turn.chat, "chat", aw.at); err != nil {
		t.Fatal(err)
	}
	return turn
}

func (aw *actionWorld) input(entry, more string) string {
	return `{"project_id":"` + aw.project + `","entry":"` + entry + `","host_id":"` + aw.host + `"` + more + `}`
}

// card prepares a change and answers its card.
func (aw *actionWorld) card(t *testing.T, tool, input string) store.AssistantAction {
	t.Helper()
	aw.turn.prepared = false
	out, err := aw.use(t, aw.turn, tool, input)
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	if out != cardOnScreen {
		t.Fatalf("the model gets %q", out)
	}
	list, err := aw.mem.ListAssistantActions(t.Context(), aw.person.ID, aw.turn.chat)
	if err != nil || len(list) == 0 {
		t.Fatalf("no action kept: %v", err)
	}
	return list[len(list)-1]
}

// cardAnswer is what confirm answers.
type cardAnswer struct {
	State   string `json:"state"`
	Outcome string `json:"outcome"`
	Detail  string `json:"detail"`
	Passkey bool   `json:"passkey"`
	Plan    string `json:"plan"`
}

func (aw *actionWorld) press(t *testing.T, tok, what string, id uuid.UUID) (int, string, cardAnswer, string) {
	t.Helper()
	status, env, raw := pkCall(t, aw.world, tok, http.MethodPost, "/v1/assistant/actions/"+id.String()+"/"+what, "")
	var a cardAnswer
	if env.Payload != nil {
		b, _ := json.Marshal(env.Payload)
		_ = json.Unmarshal(b, &a)
	}
	return status, env.Code, a, raw
}

func (aw *actionWorld) wantDone(t *testing.T, id uuid.UUID, state, outcome string) cardAnswer {
	t.Helper()
	status, code, a, raw := aw.press(t, aw.tok, "confirm", id)
	if status != http.StatusOK || code != "ok" || a.State != state || a.Outcome != outcome {
		t.Fatalf("confirm: %d %s, want %s %s", status, raw, state, outcome)
	}
	return a
}

func TestAssistantPreparesChanges(t *testing.T) {
	aw := newActionWorld(t, "on")
	deploys, _ := aw.use(t, aw.turn, "deploy_history", aw.input("web", ""))
	var history struct {
		Items []assistantDeploy `json:"items"`
	}
	if err := json.Unmarshal([]byte(deploys), &history); err != nil || len(history.Items) != 2 {
		t.Fatalf("%v %s", err, deploys)
	}
	first := history.Items[1]
	for _, c := range []struct {
		tool, input, kind, level, changes, task, action string
	}{
		{"prepare_deploy", aw.input("web", ""), "deploy", "ordinary", `[{"field":"image","to":"ghcr.io/acme/web:1.2"}]`, "image_deploy", "catalog.deploy"},
		{"prepare_rollback", aw.input("web", `,"deploy_id":"`+first.ID+`"`), "rollback", "interrupts", `[{"field":"version","to":"` + first.Version + `"}]`, "image_deploy", "catalog.rollback"},
		{"prepare_restart", aw.input("web", ""), "restart", "ordinary", `[]`, "image_restart", "assistant_action.confirm"},
		{"prepare_stop", aw.input("web", ""), "stop", "interrupts", `[]`, "image_stop", "assistant_action.confirm"},
		{"prepare_run", aw.input("web", ""), "run", "ordinary", `[]`, "image_run", "assistant_action.confirm"},
		{"prepare_image_version", aw.input("web", `,"version":"1.3"`), "version", "ordinary",
			`[{"field":"image","from":"ghcr.io/acme/web:1.2","to":"ghcr.io/acme/web:1.3"}]`, "", audit.ActionCatalogUpdate},
	} {
		before, settings := aw.tasks.count(), len(auditRows(t, aw.world, aw.sc.project.ID))
		a := aw.card(t, c.tool, c.input)
		if a.Kind != c.kind || a.Level != c.level || string(a.Changes) != c.changes || a.Entry != "web" || a.ProjectName == "" || a.Plan == "" ||
			(a.HostName == "") != (c.kind == "version") {
			t.Fatalf("%s: %+v changes %s", c.tool, a, a.Changes)
		}
		if aw.tasks.count() != before {
			t.Fatalf("%s: a task went out before Confirm", c.tool)
		}
		aw.wantDone(t, a.ID, "done", "succeeded")
		if c.task != "" && aw.tasks.count() != before+1 {
			t.Fatalf("%s: %d tasks", c.tool, aw.tasks.count()-before)
		}
		rows := auditRows(t, aw.world, aw.sc.project.ID)
		for _, row := range rows[:len(rows)-settings] {
			var d map[string]any
			_ = json.Unmarshal(row.Detail, &d)
			if row.Via != audit.ViaAssistant || d["chat"] != aw.turn.chat.String() || d["chat_action"] != a.ID.String() {
				t.Errorf("%s: row %s via %s %s", c.tool, row.Action, row.Via, row.Detail)
			}
		}
		if !slices.ContainsFunc(rows[:len(rows)-settings], func(r store.AuditEntry) bool { return r.Action == c.action && r.Decision == audit.DecisionAllowed }) {
			t.Errorf("%s: no %s row", c.tool, c.action)
		}
	}
	// Only the version changed, and the image a deploy uses is the new one.
	got := createImageGet(t, aw.world, aw.tok, aw.sc.project.ID, "web")
	spec, _ := got["spec"].(map[string]any)
	if spec["image"] != "ghcr.io/acme/web:1.3" || len(spec["volumes"].([]any)) != 1 || len(spec["env_sets"].([]any)) != 1 {
		t.Errorf("the entry: %v", spec)
	}
}

// Nothing the model, the page or a log gets can confirm a change past the card.
func TestAssistantPlanKeyStaysInside(t *testing.T) {
	aw := newActionWorld(t, "on")
	a := aw.card(t, "prepare_stop", aw.input("web", ""))
	for _, body := range aw.mem.IdempotencyBodies() {
		if strings.Contains(body, "confirmation_id") {
			t.Errorf("a kept answer holds the plan's key: %s", body)
		}
	}
	list, _ := json.Marshal(aw.srv.actionView(t.Context(), a))
	if strings.Contains(string(list), "hash") || strings.Contains(string(list), "confirmation") {
		t.Errorf("the page gets %s", list)
	}
	// An action is confirmed as such: its plan answers to nobody else.
	r, _ := http.NewRequestWithContext(aw.as(t.Context(), aw.turn.p), http.MethodPost, "/", http.NoBody)
	w := &memoryResponse{header: http.Header{}}
	aw.srv.confirmPlan(w, r, aw.turn.p, a.PlanHash, a.IdempotencyKey)
	if env, _ := w.envelope(); env.Code != "not_found" {
		t.Errorf("the plan by itself: %s", env.Code)
	}
	if aw.tasks.count() != 2 {
		t.Error("it ran")
	}
}

func TestAssistantCardStates(t *testing.T) {
	aw := newActionWorld(t, "on")
	stop := func() store.AssistantAction { return aw.card(t, "prepare_stop", aw.input("web", "")) }
	conflict := func(what string, id uuid.UUID, state string) {
		t.Helper()
		if status, code, a, raw := aw.press(t, aw.tok, what, id); status != http.StatusConflict || code != "conflict" || a.State != state {
			t.Fatalf("%s: %d %s, want conflict %s", what, status, raw, state)
		}
	}
	first := stop()
	second := stop() // a new card takes the older one back
	conflict("confirm", first.ID, "withdrawn")

	if status, _, _, raw := aw.press(t, aw.tok, "cancel", second.ID); status != http.StatusNoContent {
		t.Fatalf("cancel: %d %s", status, raw)
	}
	conflict("cancel", second.ID, "cancelled")
	conflict("confirm", second.ID, "cancelled")

	// Another person's card is not there, for confirm and for cancel.
	third := stop()
	for _, what := range []string{"confirm", "cancel"} {
		if status, code, _, raw := aw.press(t, aw.token(aw.member.ID), what, third.ID); status != http.StatusNotFound || code != "not_found" {
			t.Fatalf("another person's %s: %d %s", what, status, raw)
		}
		if status, code, _, raw := aw.press(t, tokenKind(t, aw.world, aw.person.ID, store.KindDelegated), what, third.ID); status != http.StatusForbidden || code != "forbidden" {
			t.Fatalf("an AI app's %s: %d %s", what, status, raw)
		}
	}
	aw.pkWorld.advance(store.ConfirmationTTL + time.Second)
	aw.tok = aw.token(aw.person.ID)
	conflict("confirm", third.ID, "expired")
	if aw.tasks.count() != 2 {
		t.Fatalf("%d tasks", aw.tasks.count())
	}
}

func TestAssistantTwoPresses(t *testing.T) {
	aw := newActionWorld(t, "on")
	a := aw.card(t, "prepare_deploy", aw.input("web", ""))
	aw.hold = make(chan struct{})
	var wg sync.WaitGroup
	codes := make(chan string, 4)
	for range 4 {
		wg.Go(func() {
			_, code, _, _ := aw.press(t, aw.tok, "confirm", a.ID)
			codes <- code
		})
	}
	for range 3 { // the losers answer while the deploy runs
		if code := <-codes; code != "conflict" {
			t.Errorf("a second press: %s", code)
		}
	}
	chat := func() string {
		_, env, raw := pkCall(t, aw.world, aw.tok, http.MethodGet, "/v1/assistant/chats/"+aw.turn.chat.String(), "")
		if env.Code != "ok" {
			t.Fatal(raw)
		}
		return raw
	}
	parts, _ := json.Marshal([]uiPart{{Type: "tool-prepare_deploy", Output: map[string]string{"id": a.ID.String()}}})
	if err := aw.mem.SaveAssistantTurn(t.Context(), aw.person.ID, aw.turn.chat, uuid.Nil, []store.AssistantMessage{
		{TurnID: uuid.New(), Role: store.AssistantRoleAgent, Text: "Here it is. " + actionNote(a.ID), Parts: parts, CreatedAt: aw.at},
	}); err != nil {
		t.Fatal(err)
	}
	if raw := chat(); !strings.Contains(raw, `"state":"running"`) {
		t.Errorf("while it runs: %s", raw)
	}
	close(aw.hold)
	if code := <-codes; code != "ok" {
		t.Errorf("the first press: %s", code)
	}
	wg.Wait()
	if aw.tasks.count() != 3 {
		t.Errorf("%d tasks, want one more", aw.tasks.count())
	}
	if raw := chat(); !strings.Contains(raw, `"state":"done"`) || !strings.Contains(raw, `"outcome":"succeeded"`) {
		t.Errorf("after: %s", raw)
	}
	history, err := aw.turn.history(t.Context(), assistantTurnBody{})
	if err != nil || len(history) != 1 || !strings.Contains(history[0].Text, "deploy of web on ") || !strings.Contains(history[0].Text, "It ended: succeeded.") {
		t.Errorf("the model reads %v %v", history, err)
	}
}

// Confirm goes through the API's own checks as they are at that moment.
func TestAssistantConfirmChecksAgain(t *testing.T) {
	aw := newActionWorld(t, "on")
	a := aw.card(t, "prepare_deploy", aw.input("web", ""))
	createImagePutRaw(t, aw, `{"kind":"service","image":"ghcr.io/acme/web:9"}`)
	aw.wantDone(t, a.ID, "failed", "changed")

	v := aw.card(t, "prepare_image_version", aw.input("web", `,"version":"10"`))
	createImagePutRaw(t, aw, `{"kind":"service","image":"ghcr.io/acme/web:11"}`)
	aw.wantDone(t, v.ID, "failed", "changed")

	// The host's own refusal, with its words cut to one line.
	aw.reply = func(msg map[string]any) map[string]any {
		return map[string]any{"v": 1, "type": "task_result", "task_id": msg["task_id"], "state": "failed",
			"error_code": "rolled_back", "payload": map[string]any{"outcome": "rolled_back", "digest": shaDigest(1), "exit_code": 1,
				"status": map[string]any{"container": "web", "state": "exited", "restart_count": 1, "exit_code": 1, "ports": []int{}},
				"lines":  []string{"it said " + testSaved, "exit 1"}}}
	}
	createImagePutRaw(t, aw, `{"kind":"service","image":"ghcr.io/acme/web:12","env_sets":["vault"]}`)
	d := aw.card(t, "prepare_deploy", aw.input("web", ""))
	if got := aw.wantDone(t, d.ID, "failed", "rolled_back"); strings.Contains(got.Detail, testSaved) || strings.Contains(got.Detail, "\n") {
		t.Errorf("detail %q", got.Detail)
	}
}

func createImagePutRaw(t *testing.T, aw *actionWorld, spec string) {
	t.Helper()
	status, env, raw := pkCall(t, aw.world, aw.tok, http.MethodPut, "/v1/projects/"+aw.project+"/catalog/web", `{"kind":"image","spec":`+spec+`}`)
	if status != http.StatusOK || env.Code != "ok" {
		t.Fatal(raw)
	}
}

func TestAssistantPrepareRefusals(t *testing.T) {
	aw := newActionWorld(t, "on")
	for name, c := range map[string]struct {
		tool, input string
		want        error
	}{
		"another repository":  {"prepare_image_version", aw.input("web", `,"version":"evil.example.com/web:1"`), errAssistantVersion},
		"an at sign":          {"prepare_image_version", aw.input("web", `,"version":"1.3@sha256:00"`), errAssistantVersion},
		"no version":          {"prepare_image_version", aw.input("web", ""), errAssistantVersion},
		"the same version":    {"prepare_image_version", aw.input("web", `,"version":"1.2"`), errAssistantSame},
		"a program's version": {"prepare_image_version", aw.input("job", `,"version":"2"`), errAssistantProgram},
		"a program's deploy":  {"prepare_deploy", aw.input("job", ""), errAssistantProgram},
		"no such entry":       {"prepare_stop", aw.input("none", ""), errAssistantMissing},
		"no such deploy":      {"prepare_rollback", aw.input("web", `,"deploy_id":"`+uuid.NewString()+`"`), errAssistantMissing},
		"another project":     {"prepare_stop", strings.Replace(aw.input("web", ""), aw.project, uuid.NewString(), 1), errAssistantMissing},
	} {
		if _, err := aw.use(t, aw.turn, c.tool, c.input); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	// A person whose role does not allow it gets no card, and the trail says who.
	member := aw.turnOf(t, aw.viewer)
	member.mayPrepare = true
	if _, err := aw.use(t, member, "prepare_stop", aw.input("job", "")); !errors.Is(err, errAssistantRole) {
		t.Errorf("a viewer: %v", err)
	}
	if rows := auditRows(t, aw.world, aw.sc.project.ID); rows[0].Decision != audit.DecisionDenied || rows[0].Via != audit.ViaAssistant {
		t.Errorf("the refusal: %+v", rows[0])
	}
	// One card in an answer, and a day's worth of them.
	aw.card(t, "prepare_stop", aw.input("web", ""))
	if _, err := aw.use(t, aw.turn, "prepare_stop", aw.input("web", "")); !errors.Is(err, errAssistantOneCard) {
		t.Errorf("a second card: %v", err)
	}
	for range testPersonChanges - 1 {
		aw.card(t, "prepare_stop", aw.input("web", ""))
	}
	aw.turn.prepared = false
	if _, err := aw.use(t, aw.turn, "prepare_stop", aw.input("web", "")); !errors.Is(err, errAssistantChanges) {
		t.Errorf("past the day's limit: %v", err)
	}
	if aw.tasks.count() != 2 {
		t.Errorf("%d tasks", aw.tasks.count())
	}
}

// The assistant may plan on a protected project. Only the person's own passkey
// check lets the change through (D9).
func TestAssistantChangesAProtectedProject(t *testing.T) {
	aw := newActionWorld(t, "on")
	early := aw.card(t, "prepare_stop", aw.input("web", ""))
	phone := passkeytest.New(testConsoleOrigin)
	addPasskey(t, aw.world, aw.tok, phone, "Phone")
	if _, err := aw.mem.SetProjectProtected(t.Context(), aw.sc.project.ID, true, aw.now); err != nil {
		t.Fatal(err)
	}
	// Turning it on takes back what was waiting.
	if status, _, a, raw := aw.press(t, aw.tok, "confirm", early.ID); status != http.StatusConflict || a.State != "withdrawn" {
		t.Fatalf("a card from before: %d %s", status, raw)
	}
	a := aw.card(t, "prepare_stop", aw.input("web", ""))
	if !aw.srv.actionView(context.Background(), a).Passkey {
		t.Error("the card does not say that it asks for the passkey")
	}
	other := aw.token(aw.person.ID)
	if status, code, _, raw := aw.press(t, other, "confirm", a.ID); status != http.StatusForbidden || code != "step_up_required" {
		t.Fatalf("without a check: %d %s", status, raw)
	}
	if aw.tasks.count() != 2 {
		t.Fatal("it ran without the passkey")
	}
	status, env := passkeyCheck(t, aw.world, other, phone)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	aw.tok = other
	aw.wantDone(t, a.ID, "done", "succeeded")
}

func TestWhoTheAssistantPreparesFor(t *testing.T) {
	aw := newActionWorld(t, "on")
	a := aw.card(t, "prepare_stop", aw.input("web", ""))
	has := func() bool {
		return slices.ContainsFunc(aw.newTurn(t).toolList(), func(name string) bool { return strings.HasPrefix(name, "prepare_") })
	}
	save := func(v string) {
		t.Helper()
		aw.srv.Assistant.actions = ""
		sealed, err := aw.srv.Secrets.Seal(t.Context(), seal.ServerSettingAAD(config.AssistantActionsName), []byte(v))
		if err != nil {
			t.Fatal(err)
		}
		if err := aw.mem.SaveServerSettings(t.Context(), map[string]seal.Sealed{config.AssistantActionsName: sealed}, aw.owner.ID, aw.at); err != nil {
			t.Fatal(err)
		}
	}
	me := func() bool {
		_, _, raw := pkCall(t, aw.world, aw.tok, http.MethodGet, "/v1/me", "")
		return strings.Contains(raw, `"actions":true`)
	}
	if !has() || !me() {
		t.Error("on: no tools, or /v1/me does not say so")
	}
	aw.srv.Assistant.actions = ""
	if has() || me() {
		t.Error("nothing set: the tools are there")
	}
	if status, code, _, raw := aw.press(t, aw.tok, "confirm", a.ID); status != http.StatusForbidden || code != "forbidden" {
		t.Errorf("confirm while off: %d %s", status, raw)
	}
	// Saved in the console: in effect at once.
	save("on")
	if !has() {
		t.Error("saved on: no tools")
	}
	save("owner") // the person does not own the server
	if has() {
		t.Error("saved owner: another person has the tools")
	}
	save("something")
	if has() {
		t.Error("a value that cannot be read turns it on")
	}
	save("on")
	aw.srv.Assistant.actions = "off"
	if has() {
		t.Error("the host's off does not win")
	}
	if status, _, _, raw := aw.press(t, aw.tok, "cancel", a.ID); status != http.StatusNoContent {
		t.Errorf("cancel while off: %d %s", status, raw)
	}
	if aw.tasks.count() != 2 {
		t.Error("something ran")
	}
}

func (t *assistantTurn) toolList() []string {
	var out []string
	for _, tool := range t.tools() {
		out = append(out, tool.Name)
	}
	return out
}

// A whole turn: the card is on the page with what the server says, the model
// learns nothing more, and a log line with an order in it prepares nothing.
func TestAssistantCardInATurn(t *testing.T) {
	aw := newActionWorld(t, "on")
	chat := uuid.NewString()
	aw.claude.script(claudeStream(say{text: "I prepared stopping web."}, say{tool: "prepare_stop", input: aw.input("web", "")}))
	out := aw.mustAsk(t, chat, "Stop web please")
	if !strings.Contains(out, `"level":"interrupts"`) || !strings.Contains(out, `"state":"waiting"`) || strings.Contains(out, "confirmation") {
		t.Errorf("the page gets %s", out)
	}
	if n := len(aw.claude.requests()); n != 1 {
		t.Errorf("%d model calls: the card ends the answer", n)
	}
	stored := aw.chatOf(t, chat, 2)[1]
	if !strings.Contains(stored.Text, "[Card ") || strings.Contains(string(stored.Parts), "plan") {
		t.Errorf("kept %q %s", stored.Text, stored.Parts)
	}
	aw.claude.script(claudeStream(say{text: "You have not decided yet."}))
	aw.mustAsk(t, chat, "Did it stop?")
	if sent := aw.claude.requests()[1]; !strings.Contains(sent, "The person has not decided. Nothing has changed.") {
		t.Errorf("the next turn reads %s", sent)
	}
	if aw.tasks.count() != 2 {
		t.Error("something ran")
	}
}

// Whatever a route's wrapper refuses to an AI app, dispatch refuses too.
func TestAssistantDispatchesOnlyWhatAnAIAppMay(t *testing.T) {
	aw := newAssistantWorld(t, nil)
	turn := aw.turnOf(t, aw.person)
	refused := 0
	for _, rt := range contractRoutes() {
		method, _, _ := strings.Cut(rt.pattern, " ")
		if !rt.public && !rt.refusesAgent(method) {
			continue
		}
		refused++
		if _, _, err := turn.dispatch(aw.as(t.Context(), turn.p), "", rt.pattern, nil, nil, nil); !errors.Is(err, errAssistantDenied) {
			t.Errorf("%s: %v", rt.pattern, err)
		}
	}
	if refused < 50 {
		t.Errorf("only %d routes refused", refused)
	}
	for _, spec := range assistantPrepares() {
		if !strings.HasPrefix(spec.name, "prepare_") && !strings.HasPrefix(spec.name, "request_") {
			t.Errorf("%s does not say that it only prepares or asks", spec.name)
		}
	}
}

// TestAgentKindIsAskedInOnePlace keeps every rule for AI apps true for the
// assistant: code that asks whether a session is an agent's uses agentKind.
func TestAgentKindIsAskedInOnePlace(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]int{
		"server.go":            4, // agentKind and viaKind
		"protected.go":         2, // an unlock belongs to a connection, and planning is the assistant's
		"assistant_tools.go":   1, // makes the session
		"assistant_actions.go": 0,
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(string(raw), "store.KindDelegated") + strings.Count(string(raw), "store.KindAssistant"); n > allowed[f] {
			t.Errorf("%s names an agent's session kind %d times, %d allowed: use agentKind", f, n, allowed[f])
		}
	}
}
