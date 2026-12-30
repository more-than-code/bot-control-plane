package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const addressTemplate = "postgres://app:${PASSWORD}@${HOST}:5432/shop"

// addressFixture has a plain address, a secret one and the keys they take in.
func addressFixture(t *testing.T) (*bkFixture, string) {
	f := newBKFixture(t)
	project := f.sc.project.ID.String()
	yes, no := true, false
	for _, k := range []struct {
		key, value string
		secret     *bool
	}{
		{"HOST", "127.0.0.1", &no}, {"PLAIN_URL", addressTemplate, &no}, {"SECRET_URL", addressTemplate, &yes}, {"OTHER", "x", &no},
	} {
		if status, env, _ := putKey(t, f.world, f.tok, project, "db", k.key, k.value, k.secret); env.Code != "ok" {
			t.Fatal(status, env)
		}
	}
	return f, project
}

func (f *bkFixture) address(key, readKey string) {
	f.t.Helper()
	more := ""
	if readKey != "" {
		more = `,"read_url_ref":"db.` + readKey + `"`
	}
	status, env := f.call(f.tok, http.MethodPut, f.path("/shop"), strings.Replace(f.settings(more), "db.URL", "db."+key, 1))
	mustHTTP(f.t, status, env, http.StatusCreated, "ok", "ok")
}

// TestAgentKeepsDatabaseAddress: an agent's plan leaves the address of a saved
// database as it is; the person's own plan does not.
func TestAgentKeepsDatabaseAddress(t *testing.T) {
	for name, c := range map[string]struct {
		url, read, body, key string
	}{
		"plain address":               {"PLAIN_URL", "", `{"set":{"PLAIN_URL":"v"}`, "PLAIN_URL"},
		"key of a plain address":      {"PLAIN_URL", "", `{"set":{"HOST":"v"}`, "HOST"},
		"key of a secret address":     {"SECRET_URL", "", `{"set":{"HOST":"v"}`, "HOST"},
		"remove a plain address":      {"PLAIN_URL", "", `{"remove":["PLAIN_URL"]`, "PLAIN_URL"},
		"remove a secret address":     {"SECRET_URL", "", `{"remove":["SECRET_URL"]`, "SECRET_URL"},
		"remove a key it takes in":    {"SECRET_URL", "", `{"remove":["PASSWORD"]`, "PASSWORD"},
		"read address":                {"URL", "PLAIN_URL", `{"set":{"PLAIN_URL":"v"}`, "PLAIN_URL"},
		"key of a read address":       {"URL", "SECRET_URL", `{"set":{"HOST":"v"}`, "HOST"},
		"among keys it may change":    {"PLAIN_URL", "", `{"set":{"HOST":"v","OTHER":"y"}`, "HOST"},
		"a key of no address":         {"PLAIN_URL", "", `{"set":{"OTHER":"y"}`, ""},
		"a new key of no address":     {"PLAIN_URL", "", `{"add":[{"key":"NEW"}]`, ""},
		"make a plain address secret": {"PLAIN_URL", "", `{"make_secret":["PLAIN_URL","HOST"]`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f, project := addressFixture(t)
			body := c.body + `,"idempotency_key":"k1"}`
			path := envPath(project, "db")

			// Planned before the database is saved: refused at the confirm.
			id, _ := planOf(t, f.world, f.mcp, http.MethodPatch, path, body)
			f.address(c.url, c.read)
			status, env := f.call(f.mcp, http.MethodPost, "/v1/confirmations/"+id, confirmBody("k1"))
			if c.key == "" {
				mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
				return
			}
			want := fmt.Sprintf(msgAddressKey, "shop", c.key)
			mustHTTP(t, status, env, http.StatusConflict, "conflict", want)
			status, env = f.call(f.mcp, http.MethodPatch, path, strings.Replace(body, "k1", "k2", 1))
			mustHTTP(t, status, env, http.StatusConflict, "conflict", want)

			id, _ = planOf(t, f.world, f.tok, http.MethodPatch, path, strings.Replace(body, "k1", "k3", 1))
			confirmOK(t, f.world, f.tok, id, "k3", http.StatusOK)
		})
	}
}

