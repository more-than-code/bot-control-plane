package tools

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// Taking back a link (api-v1 v1.148, docs/spec-withdraw-requests.md).

func wdCall(t *testing.T, status int, reply string) (text string, out map[string]any, failed bool) {
	t.Helper()
	cs, seen := vrSession(t, nil, func(*http.Request) (int, string) { return status, reply })
	res, text, out := callVR(t, cs, "withdraw_request", map[string]any{"request_id": srID})
	calls := seen()
	if len(calls) != 1 || calls[0].Method != http.MethodPost || calls[0].Path != "/v1/requests/"+srID+"/withdraw" || calls[0].Body != "" {
		t.Fatalf("calls %#v", calls)
	}
	return text, out, res.IsError
}

func TestWithdrawRequest(t *testing.T) {
	for state, want := range map[string]string{
		"withdrawn": "taken back", "declined": "already declined", "expired": "already expired",
	} {
		text, out, failed := wdCall(t, http.StatusOK, ok(`{"type":"volume_copy","state":"`+state+`","planted":"x"}`))
		if failed || !strings.Contains(text, want) || len(out) != 2 || out["type"] != "volume_copy" || out["state"] != state {
			t.Errorf("%s: %s %v", state, text, out)
		}
	}
	for name, payload := range map[string]string{"state": `{"type":"value","state":"approved"}`, "type": `{"type":"odd","state":"withdrawn"}`} {
		if text, _, failed := wdCall(t, http.StatusOK, ok(payload)); !failed {
			t.Errorf("accepted a wrong %s: %s", name, text)
		}
	}
	for kind, reader := range withdrawReaders {
		text, _, failed := wdCall(t, http.StatusConflict, `{"code":"conflict","msg":"answered","payload":{"type":"`+kind+`","state":"approved"}}`)
		if !failed || !strings.HasPrefix(text, "conflict: ") || !strings.Contains(text, "already answered") || !strings.HasSuffix(text, reader) {
			t.Errorf("%s: %s", kind, text)
		}
	}
	text, _, failed := wdCall(t, http.StatusConflict, `{"code":"conflict","msg":"being approved right now","payload":null}`)
	if !failed || text != "conflict: being approved right now" {
		t.Errorf("running: %s", text)
	}
	if text, _, failed = wdCall(t, http.StatusNotFound, `{"code":"not_found","msg":"not found","payload":null}`); !failed || text != "not_found: not found" {
		t.Errorf("unknown: %s", text)
	}
	for _, args := range []map[string]any{{}, {"request_id": "short"}, {"request_id": srURL}, {"request_id": srID, "reason": "x"}} {
		cs, seen := vrSession(t, nil, func(*http.Request) (int, string) { return http.StatusOK, "" })
		if res, text, _ := callVR(t, cs, "withdraw_request", args); !res.IsError || len(seen()) != 0 {
			t.Errorf("accepted %v: %s", args, text)
		}
	}
}

func created(url string) func(*http.Request) (int, string) {
	return func(*http.Request) (int, string) {
		id := url[strings.LastIndex(url, "/")+1:]
		return http.StatusCreated, ok(`{"request_id":"` + id + `","url":"` + url + `","expires_at":"2026-12-30T03:00:00Z"}`)
	}
}

