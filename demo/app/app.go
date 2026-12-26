// Package app is the sample app that visitors of the public demo deploy
// (docs/spec-public-demo.md, D1): image ghcr.io/more-than-code/deploybot-demo-app
// in the versions v1, v2 and broken. It serves fixed pages, writes fixed log
// lines, reads nothing a visitor sends and makes no outbound call.
package app

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net"
	"net/http"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

const listen = ":8080"

//go:embed page.html
var pageText string

var pageTemplate = template.Must(template.New("page").Parse(pageText))

type look struct {
	Version, Title, Text, Class string
	Healthy                     bool
}

var looks = map[string]look{
	"v1":     {"Version 1", "Hello from version 1", "Deploybot put this app on a server a moment ago. Go back to the demo and deploy version 2 to see this page change.", "one", true},
	"v2":     {"Version 2", "Version 2 is live", "Same address, new version. Now deploy the broken version and watch Deploybot keep this page up.", "two", true},
	"broken": {"Broken version", "This version fails its health check", "You should not see this page for long: Deploybot puts the last good version back.", "broken", false},
}

// Main runs the program and returns its exit code. With the argument
// "health" it asks the running app whether it is well: the image has no shell
// and no curl for a health check to use.
func Main(ctx context.Context, version string, args []string, out io.Writer) int {
	if len(args) == 1 && args[0] == "health" {
		return health("http://127.0.0.1" + listen + "/health")
	}
	l, ok := looks[version]
	if !ok || len(args) != 0 {
		fmt.Fprintln(out, "usage: deploybot-demo-app [health]")
		return 2
	}
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		fmt.Fprintln(out, "could not listen on port 8080")
		return 1
	}
	return serve(ctx, ln, l, &lines{w: out, now: time.Now})
}

func health(url string) int {
	client := http.Client{Timeout: 2 * time.Second}
	res, err := client.Get(url)
	if err != nil {
		return 1
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func serve(ctx context.Context, ln net.Listener, l look, out *lines) int {
	out.say(l.Version + " is starting")
	srv := &http.Server{
		Handler:           handler(l, out),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second,
		MaxHeaderBytes: 16 << 10,
	}
	// A visitor's malformed request must not write its own words to the log.
	srv.ErrorLog = log.New(io.Discard, "", 0)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		out.say(l.Version + " is stopping")
		end, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(end)
	}()
	out.say("Listening on port 8080")
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return 1
	}
	<-stopped
	return 0
}

func handler(l look, out *lines) http.Handler {
	var page bytes.Buffer
	if err := pageTemplate.Execute(&page, l); err != nil {
		panic(err) // the template and its data are fixed; the test renders each
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		if !l.Healthy {
			out.sometimes("Health check failed: this version is broken on purpose")
			http.Error(w, "unhealthy", http.StatusServiceUnavailable)
			return
		}
		out.sometimes("Health check passed")
		_, _ = io.WriteString(w, "ok\n")
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		out.sometimes("Someone opened the page")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(page.Bytes())
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Robots-Tag", "noindex")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}

// quietFor keeps a busy page from filling the log: the same line comes at
// most this often.
const quietFor = 10 * time.Second

// lines writes the app's log. Every line is a constant of this package.
type lines struct {
	mu   sync.Mutex
	w    io.Writer
	now  func() time.Time
	last map[string]time.Time
}

func (l *lines) say(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(l.w, "%s %s\n", l.now().UTC().Format("15:04:05"), line)
}

func (l *lines) sometimes(line string) {
	l.mu.Lock()
	now := l.now()
	if l.last == nil {
		l.last = map[string]time.Time{}
	}
	skip := now.Sub(l.last[line]) < quietFor
	if !skip {
		l.last[line] = now
	}
	l.mu.Unlock()
	if !skip {
		l.say(line)
	}
}
