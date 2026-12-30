package tools

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// Requests for several values on one link (api-v1 v1.147, DD 1r1b).

func pairArgs(more map[string]any) map[string]any {
	args := map[string]any{"project_id": vrProject, "set": "r2", "values": []any{
		map[string]any{"key": "S3_ACCESS_KEY_ID", "plain": true},
		map[string]any{"key": "S3_SECRET_ACCESS_KEY"},
	}}
	for k, v := range more {
		args[k] = v
	}
	return args
}

func TestRequestEnvValuesOneLink(t *testing.T) {
	cs, seen := vrSession(t, nil, createdReply)
	res, text, out := callVR(t, cs, "request_env_value", pairArgs(map[string]any{"reason": "storage"}))
	if res.IsError || out["url"] != vrURL || !strings.HasPrefix(text, vrURL+"\n") || len(seen()) != 1 {
		t.Fatalf("%v %s", out, text)
	}
	body, path := seen()[0].Body, seen()[0].Path
	if want := `{"reason":"storage","values":[{"key":"S3_ACCESS_KEY_ID","plain":true},{"key":"S3_SECRET_ACCESS_KEY"}]}`; body != want || !strings.HasSuffix(path, "/env-sets/r2/value-requests") {
		t.Fatalf("%s %s", path, body)
	}
	for _, part := range []string{"S3_ACCESS_KEY_ID, S3_SECRET_ACCESS_KEY in env set r2", "S3_ACCESS_KEY_ID will be saved as readable text in env set r2"} {
		if !strings.Contains(text, part) {
			t.Errorf("no %q in %s", part, text)
		}
	}
	// For an entry, one of them generated.
	args := pairArgs(map[string]any{"entry": "web", "values": []any{
		map[string]any{"key": "APP_ID", "plain": true}, map[string]any{"key": "HOOK", "generate": map[string]any{}},
	}})
	delete(args, "set")
	_, text, _ = callVR(t, cs, "request_env_value", args)
	body, path = seen()[1].Body, seen()[1].Path
	if !strings.HasSuffix(path, "/catalog/web/value-requests") || !strings.Contains(body, `{"generate":{},"key":"HOOK"}`) && !strings.Contains(body, `{"key":"HOOK","generate":{}}`) ||
		!strings.Contains(text, "APP_ID, HOOK of entry web") || !strings.Contains(text, "HOOK opens on Generate (kind hex)") {
		t.Fatalf("%s %s %s", path, body, text)
	}
}

func TestRequestEnvValuesRefusedBeforeTheAPI(t *testing.T) {
	cs, seen := vrSession(t, nil, createdReply)
	one := func(v map[string]any) map[string]any {
		return pairArgs(map[string]any{"values": []any{map[string]any{"key": "GOOD"}, v}})
	}
	for name, c := range map[string]struct {
		args map[string]any
		want string
	}{
		"both forms":      {pairArgs(map[string]any{"key": "K"}), "give values, or key with plain or generate, not both"},
		"plain beside":    {pairArgs(map[string]any{"plain": true}), "give values, or key with plain or generate, not both"},
		"neither":         {map[string]any{"project_id": vrProject, "set": "r2"}, "key must be an env key"},
		"none":            {pairArgs(map[string]any{"values": []any{}}), "values must name at least one key"},
		"twice":           {one(map[string]any{"key": "GOOD"}), "GOOD is in values twice"},
		"bad key":         {one(map[string]any{"key": "lower"}), "key must be an env key"},
		"plain, generate": {one(map[string]any{"key": "K", "plain": true, "generate": map[string]any{}}), "K: a generated value is secret"},
		"bad kind":        {one(map[string]any{"key": "K", "generate": map[string]any{"kind": "uuid"}}), "K: generate.kind must be"},
		"a value":         {one(map[string]any{"key": "K", "value": "secret"}), ""},
	} {
		res, text, _ := callVR(t, cs, "request_env_value", c.args)
		if !res.IsError || !strings.HasPrefix(text, "bad_request") || !strings.Contains(text, c.want) {
			t.Errorf("%s: %s", name, text)
		}
	}
	if len(seen()) != 0 {
		t.Fatal("a bad call reached the API")
	}
}

