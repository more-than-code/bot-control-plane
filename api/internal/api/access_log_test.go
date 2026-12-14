package api

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The request line comes from the kit's httpx.AccessLog: the matched route,
// never the path, and the status the handler sent.
func TestRouteLogsKitAccessLine(t *testing.T) {
	var logs bytes.Buffer
	s := &Server{}
	mux := http.NewServeMux()
	s.route(mux, route{pattern: "GET /x/{id}", public: true, fn: (*Server).handleNotFound})
	s.route(mux, route{pattern: "GET /boom", public: true, fn: func(*Server, http.ResponseWriter, *http.Request) { panic("boom") }})
	s.Log = slog.New(slog.NewTextHandler(&logs, nil)) // read per request

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x/secret-id?q=1", nil))
	line := logs.String()
	if rec.Code != http.StatusNotFound || !strings.Contains(line, `msg=request method=GET route="GET /x/{id}" status=404 ms=`) {
		t.Fatalf("code %d, log %q", rec.Code, line)
	}
	if strings.Contains(line, "secret-id") || strings.Contains(line, "pattern=") {
		t.Fatalf("log %q", line)
	}

	logs.Reset()
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/boom", nil))
	line = logs.String()
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"code":"error"`) {
		t.Fatalf("panic answer %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(line, `msg=panic route="GET /boom"`) || !strings.Contains(line, `route="GET /boom" status=500`) {
		t.Fatalf("log %q", line)
	}
}
