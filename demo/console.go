package demo

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/more-than-code/product-kit/server/httpx"
	"github.com/more-than-code/product-kit/server/webui"
)

// The visitor's own project in the real console, view only
// (docs/spec-public-demo.md, Part B). This server serves the console's build
// at /projects/{id} to the browser whose cookie holds that project's seat, and
// answers the few /v1 requests that page makes. The project always comes from
// the cookie. What reaches the browser is built from the fields listed here,
// never the API's answer with some taken out, so a new field stays out.

const (
	consolePrefix = "/projects/"
	hostPrefix    = "/hosts/"
	// keepFor is how old an answer of the API may be. It is kept with the
	// visit, so the next visitor never gets it.
	keepFor = 5 * time.Second
	// viewTimeout ends one read of the API.
	viewTimeout = 10 * time.Second
	// tokenRest renews a view-only token this long before it ends.
	tokenRest = 30 * time.Second
	maxAnswer = 4 << 20
	// noOne stands for every person in what the console shows.
	noOne = "00000000-0000-4000-8000-000000000001"
	// copyID names the row of the seat's app, which has no id here.
	copyID = "00000000-0000-4000-8000-000000000002"
)

var (
	errNotThere  = errors.New("not_found")
	errSignedOut = errors.New("the view-only token was refused")
)

// visit is one visitor's time in a seat, for the console. It goes with them.
type visit struct {
	slug    string
	project string
	began   time.Time

	mu        sync.Mutex
	token     string // the view-only token of the project
	tokenEnds time.Time
	kept      map[string]keptAnswer
}

type keptAnswer struct {
	at   time.Time
	body json.RawMessage
}

// glance is what the pool knows of a visitor's seat at one moment.
type glance struct {
	*visit
	left      time.Duration
	status    entryStatus
	digest    string // of the version that runs, "" when it is none of ours
	health    string
	checkedAt time.Time
	lines     []string
}

// glance is the seat a session's secret opens, for the console.
func (p *pool) glance(token string) (glance, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.find(token)
	if s == nil || s.visit == nil {
		return glance{}, false
	}
	g := glance{
		visit: s.visit, left: time.Until(s.ends), status: s.last, digest: p.cfg.Digests[s.current],
		health: s.healthNow(), checkedAt: s.checkedAt, lines: append([]string{}, s.lines...),
	}
	// The last action may be newer than the last read.
	if g.status.State = s.container; s.container == "" {
		g.status.State = "missing"
	}
	return g, true
}

// console serves the page and its reads.
type console struct {
	pool   *pool
	grant  *grant
	api    string
	hostID string
	chat   bool // whether a visit comes with the chat
	files  fs.FS
	page   http.Handler
	client *http.Client
	runsOn *machine  // what the server is
	charts *readings // how busy it was
}

