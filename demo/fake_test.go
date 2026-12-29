package demo

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func digestOf(c string) string { return "sha256:" + strings.Repeat(c, 64) }

func testConfig() config {
	return config{
		ChatModel: defaultModel, ChatDay: 5_000_000, PublicOrigin: "https://demo.example.com", SeatDomain: "demo.example.com",
		HostID:        "11111111-1111-4111-8111-111111111111",
		Digests:       map[version]string{v1: digestOf("1"), v2: digestOf("2"), broken: digestOf("b")},
		TurnstileSite: "site-key", turnstileKey: "turnstile-test", Open: true,
		// Not the defaults, so a limit that ignores its setting fails a test.
		VisitsDay: 8, VisitsHour: 70, JoinsHour: 15,
	}
}

var quiet = slog.New(slog.DiscardHandler)

// box is a stand-in for one seat's project: its catalog entry and container.
type box struct {
	image     string // the digest stored in the entry
	container string // the digest that runs, "" when there is none
	state     string
	good      []string // digests that passed, for rollback
}

// fakeBot is Deploybot's behaviour for the seat projects, without a network.
type fakeBot struct {
	mu    sync.Mutex
	cfg   config
	boxes map[string]*box
	calls []string // "<slug> <tool> [arg]"
	// deployTime is how long a deploy or rollback holds one of the agent's
	// four places; reads take readTime.
	deployTime, readTime time.Duration
	failRemove           map[string]int // how many removes fail
	slow                 bool           // a deploy outlasts its confirm
	agent                chan struct{}
	most                 int // the most tasks that ever waited or ran at once
	now                  int
}

func newFakeBot(cfg config) *fakeBot {
	f := &fakeBot{cfg: cfg, boxes: map[string]*box{}, failRemove: map[string]int{}, agent: make(chan struct{}, 4)}
	for n := 1; n <= seatCount; n++ {
		// What a killed demo app leaves behind: a visitor's container on v2.
		f.boxes[seatSlug(n)] = &box{image: cfg.Digests[v2], container: cfg.Digests[v2], state: "running"}
	}
	return f
}

func (f *fakeBot) note(parts ...string) { f.calls = append(f.calls, strings.Join(parts, " ")) }

// task holds one of the agent's places for d.
func (f *fakeBot) task(d time.Duration) {
	f.mu.Lock()
	f.now++
	f.most = max(f.most, f.now)
	f.mu.Unlock()
	f.agent <- struct{}{}
	time.Sleep(d)
	<-f.agent
	f.mu.Lock()
	f.now--
	f.mu.Unlock()
}

func (f *fakeBot) setImage(_ context.Context, slug string, v version) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.note(slug, "set_entry_image", string(v))
	f.boxes[slug].image = f.cfg.Digests[v]
	return nil
}

func (f *fakeBot) onHost(_ context.Context, slug, tool string, more map[string]any) (confirmed, error) {
	f.mu.Lock()
	f.note(slug, tool)
	if tool == "remove_entry" && f.failRemove[slug] > 0 {
		f.failRemove[slug]--
		f.mu.Unlock()
		return confirmed{}, &toolError{tool, "host_unavailable"}
	}
	d, slow := f.readTime, f.slow
	f.mu.Unlock()
	if tool == "deploy_entry" || tool == "rollback_entry" {
		d = f.deployTime
	}
	if slow && tool == "deploy_entry" {
		go func() {
			f.task(d)
			f.apply(slug, tool, more)
		}()
		return confirmed{State: "running"}, nil
	}
	f.task(d)
	return f.apply(slug, tool, more), nil
}