// TestLinkAnswersSayHowToTakeBack: every tool that makes a one-time link says
// in its answer that withdraw_request takes it back.
func TestLinkAnswersSayHowToTakeBack(t *testing.T) {
	for tool, c := range map[string]struct {
		args  map[string]any
		reply func(*http.Request) (int, string)
	}{
		"request_env_value":      {vrArgs, createdReply},
		"request_file":           {frArgs, fileCreatedReply},
		"connect_registry":       {crArgs, crReply("pending")},
		"request_env_copy":       {cpArgs(nil), cpReply},
		"propose_setup":          {srArgs, srReply},
		"request_removal":        {rrArgs, rrReply},
		"request_host_approval":  {haArgs(), haReply},
		"request_database_setup": {dbArgs(nil), dbReply},
		"request_restore":        {map[string]any{"project_id": vrProject, "name": "app", "run_id": rsBackup}, created(rsURL)},
		"request_database_move":  {map[string]any{"project_id": vrProject, "name": "app", "from": "old", "mode": "final"}, created(vrConsole + "/move/" + dbReqID)},
		"request_volume_copy":    {vcArgs(nil), created(vrConsole + "/copy-volume/" + dbReqID)},
		"request_unlock":         {ulArgs, ulReply(ulCreated(srID, ulURL, "K7M2-QXAB"))},
		"request_sql_access":     {map[string]any{"project_id": ulProject, "database": "shop", "reason": "Count"}, ulReply(ulCreated(srID, sqlURL, "K7M2-QXAB"))},
		"request_sql_change":     {map[string]any{"project_id": ulProject, "database": "shop", "sql": "delete from t", "reason": "Tidy"}, ulReply(ulCreated(srID, sqlURL, "K7M2-QXAB"))},
		"request_host_session":   {map[string]any{"host_id": hsHost, "reason": "It does not start"}, ulReply(hsCreated(hsURL, hsKey))},
		"request_host_command":   {map[string]any{"host_id": hsHost, "reason": "The disk fills up", "command": "df -h"}, ulReply(ocCreated(ocURL, hsKey))},
	} {
		cs, _ := vrSession(t, nil, c.reply)
		if res, text, _ := callVR(t, cs, tool, c.args); res.IsError || !strings.HasSuffix(text, takeBackHint) {
			t.Errorf("%s: %s", tool, text)
		}
	}
}

// TestReadersKnowWithdrawn: every reading tool passes the state on and says
// that it is no refusal by the person.
func TestReadersKnowWithdrawn(t *testing.T) {
	sql := func(kind string) func(*http.Request) (int, string) {
		return ulReply(`{"project_id":"` + ulProject + `","kind":"` + kind + `","database":"shop","state":"pending","expires_at":"2026-12-30T02:00:00Z","until":null,"ended_at":null}`)
	}
	replies := map[string]func(*http.Request) (int, string){
		"value": createdReply, "file": fileCreatedReply, "connect": crReply("pending"), "copy": cpReply, "database": dbReply,
		"restore": func(*http.Request) (int, string) {
			return http.StatusOK, ok(`{"request_id":"` + dbReqID + `","kind":"restore","state":"pending","project_id":"` + vrProject + `","name":"app","restore":{"run_id":"` + rsBackup + `","services":[]},"created_at":"x","expires_at":"x"}`)
		},
		"move":          func(*http.Request) (int, string) { return http.StatusOK, mvRequest("final", "pending", "null") },
		"volume_copy":   func(*http.Request) (int, string) { return http.StatusOK, vcRequest("final", "pending", "null") },
		"setup":         srReply,
		"removal":       rrReply,
		"host_approval": haReply,
		"unlock":        ulReply(`{"project_id":"` + ulProject + `","state":"pending","created_at":"x","expires_at":"x","until":null,"ended_at":null}`),
		"sql_access":    sql("access"),
		"sql_change":    sql("change"),
		"host_session":  ulReply(hsRow("pending", "")),
		"host_command":  ulReply(ocRow("pending", "", "null")),
	}
	for kind, tool := range withdrawReaders {
		reply := replies[kind]
		if reply == nil {
			t.Errorf("no case for %s", kind)
			continue
		}
		cs, _ := vrSession(t, nil, func(r *http.Request) (int, string) {
			status, body := reply(r)
			for _, state := range []string{"pending", "approved"} {
				body = strings.Replace(body, `"state":"`+state+`"`, `"state":"withdrawn"`, 1)
			}
			return status, body
		})
		res, text, out := callVR(t, cs, tool, map[string]any{"request_id": srID})
		if res.IsError || out["state"] != "withdrawn" || !strings.Contains(text, strings.TrimSpace(withdrawnText)) || strings.Contains(text, "declined") || strings.Contains(text, "not approved it yet") {
			t.Errorf("%s: %s %v", kind, text, out)
		}
	}
	for state, open := range map[string]bool{"pending": true, "withdrawn": false} {
		link := createdRequest{RequestID: crID, URL: crURL}
		for _, text := range []string{connectSummary(link, state, elicitNotSupported), valueRequestKind.summary(link, "app.K", state, elicitNotSupported)} {
			if strings.Contains(text, takeBackHint) != open || strings.Contains(text, withdrawnText) == open {
				t.Errorf("%s: %s", state, text)
			}
		}
	}
	if topics := howToTopics(); !slices.Contains(topics, "take_back_link") {
		t.Errorf("topics %v", topics)
	}
}