// newConsole reads the API of cfg with view-only tokens made from g.
func newConsole(cfg config, p *pool, g *grant, files fs.FS, m *machine, charts *readings) *console {
	return &console{
		pool: p, grant: g, api: cfg.APIOrigin, hostID: cfg.HostID, chat: cfg.chatKey != "", files: files, runsOn: m, charts: charts,
		page: webui.Handler(files, webui.Options{
			Header: http.Header{"Content-Security-Policy": {headerCSP}},
			Pages:  []string{"200.html", "index.html"},
			Page:   markPage,
		}),
		client: &http.Client{
			Timeout: viewTimeout,
			// A redirect would hand the token to its target.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

var manifestLink = regexp.MustCompile(`<link rel="manifest"[^>]*>`)

// markPage tells the console that it is in the demo (console/src/lib/demo.ts)
// and keeps a browser from offering to install it.
func markPage(_ *http.Request, page []byte) []byte {
	page = manifestLink.ReplaceAll(page, nil)
	return bytes.Replace(page, []byte("<head>"), []byte(`<head><meta name="deploybot-demo" content="1">`), 1)
}

// bothBuilds is the demo page's build with the console's own scripts and
// styles beside it. Both builds use /_app/, where every file but version.json
// has its content's hash in its name.
type bothBuilds struct{ page, console fs.FS }

func (b bothBuilds) Open(name string) (fs.File, error) {
	f, err := b.page.Open(name)
	if errors.Is(err, fs.ErrNotExist) && strings.HasPrefix(name, "_app/") {
		return b.console.Open(name)
	}
	return f, err
}

func (c *console) register(limited, outer *http.ServeMux) {
	const entry = "/v1/projects/{id}/catalog/" + entryName + "/"
	reads := map[string]func(context.Context, glance, *http.Request) (any, error){
		"GET /v1/me":                        c.me,
		"GET /v1/projects/{id}":             c.project,
		"GET /v1/projects/{id}/hosts":       c.hosts,
		"GET /v1/projects/{id}/catalog":     c.catalog,
		"GET /v1/projects/{id}/services":    c.services,
		"GET /v1/projects/{id}/routes":      c.routes,
		"GET /v1/projects/{id}/env-sets":    c.envSets,
		"GET " + entry + "deploys":          c.deploys,
		"POST " + entry + "status":          c.status,
		"POST " + entry + "logs":            c.logs,
		"GET " + entry + "deploys/{deploy}": c.deploy,
	}
	for pattern, read := range reads {
		limited.HandleFunc(pattern, c.answer(read, func(g glance) string { return g.project }))
	}
	for pattern, read := range map[string]func(context.Context, glance, *http.Request) (any, error){
		"GET /v1/hosts/{id}":         c.oneHost,
		"GET /v1/hosts/{id}/metrics": c.metrics,
		"GET /v1/hosts/{id}/disks":   c.disks,
	} {
		limited.HandleFunc(pattern, c.answer(read, func(glance) string { return c.hostID }))
	}
	// Every other path and method, each write included.
	limited.HandleFunc("/v1/", func(w http.ResponseWriter, _ *http.Request) { envelope(w, http.StatusNotFound, "not_found", nil) })
	// The two pages of the console that exist here: the visitor's project and
	// the server it runs on.
	for prefix, theirs := range map[string]func(glance) string{
		consolePrefix: func(g glance) string { return g.project },
		hostPrefix:    func(glance) string { return c.hostID },
	} {
		outer.HandleFunc("GET "+prefix+"{id}", func(w http.ResponseWriter, r *http.Request) {
			if g, ok := c.pool.glance(cookie(r, sessionCookie)); !ok || r.PathValue("id") != theirs(g) {
				http.Redirect(w, r, "/", http.StatusSeeOther)
				return
			}
			c.page.ServeHTTP(w, r)
		})
		outer.Handle(prefix, http.RedirectHandler("/", http.StatusSeeOther))
	}
}

// envelope answers in the API's own form.
func envelope(w http.ResponseWriter, status int, code string, payload any) {
	msg := code
	if code == "ok" {
		msg = ""
	}
	httpx.WriteJSON(w, status, map[string]any{"code": code, "msg": msg, "payload": payload})
}

// answer runs a read for the one id the visitor may name, which theirs tells:
// their own project, or the demo's server. The seat is looked up
// again before the answer goes out: a visit may end while the API is asked.
func (c *console) answer(read func(context.Context, glance, *http.Request) (any, error), theirs func(glance) string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := cookie(r, sessionCookie)
		g, ok := c.pool.glance(token)
		if !ok {
			envelope(w, http.StatusUnauthorized, "unauthorized", nil)
			return
		}
		if id := r.PathValue("id"); id != "" && id != theirs(g) {
			envelope(w, http.StatusNotFound, "not_found", nil)
			return
		}
		out, err := read(r.Context(), g, r)
		if now, ok := c.pool.glance(token); !ok || now.visit != g.visit {
			envelope(w, http.StatusUnauthorized, "unauthorized", nil)
			return
		}
		switch {
		case err == nil:
			envelope(w, http.StatusOK, "ok", out)
		case errors.Is(err, errNotThere):
			envelope(w, http.StatusNotFound, "not_found", nil)
		default:
			if r.Context().Err() != nil {
				return // the page went away
			}
			c.pool.log.Warn("the console could not read the API", "seat", g.slug, "err", err)
			envelope(w, http.StatusServiceUnavailable, "unavailable", nil)
		}
	}
}

// read fills into with an answer of the API for path under the visit's own
// project, at most keepFor old.
func (c *console) read(ctx context.Context, v *visit, path string, into any) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	kept, ok := v.kept[path]
	if !ok || time.Since(kept.at) >= keepFor {
		body, err := c.fetch(ctx, v, path)
		if errors.Is(err, errSignedOut) {
			v.token = "" // it ended early, with the grant or a restart of the API
			body, err = c.fetch(ctx, v, path)
		}
		if err != nil {
			return err
		}
		kept = keptAnswer{time.Now(), body}
		v.kept[path] = kept
	}
	if json.Unmarshal(kept.body, into) != nil {
		return errors.New("the answer was not usable")
	}
	return nil
}

func (c *console) fetch(ctx context.Context, v *visit, path string) (json.RawMessage, error) {
	if v.token == "" || time.Until(v.tokenEnds) < tokenRest {
		token, life, err := c.grant.viewToken(ctx, v.project)
		if err != nil {
			return nil, err
		}
		v.token, v.tokenEnds = token, time.Now().Add(life)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.api+"/v1/projects/"+v.project+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+v.token)
	res, err := c.client.Do(req)
	if err != nil {
		return nil, errors.New("no answer from the API")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return nil, errSignedOut
	case http.StatusNotFound:
		return nil, errNotThere
	default:
		return nil, fmt.Errorf("the API answered %d", res.StatusCode)
	}
	var out struct {
		Payload json.RawMessage `json:"payload"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(&out) != nil || len(out.Payload) == 0 {
		return nil, errors.New("the answer was not usable")
	}
	return out.Payload, nil
}

type projectView struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Slug      string    `json:"slug"`
	Role      string    `json:"role"`
	Via       string    `json:"via"`
	CreatedAt time.Time `json:"created_at"`
}

// me is made up: a visitor has no account.
func (c *console) me(_ context.Context, g glance, _ *http.Request) (any, error) {
	return map[string]any{
		"user":     map[string]any{"id": noOne, "name": "Demo visitor", "email": "", "avatar_url": nil},
		"orgs":     []any{},
		"projects": []projectView{{g.visit.project, g.slug, g.slug, "viewer", "member", g.began}},
		"demo":     map[string]any{"ends_in_seconds": g.left.Seconds(), "back_url": "/", "chat": c.chat, "host_id": c.hostID},
	}, nil
}

func (c *console) project(ctx context.Context, g glance, _ *http.Request) (any, error) {
	var p struct {
		Name      string    `json:"name"`
		CreatedAt time.Time `json:"created_at"`
	}
	if err := c.read(ctx, g.visit, "", &p); err != nil {
		return nil, err
	}
	return projectView{g.visit.project, p.Name, g.slug, "viewer", "member", p.CreatedAt}, nil
}

// hostView is the demo server. What the console also needs of a host is left
// empty, and the day it joined is the visit's start.
type hostView struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Status     string    `json:"status"`
	NodeType   string    `json:"node_type"`
	OS         string    `json:"os"`
	Arch       string    `json:"arch"`
	AlwaysOn   bool      `json:"always_on"`
	EnrolledAt time.Time `json:"enrolled_at"`
	Access     string    `json:"access_level"`
	// LastSeen is a time, so nothing else can come through it.
	LastSeen *time.Time `json:"last_seen_at"`
}

func (c *console) host(ctx context.Context, g glance) (hostView, error) {
	var list struct {
		Items []struct {
			ID       string     `json:"id"`
			Name     string     `json:"name"`
			Status   string     `json:"status"`
			LastSeen *time.Time `json:"last_seen_at"`
		} `json:"items"`
	}
	if err := c.read(ctx, g.visit, "/hosts", &list); err != nil {
		return hostView{}, err
	}
	for _, h := range list.Items {
		if h.ID == c.hostID {
			return hostView{ID: h.ID, Name: h.Name, Status: h.Status, AlwaysOn: true, EnrolledAt: g.began, Access: "deploy", LastSeen: h.LastSeen}, nil
		}
	}
	return hostView{}, errNotThere
}

func (c *console) hosts(ctx context.Context, g glance, _ *http.Request) (any, error) {
	h, err := c.host(ctx, g)
	return list(h), err
}

// hostSpecs is what the console shows of what the server is. The demo page's
// card holds the same fields (hostCard).
type hostSpecs struct {
	Provider    *string    `json:"provider"`
	Region      *string    `json:"region"`
	Place       *hostPlace `json:"place"`
	CPUs        *int       `json:"cpus"`
	CPUModel    *string    `json:"cpu_model"`
	CPUMHz      *int       `json:"cpu_mhz"`
	MemoryBytes *int64     `json:"memory_bytes"`
	OSName      *string    `json:"os_name"`
}

func (c *console) oneHost(ctx context.Context, g glance, _ *http.Request) (any, error) {
	h, err := c.host(ctx, g)
	if err != nil {
		return nil, err
	}
	out := struct {
		hostView
		Specs *hostSpecs `json:"specs"`
	}{hostView: h}
	if m := c.runsOn.shown(false); m != nil {
		out.Specs = &hostSpecs{m.Provider, m.Region, m.Place, m.CPUs, m.CPUModel, m.CPUMHz, m.MemoryBytes, m.OSName}
	}
	return out, nil
}

// metrics is one chart. from and to only choose one of the ranges.
func (c *console) metrics(ctx context.Context, _ glance, r *http.Request) (any, error) {
	q := r.URL.Query()
	metric := q.Get("m")
	read, err := c.charts.get(ctx, metric, spanOf(q.Get("from"), q.Get("to")))
	return struct {
		Metric string `json:"m"`
		reading
	}{metric, read}, err
}

// disks is the main disk. How full it is shows in its chart.
func (c *console) disks(context.Context, glance, *http.Request) (any, error) {
	if m := c.runsOn.shown(false); m != nil && m.DiskBytes != nil {
		return list(map[string]any{"path": "/", "fstype": "", "total": m.DiskBytes}), nil
	}
	return list(), nil
}

func list(items ...any) map[string]any {
	return map[string]any{"items": append([]any{}, items...), "next_cursor": nil}
}

type portView struct {
	Host      int  `json:"host"`
	Container int  `json:"container"`
	Public    bool `json:"public"`
}

func (c *console) catalog(ctx context.Context, g glance, _ *http.Request) (any, error) {
	var entries struct {
		Items []struct {
			ID        string    `json:"id"`
			Name      string    `json:"name"`
			SpecHash  string    `json:"spec_hash"`
			CreatedAt time.Time `json:"created_at"`
			UpdatedAt time.Time `json:"updated_at"`
			Deployed  time.Time `json:"last_deployed_at"`
			Spec      struct {
				Image   string     `json:"image"`
				Ports   []portView `json:"ports"`
				Memory  *int       `json:"memory_mb"`
				EnvSets []string   `json:"env_sets"`
			} `json:"spec"`
		} `json:"items"`
	}
	if err := c.read(ctx, g.visit, "/catalog", &entries); err != nil {
		return nil, err
	}
	for _, e := range entries.Items {
		if e.Name != entryName {
			continue
		}
		var deployed *time.Time
		if !e.Deployed.Before(g.began) {
			deployed = &e.Deployed
		}
		sets := []string{}
		if slices.Contains(e.Spec.EnvSets, seatEnv.Name) {
			sets = append(sets, seatEnv.Name)
		}
		return list(map[string]any{
			"id": e.ID, "project_id": g.visit.project, "name": entryName, "kind": "image",
			"spec": map[string]any{
				"kind": "service", "image": e.Spec.Image, "command": nil, "entrypoint": nil, "ports": append([]portView{}, e.Spec.Ports...),
				"env": struct{}{}, "env_sets": sets, "secret_env": struct{}{}, "volumes": []any{}, "files": []any{},
				"restart": "unless-stopped", "user": "", "memory_mb": e.Spec.Memory,
			},
			"spec_hash": e.SpecHash, "command_display": e.Spec.Image, "created_by": noOne, "created_at": e.CreatedAt, "updated_at": e.UpdatedAt,
			"my_actions": []string{"logs", "status"}, "last_deployed_at": deployed,
		}), nil
	}
	return list(), nil
}

//go:embed entries/seat-env.json
var seatEnvFile []byte

// seatEnv is the env set every seat's entry was set up with. A secret has no
// value here, and the server never learns it.
var seatEnv = func() (set struct {
	Name string `json:"name"`
	Keys []struct {
		Key    string  `json:"key"`
		Secret bool    `json:"is_secret"`
		Value  *string `json:"value"`
	} `json:"keys"`
}) {
	if err := json.Unmarshal(seatEnvFile, &set); err != nil {
		panic(err) // a test reads it
	}
	return set
}()

// envSets shows that set while the entry really uses it. The view-only token
// can't read env sets, and does not need to.
func (c *console) envSets(ctx context.Context, g glance, _ *http.Request) (any, error) {
	var entries struct {
		Items []struct {
			Name string `json:"name"`
			Spec struct {
				EnvSets []string `json:"env_sets"`
			} `json:"spec"`
		} `json:"items"`
	}
	if err := c.read(ctx, g.visit, "/catalog", &entries); err != nil {
		return nil, err
	}
	for _, e := range entries.Items {
		if e.Name == entryName && slices.Contains(e.Spec.EnvSets, seatEnv.Name) {
			keys := []any{}
			for _, k := range seatEnv.Keys {
				keys = append(keys, map[string]any{"key": k.Key, "is_secret": k.Secret, "value": k.Value})
			}
			return list(map[string]any{"name": seatEnv.Name, "keys": keys, "updated_at": g.began, "updated_by": noOne, "used_by": []string{entryName}}), nil
		}
	}
	return list(), nil
}

// services is the seat's app as the demo page shows it, not the API's list:
// that one still holds the last visitor's app until the server's next report.
func (c *console) services(ctx context.Context, g glance, _ *http.Request) (any, error) {
	items := []any{}
	if g.status.State != "missing" {
		h, err := c.host(ctx, g)
		if err != nil {
			return nil, err
		}
		health := map[string]any{"status": "unknown", "last_checked_at": nil, "latency_ms": nil, "source": "docker"}
		if g.status.State == "running" && g.health != "checking" {
			health["status"], health["last_checked_at"] = g.health, g.checkedAt
		}
		items = append(items, map[string]any{
			"id": copyID, "project_id": g.visit.project, "project_name": g.slug, "host_id": h.ID, "host_name": h.Name, "host_status": h.Status,
			"name": entryName, "display_name": nil, "owner_user": nil, "kind": "container", "source": "owned", "catalog_entry": entryName,
			"container_name": g.status.Container, "image_digest": orNull(g.digest), "ports": g.ports(), "health": health, "health_checks": []any{},
			"last_seen_at": g.checkedAt, "gone_at": nil,
		})
	}
	return map[string]any{"items": items, "total": len(items), "next_cursor": nil, "prev_cursor": nil}, nil
}

func (g glance) ports() []int { return append([]int{}, g.status.Ports...) }

func orNull(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (c *console) routes(ctx context.Context, g glance, _ *http.Request) (any, error) {
	var routes struct {
		Items []struct {
			Entry    string `json:"entry"`
			Hostname string `json:"hostname"`
			Path     string `json:"path_prefix"`
			Port     int    `json:"port"`
			State    string `json:"state"`
		} `json:"items"`
	}
	if err := c.read(ctx, g.visit, "/routes", &routes); err != nil {
		return nil, err
	}
	items := []any{}
	for _, r := range routes.Items {
		if r.Entry == entryName {
			items = append(items, map[string]any{"entry": entryName, "hostname": r.Hostname, "path_prefix": r.Path, "port": r.Port, "state": r.State, "host_id": c.hostID})
		}
	}
	return list(items...), nil
}

// deployView is one deploy. It is also what is read of the API's answer.
type deployView struct {
	ID         string     `json:"id"`
	EntryID    string     `json:"entry_id"`
	HostID     string     `json:"host_id"`
	Digest     *string    `json:"digest"`
	SpecHash   string     `json:"spec_hash"`
	Outcome    string     `json:"outcome"`
	ExitCode   *int       `json:"exit_code"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
	By         string     `json:"by"`
	Via        string     `json:"via"`
	EndsBy     *time.Time `json:"ends_by"`
	Reason     *string    `json:"reason"`
}

// mine are the deploys of this visit, newest first.
func (c *console) mine(ctx context.Context, g glance) ([]deployView, error) {
	var all struct {
		Items []deployView `json:"items"`
	}
	if err := c.read(ctx, g.visit, "/catalog/"+entryName+"/deploys?host_id="+c.hostID, &all); err != nil {
		return nil, err
	}
	out := []deployView{}
	for _, d := range all.Items {
		if !d.StartedAt.Before(g.began) && d.HostID == c.hostID {
			d.By = noOne
			out = append(out, d)
		}
	}
	return out, nil
}

func (c *console) deploys(ctx context.Context, g glance, _ *http.Request) (any, error) {
	items, err := c.mine(ctx, g)
	return map[string]any{"items": items, "next_cursor": nil}, err
}

// deploy is one deploy of this visit with its log.
func (c *console) deploy(ctx context.Context, g glance, r *http.Request) (any, error) {
	items, err := c.mine(ctx, g)
	if err != nil {
		return nil, err
	}
	for _, d := range items {
		// The id that goes to the API is the API's own, not the visitor's text.
		if d.ID != r.PathValue("deploy") || !uuidPattern.MatchString(d.ID) {
			continue
		}
		var one struct {
			Lines []string `json:"lines"`
		}
		if err := c.read(ctx, g.visit, "/catalog/"+entryName+"/deploys/"+d.ID+"?host_id="+c.hostID, &one); err != nil {
			return nil, err
		}
		return map[string]any{"deploy": d, "lines": one.Lines}, nil
	}
	return nil, errNotThere
}

// status and logs come from the seat's own copy, so the console asks nothing
// more of the demo server. What the request's body says is not read.
func (c *console) status(_ context.Context, g glance, _ *http.Request) (any, error) {
	return map[string]any{
		"container": orNull(g.status.Container), "state": g.status.State, "exit_code": g.status.ExitCode, "restart_count": g.status.Restarts,
		"started_at": g.status.StartedAt, "digest": orNull(g.digest), "ports": g.ports(),
	}, nil
}

func (c *console) logs(_ context.Context, g glance, _ *http.Request) (any, error) {
	return map[string]any{"container": orNull(g.status.Container), "lines": g.lines, "truncated": false}, nil
}

// viewToken is a view-only token for one project (oauth-v1 v1.7), made from
// the demo account's own access token. It stays in memory and is never logged.
func (g *grant) viewToken(ctx context.Context, project string) (token string, life time.Duration, err error) {
	access, err := g.token(ctx)
	if err != nil {
		return "", 0, err
	}
	g.mu.Lock()
	client := g.saved.ClientID
	g.mu.Unlock()
	const kind = "urn:ietf:params:oauth:token-type:access_token"
	form := url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:token-exchange"}, "client_id": {client}, "scope": {"project_view"},
		"project_id": {project}, "resource": {g.api}, "subject_token": {access}, "subject_token_type": {kind},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.api+"/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := g.client.Do(req)
	if err != nil {
		return "", 0, errors.New("no answer to the token exchange")
	}
	defer res.Body.Close()
	var out struct {
		Token string `json:"access_token"`
		Life  int    `json:"expires_in"`
		Scope string `json:"scope"`
		Error string `json:"error"`
	}
	bad := json.NewDecoder(io.LimitReader(res.Body, maxBody)).Decode(&out) != nil
	switch {
	case res.StatusCode != http.StatusOK && out.Error == "unauthorized_client":
		return "", 0, errors.New("the API does not give this client view-only tokens; name it in BOT_API_PROJECT_VIEW_CLIENTS")
	case bad || res.StatusCode != http.StatusOK || out.Token == "" || out.Scope != "project_view":
		return "", 0, fmt.Errorf("the token exchange was refused (%d)", res.StatusCode)
	}
	return out.Token, time.Duration(out.Life) * time.Second, nil
}
