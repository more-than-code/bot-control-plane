package tools

import (
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const llProject = "44444444-4444-4444-8444-444444444444"

func logLimitReply(limit string) func(r *http.Request) (int, string) {
	return func(r *http.Request) (int, string) {
		if r.Method != http.MethodGet {
			return http.StatusForbidden, `{"code":"forbidden","msg":"forbidden","payload":null}`
		}
		if r.URL.Path == "/v1/projects/"+llProject {
			return http.StatusOK, `{"code":"ok","msg":"ok","payload":{"id":"` + llProject + `","name":"Shop"}}`
		}
		return http.StatusOK, `{"code":"ok","msg":"ok","payload":{"log_limit":` + limit + `,"deploy_days":30,"next_check":null,"hosts":[
			{"host_id":"x","name":"us1","state":"holds","since":"2026-12-01T00:00:00Z","entry":"","reason":"","web":{"state":"waiting","since":null,"entry":"","reason":""}},
			{"host_id":"y","name":"pi1","state":"failed","since":null,"entry":"api","reason":"busy","web":null},
			{"host_id":"z","name":"old","state":"upgrade","since":null,"entry":"","reason":"","web":null}]}}`
	}
}

func TestLogLimitTools(t *testing.T) {
	cs, seen := vrSessionLegacy(t, logLimitReply(`{"days":60,"hour":4,"tz":"Pacific/Auckland"}`))
	res, text, out := callVR(t, cs, "get_log_limit", map[string]any{"project_id": llProject})
	want := "Logs deleted after 60 days (pause at 04:00). Lines saved with deploys are kept 30 days. us1: holds since 2026-12-01T00:00:00Z, web server first check still to come; pi1: last check failed for api (busy); old: agent too old, does not count yet (upgrade_agent)."
	if res.IsError || text != want || out["deploy_days"] != float64(30) {
		t.Fatalf("get %v %q %v", res.IsError, text, out)
	}

	// The hour stays when only the days change, and nothing is written.
	for _, c := range []struct {
		args map[string]any
		link string
		text string
	}{
		{map[string]any{"days": 30}, "days=30", "→ logs deleted after 30 days (pause at 04:00). Nothing has changed: post console_url"},
		{map[string]any{"days": 60, "hour": 0}, "days=60&hour=0", "(pause at 00:00)"},
		{map[string]any{"days": nil}, "days=off", "→ no limit by age. Nothing has changed"},
	} {
		c.args["project_id"] = llProject
		res, text, out := callVR(t, cs, "set_log_limit", c.args)
		if res.IsError || !strings.Contains(text, c.text) || out["console_url"] != vrConsole+"/save/log-limit?"+c.link+"&project="+llProject {
			t.Errorf("set %v: %v %q %v", c.args, res.IsError, text, out["console_url"])
		}
	}
	res, text, out = callVR(t, cs, "set_log_limit", map[string]any{"project_id": llProject, "days": 60})
	if res.IsError || !strings.HasPrefix(text, "Nothing to change on Shop") || out["console_url"] != nil {
		t.Errorf("same: %q %v", text, out)
	}
	for _, call := range seen() {
		if call.Method != http.MethodGet {
			t.Errorf("sent %s %s", call.Method, call.Path)
		}
	}
	before := len(seen())
	for _, args := range []map[string]any{
		{"project_id": llProject}, {"project_id": "nope", "days": 30},
		{"project_id": llProject, "days": 6}, {"project_id": llProject, "days": 366},
		{"days": 30}, {"project_id": llProject, "project_ids": []string{llProject}, "days": 30}, {"project_ids": []string{}, "days": 30}, {"project_ids": []string{"nope"}, "days": 30},
		{"project_id": llProject, "days": 30, "hour": 24}, {"project_id": llProject, "days": nil, "hour": 3},
	} {
		if res, _, _ := callVR(t, cs, "set_log_limit", args); !res.IsError {
			t.Errorf("accepted %v", args)
		}
	}
	if len(seen()) != before {
		t.Error("a refused set reached the API")
	}
}

// Without a limit the hour starts at 3 AM, and without a console origin the
// plan says where to look.
func TestLogLimitFirstTime(t *testing.T) {
	cs, _ := vrSession(t, nil, logLimitReply("null"))
	_, text, _ := callVR(t, cs, "get_log_limit", map[string]any{"project_id": llProject})
	if text != "No limit by age. Lines saved with deploys are kept 30 days." {
		t.Error(text)
	}
	_, text, out := callVR(t, cs, "set_log_limit", map[string]any{"project_id": llProject, "days": 30})
	if out["console_url"] != "" || !strings.Contains(text, "no limit by age → logs deleted after 30 days (pause at 03:00)") || !strings.Contains(text, "under Delete old logs") {
		t.Errorf("%q %v", text, out)
	}
	if _, text, _ = callVR(t, cs, "set_log_limit", map[string]any{"project_id": llProject, "days": nil}); !strings.HasPrefix(text, "Nothing to change") {
		t.Error(text)
	}
}

// One link for several projects; those that have the limit already are left
// out of it, and a project that can't be read stops the whole proposal.
func TestLogLimitSeveralProjects(t *testing.T) {
	const same, gone = "55555555-5555-4555-8555-555555555555", "66666666-6666-4666-8666-666666666666"
	cs, seen := vrSessionLegacy(t, func(r *http.Request) (int, string) {
		switch {
		case strings.Contains(r.URL.Path, gone):
			return http.StatusNotFound, `{"code":"not_found","msg":"not found","payload":null}`
		case strings.Contains(r.URL.Path, same):
			r.URL.Path = strings.Replace(r.URL.Path, same, llProject, 1)
			return logLimitReply(`{"days":30,"hour":3,"tz":"UTC"}`)(r)
		}
		return logLimitReply("null")(r)
	})
	res, text, out := callVR(t, cs, "set_log_limit", map[string]any{"project_ids": []string{llProject, same, llProject}, "days": 30})
	rows, _ := out["projects"].([]any)
	if res.IsError || len(rows) != 2 || out["console_url"] != vrConsole+"/save/log-limit?days=30&project="+llProject ||
		!strings.Contains(text, "Proposed for Shop: no limit by age → ") || !strings.Contains(text, "Nothing to change on Shop: logs deleted after 30 days") {
		t.Errorf("%q %v", text, out)
	}
	if res, text, out = callVR(t, cs, "set_log_limit", map[string]any{"project_ids": []string{same}, "days": 30}); res.IsError || out["console_url"] != nil || !strings.HasPrefix(text, "Nothing to change") {
		t.Errorf("same %q %v", text, out)
	}
	if res, _, _ = callVR(t, cs, "set_log_limit", map[string]any{"project_ids": []string{llProject, gone}, "days": 30}); !res.IsError || !strings.Contains(res.Content[len(res.Content)-1].(*mcp.TextContent).Text, gone) {
		t.Errorf("gone %+v", res.Content)
	}
	for _, call := range seen() {
		if call.Method != http.MethodGet {
			t.Errorf("sent %s %s", call.Method, call.Path)
		}
	}
}
