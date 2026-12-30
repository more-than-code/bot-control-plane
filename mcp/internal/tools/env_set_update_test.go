package tools

import (
	"net/http"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestDatabaseAddressRefusal: the refusal reaches the agent unmangled, with
// the page to send the person.
func TestDatabaseAddressRefusal(t *testing.T) {
	for tool, args := range map[string]map[string]any{
		"update_env_set": {"project_id": vrProject, "name": "db", "set": map[string]any{"DB_PASSWORD_HOST": "v"}, "idempotency_key": "k-1"},
		"create_env_set": {"project_id": vrProject, "name": "db", "keys": []any{map[string]any{"key": "DB_HOST"}}, "idempotency_key": "k-1"},
		"delete_env_set": {"project_id": vrProject, "name": "db", "idempotency_key": "k-1"},
	} {
		for msg, linked := range map[string]bool{
			"the address of database shop uses DB_PASSWORD; the person changes it in the console":        true,
			"database shop has its address in env set app-secrets; the person deletes it in the console": true,
			"the address of database shop can't be opened; the person changes it in the console":         true,
			"env set db is used by entries web":                                                          false,
		} {
			cs, _ := vrSessionLegacy(t, func(*http.Request) (int, string) {
				return http.StatusConflict, `{"code":"conflict","msg":"` + msg + `","payload":null}`
			})
			res, text, _ := callVR(t, cs, tool, args)
			want := "conflict: " + msg
			if linked {
				want += ". Open: " + vrConsole + "/projects/" + vrProject + "?tab=settings#env-sets"
			}
			if !res.IsError || text != want {
				t.Errorf("%s: %q, want %q", tool, text, want)
			}
		}
	}
	if fail := (&mcp.CallToolResult{}); addressRefusal(fail, "x") != fail {
		t.Error("an empty result changed")
	}
}