// TestAgentAddsNoAddressKey: a key that an address names and that is gone comes
// back from the person, also when its whole set is gone.
func TestAgentAddsNoAddressKey(t *testing.T) {
	f, project := addressFixture(t)
	f.address("PLAIN_URL", "")
	add := `{"add":[{"key":"HOST","is_secret":false,"value":"v"}],"idempotency_key":"k"}`
	want := fmt.Sprintf(msgAddressKey, "shop", "HOST")
	status, env := f.call(f.tok, http.MethodDelete, envKeyPath(project, "db", "HOST"), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	status, env = f.call(f.mcp, http.MethodPatch, envPath(project, "db"), add)
	mustHTTP(t, status, env, http.StatusConflict, "conflict", want)

	status, env = f.call(f.tok, http.MethodDelete, envPath(project, "db"), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	create := `{"name":"db","keys":[{"key":"PLAIN_URL","is_secret":false,"value":"v"}],"idempotency_key":"k"}`
	status, env = f.call(f.mcp, http.MethodPost, "/v1/projects/"+project+"/env-sets", create)
	mustHTTP(t, status, env, http.StatusConflict, "conflict", fmt.Sprintf(msgAddressKey, "shop", "PLAIN_URL"))
}

func TestAgentCreatePlanMeetsDatabase(t *testing.T) {
	f, project := addressFixture(t)
	sets := "/v1/projects/" + project + "/env-sets"
	status, env := f.call(f.tok, http.MethodDelete, envPath(project, "db"), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	id, _ := planOf(t, f.world, f.mcp, http.MethodPost, sets, `{"name":"db","keys":[{"key":"SECRET_URL"}],"idempotency_key":"k"}`)
	yes := true
	putKey(t, f.world, f.tok, project, "db", "SECRET_URL", bkURL, &yes)
	f.address("SECRET_URL", "")
	status, env = f.call(f.tok, http.MethodDelete, envPath(project, "db"), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	status, env = f.call(f.mcp, http.MethodPost, "/v1/confirmations/"+id, confirmBody("k"))
	mustHTTP(t, status, env, http.StatusConflict, "conflict", fmt.Sprintf(msgAddressKey, "shop", "SECRET_URL"))
}

func TestAgentDeletesNoAddressSet(t *testing.T) {
	for _, keys := range [][2]string{{"PLAIN_URL", ""}, {"SECRET_URL", ""}, {"URL", "PLAIN_URL"}} {
		f, project := addressFixture(t)
		path := envPath(project, "db")
		id, _ := planOf(t, f.world, f.mcp, http.MethodDelete, path, `{"idempotency_key":"k1"}`)
		f.address(keys[0], keys[1])
		want := fmt.Sprintf(msgAddressSet, "shop", "db")
		status, env := f.call(f.mcp, http.MethodPost, "/v1/confirmations/"+id, confirmBody("k1"))
		mustHTTP(t, status, env, http.StatusConflict, "conflict", want)
		status, env = f.call(f.mcp, http.MethodDelete, path, `{"idempotency_key":"k2"}`)
		mustHTTP(t, status, env, http.StatusConflict, "conflict", want)
	}
}

// TestAgentAddressDoesNotOpen: what a secret address takes in is not known
// then, so no value of its set changes.
func TestAgentAddressDoesNotOpen(t *testing.T) {
	f, project := addressFixture(t)
	f.address("SECRET_URL", "")
	f.srv.Secrets = testBoxByte(t, 9)
	status, env := f.call(f.mcp, http.MethodPatch, envPath(project, "db"), `{"set":{"OTHER":"y"},"idempotency_key":"k"}`)
	mustHTTP(t, status, env, http.StatusConflict, "conflict", fmt.Sprintf(msgAddressClosed, "shop"))
}

// TestDatabaseMissingAddressPart: a plain address waits for the keys it takes
// in, as a backup does.
func TestDatabaseMissingAddressPart(t *testing.T) {
	f, _ := addressFixture(t)
	f.setStorage()
	f.address("PLAIN_URL", "")
	missing := func() []any {
		_, env := f.call(f.mcp, http.MethodGet, f.path("/shop"), "")
		return objectPayload(t, env)["missing"].([]any)
	}
	if got := missing(); len(got) != 0 {
		t.Fatalf("missing %v", got)
	}
	if !f.mem.SetNeedsValue(f.sc.project.ID, "db", "PASSWORD") {
		t.Fatal("no key")
	}
	if got := missing(); len(got) != 1 || noteCode(got[0]) != reasonRunSecret {
		t.Fatalf("missing %v", got)
	}
}
