package app

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w
}

func TestVersions(t *testing.T) {
	pages := map[string]bool{}
	for version, l := range looks {
		h := handler(l, &lines{w: io.Discard, now: time.Now})
		page := get(t, h, "/")
		if page.Code != 200 || !strings.Contains(page.Body.String(), l.Title) || page.Header().Get("X-Robots-Tag") != "noindex" {
			t.Errorf("%s: %d", version, page.Code)
		}
		if strings.Contains(page.Body.String(), "http") {
			t.Errorf("%s: the page names an address", version)
		}
		pages[page.Body.String()] = true
		want := 200
		if version == "broken" {
			want = 503
		}
		if got := get(t, h, "/health").Code; got != want {
			t.Errorf("%s: health %d, want %d", version, got, want)
		}
	}
	if len(pages) != 3 {
		t.Errorf("%d different pages", len(pages))
	}
}

// Nothing a visitor sends reaches the page or the log.
func TestVisitorsWordsAreNeverRepeated(t *testing.T) {
	var log bytes.Buffer
	h := handler(looks["v1"], &lines{w: &log, now: time.Now})
	plain := get(t, h, "/").Body.String()
	r := httptest.NewRequest("GET", "/?q=marker", nil)
	r.Header.Set("User-Agent", "marker")
	r.Host = "marker"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Body.String() != plain {
		t.Error("the page changed with the request")
	}
	if w := get(t, h, "/marker"); w.Code != 404 || strings.Contains(w.Body.String(), "marker") {
		t.Errorf("another path: %d %q", w.Code, w.Body)
	}
	if strings.Contains(log.String(), "marker") {
		t.Errorf("the log: %s", log.String())
	}
}

// Settings in the visitor's console says that the app gets a secret, so no
// environment value may show in its pages, its health answer or its log.
func TestEnvironmentIsNeverShown(t *testing.T) {
	for _, k := range []string{"APP_ENV", "LOG_LEVEL", "API_KEY"} {
		t.Setenv(k, "marker-"+k)
	}
	for version, l := range looks {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		var log bytes.Buffer
		ctx, stop := context.WithCancel(t.Context())
		done := make(chan int)
		go func() { done <- serve(ctx, ln, l, &lines{w: &log, now: time.Now}) }()
		shown := ""
		for _, path := range []string{"/", "/health", "/env"} {
			res, err := http.Get("http://" + ln.Addr().String() + path)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(res.Body)
			res.Body.Close()
			shown += string(body)
		}
		stop()
		<-done
		if shown += log.String(); strings.Contains(shown, "marker-") || strings.Contains(shown, "API_KEY") {
			t.Errorf("%s shows its environment: %s", version, shown)
		}
	}
}

func TestLogStaysShort(t *testing.T) {
	var log bytes.Buffer
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	h := handler(looks["v1"], &lines{w: &log, now: func() time.Time { return now }})
	for range 100 {
		get(t, h, "/")
	}
	now = now.Add(quietFor)
	get(t, h, "/")
	if got, want := log.String(), "03:04:05 Someone opened the page\n03:04:15 Someone opened the page\n"; got != want {
		t.Errorf("log:\n%s", got)
	}
}

func TestServeAndHealth(t *testing.T) {
	for version, want := range map[string]int{"v1": 0, "broken": 1} {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan int)
		go func() { done <- serve(ctx, ln, looks[version], &lines{w: io.Discard, now: time.Now}) }()
		if got := health("http://" + ln.Addr().String() + "/health"); got != want {
			t.Errorf("%s: health exits %d, want %d", version, got, want)
		}
		cancel()
		if code := <-done; code != 0 {
			t.Errorf("%s: exit %d after a stop", version, code)
		}
		if got := health("http://" + ln.Addr().String() + "/health"); got != 1 {
			t.Errorf("health of a stopped app exits %d", got)
		}
	}
}

func TestUsage(t *testing.T) {
	for _, tt := range []struct {
		version string
		args    []string
	}{{"", nil}, {"v3", nil}, {"v1", []string{"sh"}}, {"v1", []string{"health", "x"}}} {
		if got := Main(context.Background(), tt.version, tt.args, io.Discard); got != 2 {
			t.Errorf("%q %q exits %d", tt.version, tt.args, got)
		}
	}
}