func TestRequestEnvValuesAPIRefusals(t *testing.T) {
	for _, c := range []struct{ code, msg, want string }{
		{"conflict", "S3_ACCESS_KEY_ID is a secret; ask for it without plain", "conflict: S3_ACCESS_KEY_ID is a secret; ask for it without plain"},
		{"conflict", "S3_SECRET_ACCESS_KEY already has a value; edit it in the console", "conflict: S3_SECRET_ACCESS_KEY is a plain key with a value: change it with update_env_set (set r2); nothing for the person to do; ask again for the other keys without it"},
	} {
		cs, _ := vrSession(t, nil, func(*http.Request) (int, string) {
			raw, _ := json.Marshal(map[string]any{"code": c.code, "msg": c.msg, "payload": map[string]any{"key": "X"}})
			return http.StatusConflict, string(raw)
		})
		if res, text, _ := callVR(t, cs, "request_env_value", pairArgs(nil)); !res.IsError || text != c.want {
			t.Errorf("%s", text)
		}
	}
}

func TestGetEnvValueRequestSeveral(t *testing.T) {
	reply := func(place, state string) func(*http.Request) (int, string) {
		return func(*http.Request) (int, string) {
			return http.StatusOK, `{"code":"ok","msg":"ok","payload":{"request_id":"` + vrID + `","project_id":"` + vrProject + `",` + place + `,"key":"","plain":false,"generate":null,"state":"` + state + `","expires_at":"2026-11-15T10:15:00Z","created_at":"2026-11-15T10:00:00Z","values":[{"key":"S3_ACCESS_KEY_ID","plain":true,"generate":null,"value":"leak"},{"key":"S3_SECRET_ACCESS_KEY","plain":false,"generate":null}]}}`
		}
	}
	for _, c := range []struct{ place, state, want string }{
		{`"set":"r2"`, "pending", "S3_ACCESS_KEY_ID, S3_SECRET_ACCESS_KEY in env set r2: pending. The person has not saved the values yet."},
		{`"set":"","entry":"web"`, "filled", "S3_ACCESS_KEY_ID, S3_SECRET_ACCESS_KEY of entry web: filled. All of them are saved; you will not see the secret ones."},
		{`"set":"r2"`, "expired", "S3_ACCESS_KEY_ID, S3_SECRET_ACCESS_KEY in env set r2: expired without values. Ask again with request_env_value if it is still needed."},
	} {
		cs, _ := vrSession(t, nil, reply(c.place, c.state))
		res, text, out := callVR(t, cs, "get_env_value_request", map[string]any{"request_id": vrID})
		values, _ := json.Marshal(out["values"])
		if res.IsError || text != c.want || string(values) != `[{"key":"S3_ACCESS_KEY_ID","plain":true},{"key":"S3_SECRET_ACCESS_KEY","plain":false}]` || out["key"] != nil {
			t.Errorf("%s: %s %v", c.state, text, out)
		}
	}
	// Neither a place nor a bad key passes.
	for _, place := range []string{`"set":""`, `"set":"Bad Set"`} {
		cs, _ := vrSession(t, nil, reply(place, "pending"))
		if res, text, _ := callVR(t, cs, "get_env_value_request", map[string]any{"request_id": vrID}); !res.IsError {
			t.Errorf("%s: %s", place, text)
		}
	}
}

// The tools tell the agent to ask once for values that belong together.
func TestSeveralValuesAreAskedForOnce(t *testing.T) {
	cs, _ := vrSession(t, nil, createdReply)
	_, _, out := callVR(t, cs, "how_to", map[string]any{"topic": "secret_value"})
	steps, _ := json.Marshal(out)
	text := string(steps)
	if !strings.Contains(text, "one request_env_value with values") {
		t.Errorf("how_to: %s", text)
	}
	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if strings.Contains(tool.Description, "ask twice") {
			t.Errorf("%s says to ask twice", tool.Name)
		}
		if tool.Name == "request_env_value" && !strings.Contains(tool.Description, "make one call with values") {
			t.Error(tool.Description)
		}
	}
}
