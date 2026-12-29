package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/passkey/passkeytest"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Passkeys and reveal again (api-v1 v1.81, spec docs/spec-secret-reveal.md,
// fallback mode).

// pkWorld is a world with secrets, passkeys on and a clock tests can move.
type pkWorld struct {
	*world
	mu sync.Mutex // the sweeps read the clock while a test moves it
	at time.Time
}

func newPKWorld(t *testing.T) *pkWorld {
	t.Helper()
	w := newWorld(t)
	w.srv.Secrets = testBox(t)
	w.srv.ConsoleOrigin = testConsoleOrigin
	pw := &pkWorld{world: w, at: w.now}
	w.srv.Now = func() time.Time { pw.mu.Lock(); defer pw.mu.Unlock(); return pw.at }
	return pw
}

func (pw *pkWorld) advance(d time.Duration) { pw.mu.Lock(); defer pw.mu.Unlock(); pw.at = pw.at.Add(d) }

// pkCall is a call whose answer may be an empty 204.
func pkCall(t *testing.T, w *world, tok, method, path, body string) (int, envelope, string) {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, w.http.URL+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	res, err := w.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	var env envelope
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatalf("%s", raw)
		}
	}
	if res.StatusCode == http.StatusTooManyRequests && res.Header.Get("Retry-After") == "" {
		t.Fatal("429 without Retry-After")
	}
	return res.StatusCode, env, string(raw)
}

func optionsOf(t *testing.T, raw string) []byte {
	t.Helper()
	var body struct {
		Payload struct {
			Options json.RawMessage `json:"options"`
		} `json:"payload"`
	}
	if err := json.Unmarshal([]byte(raw), &body); err != nil || len(body.Payload.Options) == 0 {
		t.Fatalf("no options: %s", raw)
	}
	return body.Payload.Options
}

func credentialJSON(answer []byte) string {
	return `{"credential":` + string(answer) + `}`
}