func (f *fakeBot) apply(slug, tool string, more map[string]any) confirmed {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := f.boxes[slug]
	var out confirmed
	outcome := func(s string) {
		out.Deploy = &struct {
			Outcome string `json:"outcome"`
			Digest  string `json:"digest"`
		}{s, b.container}
	}
	switch tool {
	case "deploy_entry":
		switch {
		case b.image != f.cfg.Digests[broken]:
			b.container, b.state = b.image, "running"
			b.good = append(b.good, b.image)
			outcome("succeeded")
		case b.container != "":
			outcome("rolled_back")
		default:
			b.container, b.state = b.image, "exited"
			outcome("failed")
		}
	case "rollback_entry":
		want, _ := more["digest"].(string)
		for _, g := range b.good {
			if g == want {
				b.container, b.state = want, "running"
				outcome("succeeded")
				return out
			}
		}
		outcome("forbidden_spec")
	case "restart_entry":
		b.state = "running"
	case "stop_entry":
		b.state = "exited"
	case "remove_entry":
		b.container, b.state = "", "missing"
	}
	out.State = b.state
	return out
}

func (f *fakeBot) status(_ context.Context, slug string) (entryStatus, error) {
	f.task(f.readTime)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.note(slug, "entry_status")
	b := f.boxes[slug]
	return entryStatus{State: b.state, Digest: b.container, Container: slug + "-app", Ports: []int{18101}}, nil
}

func (f *fakeBot) logs(_ context.Context, slug string) ([]string, error) {
	f.task(f.readTime)
	f.mu.Lock()
	defer f.mu.Unlock()
	return []string{"serving " + string(f.cfg.versionOf(f.boxes[slug].container))}, nil
}

func (f *fakeBot) health(context.Context, string) (string, time.Time, error) {
	return "", time.Time{}, nil
}

func (f *fakeBot) box(slug string) box {
	f.mu.Lock()
	defer f.mu.Unlock()
	return *f.boxes[slug]
}

func (f *fakeBot) called(prefix string) (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

// fakeDeploybot is the hosted side over HTTP: the OAuth routes and the MCP
// server, with the plan and confirm of the real one.
type fakeDeploybot struct {
	*httptest.Server
	t   *testing.T
	bot *fakeBot

	mu       sync.Mutex
	refresh  string // the only refresh token that works
	access   string
	issued   int
	revoked  bool
	slugs    []string // what list_projects returns
	via      string   // how the account reaches them
	orgs     []string // the organizations it belongs to
	plans    map[string]func() confirmed
	tools    []string // every tool called
	onRotate func(newRefresh string)
	view     view
	hosts    string            // what list_hosts answers, "" for a refusal
	disks    string            // what host_disk_usage answers
	metrics  map[string]string // what query_metrics answers, by metric
}

func newFakeDeploybot(t *testing.T) *fakeDeploybot {
	f := &fakeDeploybot{t: t, via: "member", orgs: []string{"org-personal"}, plans: map[string]func() confirmed{}}
	for n := 1; n <= seatCount; n++ {
		f.slugs = append(f.slugs, seatSlug(n))
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/register", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"client_id":"client-1"}`)
	})
	mux.HandleFunc("POST /oauth/token", f.token)
	mux.HandleFunc(viewPath, f.read)
	mux.HandleFunc("POST /oauth/revoke", func(_ http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.revoked = r.FormValue("token") == f.refresh
		f.access, f.refresh = "", ""
	})
	server := mcp.NewServer(&mcp.Implementation{Name: "fake", Version: "1"}, nil)
	for _, name := range []string{
		"list_projects", "set_entry_image", "deploy_entry", "confirm", "entry_status", "entry_logs",
		"restart_entry", "rollback_entry", "stop_entry", "remove_entry", "list_services", "list_hosts", "query_metrics", "host_disk_usage",
	} {
		server.AddTool(&mcp.Tool{Name: name, InputSchema: json.RawMessage(`{"type":"object"}`)}, f.tool)
	}
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		ok := f.access != "" && r.Header.Get("Authorization") == "Bearer "+f.access
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func (f *fakeDeploybot) token(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch r.FormValue("grant_type") {
	case "urn:ietf:params:oauth:grant-type:token-exchange":
		f.exchange(w, r)
		return
	case "authorization_code":
		if r.FormValue("code") != "good-code" || r.FormValue("code_verifier") == "" || r.FormValue("resource") != f.URL+"/mcp" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
			return
		}
	case "refresh_token":
		if f.refresh == "" || r.FormValue("refresh_token") != f.refresh {
			f.refresh, f.access = "", "" // reuse revokes the family
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
			return
		}
	}
	f.issued++
	f.refresh, f.access = "refresh-"+string(rune('a'+f.issued)), "access-"+string(rune('a'+f.issued))
	if f.onRotate != nil {
		f.onRotate(f.refresh)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"access_token": f.access, "refresh_token": f.refresh, "token_type": "Bearer", "expires_in": 3600, "scope": "deploybot"})
}

