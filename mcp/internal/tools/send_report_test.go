package tools

import (
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestSendReport(t *testing.T) {
	const route = "POST /v1/reports"
	const id = "11111111-2222-4333-8444-555555555555"
	args := map[string]any{"kind": "defect", "title": "The log page is empty", "details": "It needs API_KEY=abc123"}
	sent := `{"id":"` + id + `","kind":"defect","title":"The log page is empty","details":"It needs API_KEY=[REDACTED]","created_at":"2026-12-27T03:00:00Z"}`
	var calls []string
	cs := domainSession(t, map[string]domainReply{route: {http.StatusCreated, okBody(sent)}}, &calls)
	res, text, got := callVR(t, cs, "send_report", args)
	if res.IsError || got["id"] != id || got["details"] != "It needs API_KEY=[REDACTED]" || got["created_at"] == nil ||
		!strings.Contains(text, "Show the person the title and details as they were sent") {
		t.Fatalf("%q %#v", text, got)
	}
	if len(calls) != 1 || calls[0] != route+` {"kind":"defect","title":"The log page is empty","details":"It needs API_KEY=abc123"}` {
		t.Fatalf("calls %q", calls)
	}

	refused := func(status int, body string) (*mcp.CallToolResult, string) {
		cs := domainSession(t, map[string]domainReply{route: {status, body}}, &calls)
		res, text, _ := callVR(t, cs, "send_report", args)
		return res, text
	}
	if res, text := refused(http.StatusTooManyRequests, `{"code":"rate_limited","msg":"rate limited"}`); !res.IsError ||
		!strings.HasPrefix(text, "rate_limited:") || !strings.Contains(text, "tomorrow") {
		t.Errorf("limit %q", text)
	}
	off := `{"code":"reports_unavailable","msg":"reports are not available on this server right now; write to support@deploybot.dev instead"}`
	if res, text := refused(http.StatusServiceUnavailable, off); !res.IsError ||
		!strings.HasPrefix(text, "reports_unavailable:") || !strings.Contains(text, "support@deploybot.dev") {
		t.Errorf("off %q", text)
	}
	if res, _ := refused(http.StatusCreated, okBody(`{"id":"x"}`)); !res.IsError {
		t.Error("an odd answer passed")
	}
}