// addPasskey registers a through the API on tok's session and returns the id.
func addPasskey(t *testing.T, w *world, tok string, a *passkeytest.Authenticator, name string) string {
	t.Helper()
	status, env, raw := pkCall(t, w, tok, http.MethodPost, "/v1/me/passkeys/register/begin", `{"name":"`+name+`"}`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	status, env, raw = pkCall(t, w, tok, http.MethodPost, "/v1/me/passkeys/register/finish", credentialJSON(a.Register(optionsOf(t, raw))))
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	id, _ := objectPayload(t, env)["id"].(string)
	if id == "" {
		t.Fatalf("no id: %s", raw)
	}
	return id
}

// promptAnswer asks for the prompt of one step on the caller's account and
// answers it with a (api-v1 v1.103).
func promptAnswer(t *testing.T, w *world, tok string, a *passkeytest.Authenticator, action, target string) string {
	t.Helper()
	status, env, raw := pkCall(t, w, tok, http.MethodPost, "/v1/me/passkey-prompt", `{"action":"`+action+`","target":"`+target+`"}`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	return string(a.Assert(optionsOf(t, raw)))
}

// addFurther registers a on tok's session, which already has the passkey of has.
func addFurther(t *testing.T, w *world, tok string, has, a *passkeytest.Authenticator, name string) string {
	t.Helper()
	status, env, raw := pkCall(t, w, tok, http.MethodPost, "/v1/me/passkeys/register/begin",
		`{"name":"`+name+`","credential":`+promptAnswer(t, w, tok, has, "add_passkey", "")+`}`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	status, env, raw = pkCall(t, w, tok, http.MethodPost, "/v1/me/passkeys/register/finish", credentialJSON(a.Register(optionsOf(t, raw))))
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	id, _ := objectPayload(t, env)["id"].(string)
	if id == "" {
		t.Fatalf("no id: %s", raw)
	}
	return id
}

// passkeyCheck runs a check with a on tok's session.
func passkeyCheck(t *testing.T, w *world, tok string, a *passkeytest.Authenticator) (int, envelope) {
	t.Helper()
	status, env, raw := pkCall(t, w, tok, http.MethodPost, "/v1/me/passkey-check/begin", "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	status, env, _ = pkCall(t, w, tok, http.MethodPost, "/v1/me/passkey-check/finish", credentialJSON(a.Assert(optionsOf(t, raw))))
	return status, env
}

func passkeyList(t *testing.T, w *world, tok string) map[string]any {
	t.Helper()
	status, env, _ := pkCall(t, w, tok, http.MethodGet, "/v1/me/passkeys", "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	return objectPayload(t, env)
}

func refusedReasons(rows []store.AuditEntry) []string {
	var out []string
	for _, row := range rows {
		if row.Action != audit.ActionEnvSetKeyRevealRefused {
			continue
		}
		var d struct {
			Reason string `json:"reason"`
		}
		_ = json.Unmarshal(row.Detail, &d)
		out = append(out, d.Reason)
	}
	return out
}

func TestRevealAgain(t *testing.T) {
	pw := newPKWorld(t)
	w := pw.world
	logs := captureLog(w)
	ctx := context.Background()
	owner := w.user("owner@ex.com", "Owner")
	admin := w.user("a@ex.com", "A")
	viewer := w.user("v@ex.com", "V")
	sc := w.scene(owner, admin, viewer, w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	orgAdmin := w.user("oa@ex.com", "OrgAdmin")
	if _, err := seedOrgMember(ctx, w.mem, sc.project.OrgID, orgAdmin.ID, store.OrgRoleAdmin, owner.ID, w.now); err != nil {
		t.Fatal(err)
	}
	tok := w.token(owner.ID)
	project := sc.project.ID.String()
	const typed = "typed-marker-value-7Qx9"
	putKey(t, w, tok, project, "svc", "TOKEN", typed, nil)
	f := false
	putKey(t, w, tok, project, "svc", "HOST", "db.internal", &f)

	// No passkey yet: refused with step_up_required, audited.
	status, _, env, raw := revealRaw(t, w, tok, project, "svc", "TOKEN")
	mustHTTP(t, status, env, http.StatusForbidden, "step_up_required", stepUpMsg)
	if strings.Contains(raw, typed) {
		t.Fatal("refusal carried the value")
	}

	// The first passkey needs only the session (fallback mode); finishing
	// it counts as a check, so the value shows at once.
	phone := passkeytest.New(testConsoleOrigin)
	pkID := addPasskey(t, w, tok, phone, "Phone")
	if got := reveal(t, w, tok, project, "svc", "TOKEN"); got != typed {
		t.Fatalf("reveal again %q", got)
	}
	// Again, still within the check: nothing stored changed.
	if got := reveal(t, w, tok, project, "svc", "TOKEN"); got != typed {
		t.Fatalf("second reveal %q", got)
	}
	var found bool
	for _, row := range auditRows(t, w, sc.project.ID) {
		if row.Action != audit.ActionEnvSetKeyReveal {
			continue
		}
		var d map[string]any
		_ = json.Unmarshal(row.Detail, &d)
		if d["again"] == true && d["passkey"] == pkID && d["set"] == "svc" && d["key"] == "TOKEN" {
			found = true
		}
	}
	if !found {
		t.Fatal("no reveal-again audit row with the passkey")
	}

	// A plain key and an unknown key.
	status, _, env, _ = revealRaw(t, w, tok, project, "svc", "HOST")
	mustHTTP(t, status, env, http.StatusConflict, "conflict", noSecretMsg("HOST"))
	status, _, env, _ = revealRaw(t, w, tok, project, "svc", "NOPE")
	mustHTTP(t, status, env, http.StatusNotFound, "not_found", "not found")

	// The check belongs to its session: another console session of the
	// same person must check again.
	other := w.token(owner.ID)
	status, _, env, _ = revealRaw(t, w, other, project, "svc", "TOKEN")
	mustHTTP(t, status, env, http.StatusForbidden, "step_up_required", stepUpMsg)

	// It lasts 5 minutes.
	pw.advance(5 * time.Minute)
	status, _, env, _ = revealRaw(t, w, tok, project, "svc", "TOKEN")
	mustHTTP(t, status, env, http.StatusForbidden, "step_up_required", stepUpMsg)
	status, env = passkeyCheck(t, w, tok, phone)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if got := reveal(t, w, tok, project, "svc", "TOKEN"); got != typed {
		t.Fatalf("after check %q", got)
	}

	// Roles: a viewer is refused before anything (CapMembers); an org admin
	// with no project role is refused for the role (D2) and audited; a
	// project admin without a check needs one; MCP never reveals.
	status, _, env, _ = revealRaw(t, w, w.token(viewer.ID), project, "svc", "TOKEN")
	mustHTTP(t, status, env, http.StatusForbidden, "forbidden", "forbidden")
	status, _, env, _ = revealRaw(t, w, w.token(orgAdmin.ID), project, "svc", "TOKEN")
	mustHTTP(t, status, env, http.StatusForbidden, "forbidden", "only a project owner or admin can show a saved value")
	status, _, env, _ = revealRaw(t, w, w.token(admin.ID), project, "svc", "TOKEN")
	mustHTTP(t, status, env, http.StatusForbidden, "step_up_required", stepUpMsg)
	status, _, env, _ = revealRaw(t, w, tokenKind(t, w, owner.ID, store.KindDelegated), project, "svc", "TOKEN")
	mustHTTP(t, status, env, http.StatusForbidden, "forbidden", "forbidden")

	// 30 reveals per person per 10 minutes: this window already has 3.
	for i := 0; i < 27; i++ {
		reveal(t, w, tok, project, "svc", "TOKEN")
	}
	status, _, env, _ = revealRaw(t, w, tok, project, "svc", "TOKEN")
	mustHTTP(t, status, env, http.StatusTooManyRequests, "rate_limited", "rate limited")

	reasons := strings.Join(refusedReasons(w.mem.AllAudits()), ",")
	if reasons != "step_up,step_up,step_up,role,step_up,rate" {
		t.Fatalf("refusal reasons %s", reasons)
	}
	// The value is in no log line and no audit detail.
	if strings.Contains(logs.String(), typed) {
		t.Fatal("value in the log")
	}
	for _, row := range w.mem.AllAudits() {
		if strings.Contains(string(row.Detail), typed) {
			t.Fatalf("value in audit %s", row.Action)
		}
	}
}

func TestRevealAgainPrivateKey(t *testing.T) {
	w, sc, tok, _ := refsWorld(t, allowImages())
	w.srv.ConsoleOrigin = testConsoleOrigin
	createImage(t, w, tok, sc.project.ID, "web", `{"kind":"service","image":"nginx","secret_env":{"KEY":{"generate":{"kind":"hex"}}}}`)
	path := catalogItem(sc.project.ID, "web") + "/private-keys/KEY/reveal"
	status, env, raw := mustCall(t, w, tok, http.MethodPost, path, "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	first, _ := objectPayload(t, env)["value"].(string)
	status, env, _ = mustCall(t, w, tok, http.MethodPost, path, "")
	mustHTTP(t, status, env, http.StatusForbidden, "step_up_required", stepUpMsg)
	addPasskey(t, w, tok, passkeytest.New(testConsoleOrigin), "Laptop")
	status, env, raw = mustCall(t, w, tok, http.MethodPost, path, "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if again, _ := objectPayload(t, env)["value"].(string); again != first || len(again) != 64 {
		t.Fatalf("private reveal again %s", raw)
	}
}

func TestPasskeyAddRemoveRules(t *testing.T) {
	pw := newPKWorld(t)
	w := pw.world
	owner := w.user("owner@ex.com", "Owner")
	stranger := w.user("x@ex.com", "X")
	tok := w.token(owner.ID)
	other := w.token(owner.ID)

	list := passkeyList(t, w, tok)
	if list["can_add"] != "now" || list["checked_until"] != nil || len(list["passkeys"].([]any)) != 0 || list["removal"] != nil {
		t.Fatalf("empty list %v", list)
	}
	phone := passkeytest.New(testConsoleOrigin)
	id := addPasskey(t, w, tok, phone, "  Phone  ")
	list = passkeyList(t, w, tok)
	keys := list["passkeys"].([]any)
	if len(keys) != 1 || keys[0].(map[string]any)["name"] != "Phone" || list["checked_until"] == nil {
		t.Fatalf("after add %v", list)
	}

	// A second passkey from a session with no check is refused at begin.
	status, env, _ := pkCall(t, w, other, http.MethodPost, "/v1/me/passkeys/register/begin", `{"name":"Laptop"}`)
	mustHTTP(t, status, env, http.StatusForbidden, "step_up_required", "confirm with a passkey you already have to add another")
	if got := passkeyList(t, w, other)["can_add"]; got != "check" {
		t.Fatalf("can_add %v", got)
	}
	// The five-minute check does not count: tok has one from its own add.
	status, env, _ = pkCall(t, w, tok, http.MethodPost, "/v1/me/passkeys/register/begin", `{"name":"Laptop"}`)
	mustHTTP(t, status, env, http.StatusForbidden, "step_up_required", "confirm with a passkey you already have to add another")
	// A finish with no begin behind it is refused.
	third := w.token(owner.ID)
	status, env, _ = pkCall(t, w, other, http.MethodPost, "/v1/me/passkeys/register/finish", credentialJSON(passkeytest.New(testConsoleOrigin).Register([]byte(`{"challenge":"AAAAAAAAAAAAAAAAAAAAAA","user":{"id":"AA"}}`))))
	mustHTTP(t, status, env, http.StatusForbidden, "forbidden", "the passkey could not be added")

	// A bad name.
	status, env, _ = pkCall(t, w, tok, http.MethodPost, "/v1/me/passkeys/register/begin", `{"name":"`+strings.Repeat("n", 41)+`"}`)
	mustHTTP(t, status, env, http.StatusBadRequest, "bad_request", "name must be 1 to 40 characters")

	// With the prompt answered, more are added, up to 10.
	for i := 0; i < 9; i++ {
		addFurther(t, w, other, phone, passkeytest.New(testConsoleOrigin), "Key")
		pw.advance(20 * time.Second) // stay under 10 begins a minute
	}
	status, env, _ = pkCall(t, w, other, http.MethodPost, "/v1/me/passkeys/register/begin", `{}`)
	mustHTTP(t, status, env, http.StatusConflict, "conflict", "you have 10 passkeys; remove one first")

	// Remove needs its own prompt; another user's passkey is not found, even with it.
	status, env, _ = pkCall(t, w, third, http.MethodDelete, "/v1/me/passkeys/"+id, "")
	mustHTTP(t, status, env, http.StatusForbidden, "step_up_required", "confirm with your passkey to remove one")
	strangerTok := w.token(stranger.ID)
	theirs := passkeytest.New(testConsoleOrigin)
	addPasskey(t, w, strangerTok, theirs, "Theirs")
	drop := func(tok string, a *passkeytest.Authenticator, prompted, id string) (int, envelope) {
		t.Helper()
		status, env, _ := pkCall(t, w, tok, http.MethodDelete, "/v1/me/passkeys/"+id, credentialJSON([]byte(promptAnswer(t, w, tok, a, "remove_passkey", prompted))))
		return status, env
	}
	status, env = drop(strangerTok, theirs, id, id)
	mustHTTP(t, status, env, http.StatusNotFound, "not_found", "not found")
	missing := uuid.NewString()
	status, env = drop(other, phone, missing, missing)
	mustHTTP(t, status, env, http.StatusNotFound, "not_found", "not found")
	// The answer is for one passkey: it does not remove another.
	status, env = drop(other, phone, missing, id)
	mustHTTP(t, status, env, http.StatusForbidden, "forbidden", "the passkey check failed")
	status, _ = drop(other, phone, id, id)
	if status != http.StatusNoContent {
		t.Fatalf("delete %d", status)
	}

	// A failed check: the deleted passkey no longer works, and it is audited.
	status, env = passkeyCheck(t, w, third, phone)
	mustHTTP(t, status, env, http.StatusForbidden, "forbidden", "the passkey check failed")

	// Events: adds, the remove and the two failed checks, never a good check.
	list = passkeyList(t, w, tok)
	var actions []string
	for _, e := range list["events"].([]any) {
		actions = append(actions, e.(map[string]any)["action"].(string))
	}
	got := strings.Join(actions, ",")
	if !strings.HasPrefix(got, "passkey.check,passkey.remove,passkey.check,passkey.add") || strings.Count(got, "passkey.add") != 10 {
		t.Fatalf("events %s", got)
	}
	// The bell: one notice per add and the remove, read from audit rows, so
	// the removed passkey keeps its added notice.
	status, env, _ = pkCall(t, w, tok, http.MethodGet, "/v1/me/notifications", "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	kinds := map[string]int{}
	for _, it := range objectPayload(t, env)["items"].([]any) {
		kinds[it.(map[string]any)["kind"].(string)]++
	}
	if kinds["passkey_removed"] != 1 || kinds["passkey_added"] < 5 {
		t.Fatalf("bell kinds %v", kinds)
	}
	// After 7 days the notices are gone; the events stay for 30.
	pw.advance(8 * 24 * time.Hour)
	status, env, _ = pkCall(t, w, tok, http.MethodGet, "/v1/me/notifications", "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	for _, it := range objectPayload(t, env)["items"].([]any) {
		if strings.HasPrefix(it.(map[string]any)["kind"].(string), "passkey") {
			t.Fatalf("old notice %v", it)
		}
	}
}

func TestPasskeyRemovalHold(t *testing.T) {
	pw := newPKWorld(t)
	w := pw.world
	owner := w.user("owner@ex.com", "Owner")
	tok := w.token(owner.ID)
	other := w.token(owner.ID)

	status, env, _ := pkCall(t, w, tok, http.MethodPost, "/v1/me/passkeys/removal", "")
	mustHTTP(t, status, env, http.StatusConflict, "conflict", "you have no passkeys")
	phone := passkeytest.New(testConsoleOrigin)
	addPasskey(t, w, tok, phone, "Phone")
	// A clock with nanoseconds, as in production: Postgres keeps microseconds
	// (review of PR 167, high 1: the request row was never audited).
	pw.advance(123 * time.Nanosecond)
	countAudit := func(action string) int {
		n := 0
		for _, row := range w.mem.AllAudits() {
			if row.Action == action {
				n++
			}
		}
		return n
	}

	// Lost every passkey: ask from a session with no check.
	status, env, _ = pkCall(t, w, other, http.MethodPost, "/v1/me/passkeys/removal", "")
	mustHTTP(t, status, env, http.StatusAccepted, "ok", "ok")
	effective := objectPayload(t, env)["effective_at"]
	pw.advance(time.Hour)
	status, env, _ = pkCall(t, w, other, http.MethodPost, "/v1/me/passkeys/removal", "")
	mustHTTP(t, status, env, http.StatusAccepted, "ok", "ok")
	if objectPayload(t, env)["effective_at"] != effective {
		t.Fatal("a second request moved the time")
	}
	if n := countAudit(audit.ActionPasskeyRemovalRequested); n != 1 {
		t.Fatalf("removal_requested rows %d, want 1 for two calls", n)
	}
	// The bell pins it and it cannot be marked read away.
	status, env, _ = pkCall(t, w, other, http.MethodPost, "/v1/me/notifications/read", `{"all":true}`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	status, env, _ = pkCall(t, w, other, http.MethodGet, "/v1/me/notifications", "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	items := objectPayload(t, env)["items"].([]any)
	first := items[0].(map[string]any)
	if first["kind"] != "passkey_removal_pending" || first["read"] != false {
		t.Fatalf("bell %v", items)
	}
	// Until due, the passkey still works.
	status, env = passkeyCheck(t, w, other, phone)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	// A check does not cancel the hold; Cancel does, from any session.
	if passkeyList(t, w, tok)["removal"] == nil {
		t.Fatal("check cancelled the hold")
	}
	third := w.token(owner.ID)
	status, _, _ = pkCall(t, w, third, http.MethodDelete, "/v1/me/passkeys/removal", "")
	if status != http.StatusNoContent {
		t.Fatalf("cancel %d", status)
	}
	status, env, _ = pkCall(t, w, third, http.MethodDelete, "/v1/me/passkeys/removal", "")
	mustHTTP(t, status, env, http.StatusNotFound, "not_found", "not found")
	if n := countAudit(audit.ActionPasskeyRemovalCancelled); n != 1 {
		t.Fatalf("removal_cancelled rows %d, want 1", n)
	}

	// Ask again; at 24 hours less a second nothing happens, at 24 hours the
	// passkeys go, audited as held, and the session's check with them.
	status, env, _ = pkCall(t, w, other, http.MethodPost, "/v1/me/passkeys/removal", "")
	mustHTTP(t, status, env, http.StatusAccepted, "ok", "ok")
	pw.advance(24*time.Hour - time.Second)
	w.srv.SweepPasskeys(context.Background())
	if len(passkeyList(t, w, tok)["passkeys"].([]any)) != 1 {
		t.Fatal("removed early")
	}
	pw.advance(time.Second)
	w.srv.SweepPasskeys(context.Background())
	list := passkeyList(t, w, tok)
	if len(list["passkeys"].([]any)) != 0 || list["removal"] != nil || list["can_add"] != "now" {
		t.Fatalf("after hold %v", list)
	}
	var held int
	for _, row := range w.mem.AllAudits() {
		if row.Action == audit.ActionPasskeyRemove && strings.Contains(string(row.Detail), `"held":true`) {
			held++
		}
	}
	if held != 1 {
		t.Fatalf("held rows %d", held)
	}
	if n := countAudit(audit.ActionPasskeyRemovalRequested); n != 2 {
		t.Fatalf("removal_requested rows %d, want 2", n)
	}
}

// A pending removal ends with the last passkey, so a passkey added later is
// never caught by the old hold (review of PR 167, low 1).
func TestPasskeyRemovalEndsWithLastPasskey(t *testing.T) {
	pw := newPKWorld(t)
	w := pw.world
	owner := w.user("owner@ex.com", "Owner")
	tok := w.token(owner.ID)
	phone := passkeytest.New(testConsoleOrigin)
	addPasskey(t, w, tok, phone, "Phone")
	status, env, _ := pkCall(t, w, tok, http.MethodPost, "/v1/me/passkeys/removal", "")
	mustHTTP(t, status, env, http.StatusAccepted, "ok", "ok")
	id := passkeyList(t, w, tok)["passkeys"].([]any)[0].(map[string]any)["id"].(string)
	status, _, _ = pkCall(t, w, tok, http.MethodDelete, "/v1/me/passkeys/"+id, credentialJSON([]byte(promptAnswer(t, w, tok, phone, "remove_passkey", id))))
	if status != http.StatusNoContent {
		t.Fatalf("delete %d", status)
	}
	if passkeyList(t, w, tok)["removal"] != nil {
		t.Fatal("removal kept after the last passkey went")
	}
	addPasskey(t, w, tok, passkeytest.New(testConsoleOrigin), "Laptop")
	pw.advance(25 * time.Hour)
	w.srv.SweepPasskeys(context.Background())
	if len(passkeyList(t, w, tok)["passkeys"].([]any)) != 1 {
		t.Fatal("the old hold removed a new passkey")
	}
}

func TestSignOutEverywhere(t *testing.T) {
	pw := newPKWorld(t)
	w := pw.world
	owner := w.user("owner@ex.com", "Owner")
	tok := w.token(owner.ID)
	other := w.token(owner.ID)
	mcp := tokenKind(t, w, owner.ID, store.KindDelegated)
	addPasskey(t, w, tok, passkeytest.New(testConsoleOrigin), "Phone")
	status, _, _ := pkCall(t, w, other, http.MethodPost, "/v1/me/sessions/signout-all", "")
	if status != http.StatusNoContent {
		t.Fatalf("signout-all %d", status)
	}
	for _, tk := range []string{tok, other} {
		status, env, _ := pkCall(t, w, tk, http.MethodGet, "/v1/me", "")
		mustHTTP(t, status, env, http.StatusUnauthorized, "unauthorized", "unauthorized")
	}
	status, env, _ := pkCall(t, w, mcp, http.MethodGet, "/v1/me", "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if countAction(w.mem.AllAudits(), audit.ActionSessionSignOutAll) != 1 {
		t.Fatal("not audited")
	}
}

func TestEnvKeysCanReveal(t *testing.T) {
	pw := newPKWorld(t)
	w := pw.world
	ctx := context.Background()
	owner := w.user("owner@ex.com", "Owner")
	sc := w.scene(owner, w.user("a@ex.com", "A"), w.user("v@ex.com", "V"), w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	orgAdmin := w.user("oa@ex.com", "OrgAdmin")
	if _, err := seedOrgMember(ctx, w.mem, sc.project.OrgID, orgAdmin.ID, store.OrgRoleAdmin, owner.ID, w.now); err != nil {
		t.Fatal(err)
	}
	tok := w.token(owner.ID)
	project := sc.project.ID.String()
	f := false
	putKey(t, w, tok, project, "svc", "TYPED", "typed-value", nil)
	putKey(t, w, tok, project, "svc", "PLAIN", "plain", &f)
	genKey(t, w, tok, project, "svc", "GEN", `{"kind":"hex"}`)

	flags := func(tk string) map[string]any {
		t.Helper()
		status, env, _ := pkCall(t, w, tk, http.MethodGet, envPath(project, "svc"), "")
		mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
		out := map[string]any{}
		for _, k := range objectPayload(t, env)["keys"].([]any) {
			m := k.(map[string]any)
			out[m["key"].(string)] = m["can_reveal"]
		}
		return out
	}
	if got := flags(tok); got["TYPED"] != true || got["PLAIN"] != false || got["GEN"] != true {
		t.Fatalf("owner %v", got)
	}
	// An org admin may show a pending value once, never a saved one again.
	if got := flags(w.token(orgAdmin.ID)); got["TYPED"] != false || got["GEN"] != true {
		t.Fatalf("org admin %v", got)
	}
	// Delegated reads never carry the flag.
	status, env, raw := pkCall(t, w, tokenKind(t, w, owner.ID, store.KindDelegated), http.MethodGet, envPath(project, "svc"), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if strings.Contains(raw, "can_reveal") {
		t.Fatalf("delegated read %s", raw)
	}
}

func TestPasskeysNeedConsoleOrigin(t *testing.T) {
	w := newWorld(t)
	owner := w.user("owner@ex.com", "Owner")
	status, env, _ := pkCall(t, w, w.token(owner.ID), http.MethodGet, "/v1/me/passkeys", "")
	mustHTTP(t, status, env, http.StatusServiceUnavailable, "unavailable", "passkeys need BOT_API_CONSOLE_ORIGIN")
}