func seatID(slug string) string {
	return "22222222-2222-4222-8222-0000000000" + strings.TrimPrefix(slug, "demo-s")
}

func (f *fakeDeploybot) tool(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var in struct {
		Project string `json:"project_id"`
		Entry   string `json:"entry"`
		Host    string `json:"host_id"`
		Image   string `json:"image"`
		Digest  string `json:"digest"`
		Key     string `json:"idempotency_key"`
		Plan    string `json:"confirmation_id"`
		Metric  string `json:"metric"`
	}
	if err := json.Unmarshal(req.Params.Arguments, &in); err != nil {
		return nil, err
	}
	name := req.Params.Name
	f.mu.Lock()
	f.tools = append(f.tools, name)
	f.mu.Unlock()
	answer := func(v any) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}, StructuredContent: v}, nil
	}
	refuse := func(text string) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}, IsError: true}, nil
	}
	slug := ""
	for n := 1; n <= seatCount; n++ {
		if in.Project == seatID(seatSlug(n)) {
			slug = seatSlug(n)
		}
	}
	switch name {
	case "list_projects":
		f.mu.Lock()
		defer f.mu.Unlock()
		projects := []map[string]string{}
		for _, s := range f.slugs {
			projects = append(projects, map[string]string{"slug": s, "id": seatID(s), "org_id": "org-demo", "role": "admin", "via": f.via})
		}
		orgs := []map[string]string{}
		for _, id := range f.orgs {
			orgs = append(orgs, map[string]string{"id": id, "role": "owner"})
		}
		return answer(map[string]any{"projects": projects, "orgs": orgs})
	case "confirm":
		f.mu.Lock()
		run := f.plans[in.Plan+in.Key]
		delete(f.plans, in.Plan+in.Key)
		f.mu.Unlock()
		if run == nil {
			return refuse("conflict: this confirmation is not valid")
		}
		return answer(run())
	case "list_services":
		return answer(map[string]any{"items": []any{}})
	case "list_hosts", "query_metrics", "host_disk_usage":
		f.mu.Lock()
		defer f.mu.Unlock()
		text := map[string]string{"list_hosts": f.hosts, "query_metrics": f.metrics[in.Metric], "host_disk_usage": f.disks}[name]
		if text == "" || (name == "list_hosts" && slug == "") || (name != "list_hosts" && in.Host != f.bot.cfg.HostID) {
			return refuse("not_found: no such host")
		}
		return answer(json.RawMessage(text))
	}
	if slug == "" || in.Entry != entryName {
		return refuse("not_found: no such project")
	}
	if name != "set_entry_image" && in.Host != f.bot.cfg.HostID {
		return refuse("not_found: no such host")
	}
	switch name {
	case "entry_status":
		st, _ := f.bot.status(ctx, slug)
		return answer(st)
	case "entry_logs":
		lines, _ := f.bot.logs(ctx, slug)
		return answer(map[string]any{"lines": lines})
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	id := "plan-" + name + "-" + slug
	f.plans[id+in.Key] = func() confirmed {
		if name == "set_entry_image" {
			v := f.bot.cfg.versionOf(strings.TrimPrefix(in.Image, imageRepo+"@"))
			_ = f.bot.setImage(ctx, slug, v)
			return confirmed{}
		}
		out, _ := f.bot.onHost(ctx, slug, name, map[string]any{"digest": in.Digest})
		return out
	}
	return answer(map[string]any{"confirmation_id": id, "plan": "a plan"})
}
