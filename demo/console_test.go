package demo

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

var consoleBuild = fstest.MapFS{
	"200.html":                      {Data: []byte(`<!doctype html><html><head><link rel="manifest" href="/manifest.webmanifest" /></head><body>the console</body></html>`)},
	"_app/immutable/console.abc.js": {Data: []byte("console")},
	"llms.txt":                      {Data: []byte("the console's")},
}

const (
	marker   = "leak-me"
	otherID  = "99999999-9999-4999-8999-999999999999"
	entryID  = "33333333-3333-4333-8333-333333333333"
	thisOne  = "44444444-4444-4444-8444-444444444441"
	before   = "44444444-4444-4444-8444-444444444442"
	viewPath = "/v1/projects/"
	specHash = "abababababababababababababababababababababababababababababababab"
)

// view is the API's side of the console: the token exchange and the reads,
// with a marker in every field that must not reach the browser.
type view struct {
	exchanges int
	reads     []string
	refuse    int  // how many reads answer 401
	off       bool // the setting does not name the client
	began     time.Time
}

func (f *fakeDeploybot) exchange(w http.ResponseWriter, r *http.Request) {
	project := r.FormValue("project_id")
	switch {
	case f.view.off:
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":"unauthorized_client"}`)
	case r.FormValue("subject_token") != f.access || r.FormValue("client_id") != "client-1" || r.FormValue("scope") != "project_view" || r.FormValue("resource") != f.URL:
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
	default:
		f.view.exchanges++
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "view-" + project, "expires_in": 300, "scope": "project_view", "token_type": "Bearer"})
	}
}

func (f *fakeDeploybot) read(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	project, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, viewPath), "/")
	f.view.reads = append(f.view.reads, r.Method+" "+project+" "+rest)
	if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer view-"+project || f.view.refuse > 0 {
		f.view.refuse--
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	deploy := func(id string, at time.Time) string {
		return fmt.Sprintf(`{"id":%q,"entry_id":%q,"host_id":%q,"digest":%q,"spec_hash":"`+specHash+`","outcome":"succeeded","exit_code":null,"started_at":%q,"finished_at":%q,"by":%q,"via":"mcp","ends_by":null,"reason":null,"final_status":{"x":%q},"new":%q}`,
			id, entryID, f.bot.cfg.HostID, digestOf("1"), at.Format(time.RFC3339Nano), at.Format(time.RFC3339Nano), otherID, marker, marker)
	}
	old, now := f.view.began.Add(-time.Minute), f.view.began.Add(time.Second)
	host := fmt.Sprintf(`{"id":%q,"name":"demo-host","status":"online","org_id":%q,"node_type":%q,"os":%q,"arch":%q,"always_on":true,"last_seen_at":"2026-02-03T04:05:06Z","private_address":%q,"enrolled_at":"2026-01-02T03:04:05Z","access":[{"project_name":%q}],"programs":{"projects":[%q]},"specs":{"cpu_model":%q},"agent_version":%q}`,
		f.bot.cfg.HostID, otherID, marker, marker, marker, marker, marker, marker, marker, marker)
	answers := map[string]string{
		"":      fmt.Sprintf(`{"id":%q,"org_id":%q,"name":"Seat","slug":%q,"role":"viewer","via":"member","created_at":"2026-01-02T03:04:05Z","org_name":%q}`, project, otherID, marker, marker),
		"hosts": fmt.Sprintf(`{"items":[{"id":%q,"name":%q,"status":"online"},%s]}`, otherID, marker, host),
		"catalog": fmt.Sprintf(`{"items":[{"name":%q},{"id":%q,"project_id":%q,"name":"app","kind":"image","spec_hash":"`+specHash+`","command_display":%q,"created_by":%q,"created_at":"2026-01-02T03:04:05Z","updated_at":"2026-01-02T03:04:05Z","last_deployed_at":%q,"my_actions":[%q],"spec":{"image":"`+imageRepo+`:v1","ports":[{"host":18101,"container":8080,"public":false,"x":%q}],"env":{"A":%q},"env_sets":[%q,"app"],"memory_mb":64}}]}`,
			marker, entryID, otherID, marker, otherID, old.Format(time.RFC3339Nano), marker, marker, marker, marker),
		"routes":                         fmt.Sprintf(`{"items":[{"entry":"app","hostname":"s01.demo.example.com","path_prefix":"/","port":18101,"state":"live","host_id":%q,"x":%q},{"entry":"other","hostname":%q}]}`, otherID, marker, marker),
		"catalog/app/deploys":            `{"items":[` + deploy(thisOne, now) + "," + deploy(before, old) + `]}`,
		"catalog/app/deploys/" + thisOne: `{"deploy":` + deploy(thisOne, now) + `,"lines":["it started"],"x":"` + marker + `"}`,
	}
	body, ok := answers[rest]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	_, _ = io.WriteString(w, `{"code":"ok","msg":"`+marker+`","payload":`+body+`}`)
}

func newConsoleApp(t *testing.T) (*app, *visitor, string) {
	a := newApp(t, fastTiming, func(c *config) { c.Console = true })
	a.ready()
	a.f.mu.Lock()
	a.f.view.began = time.Now()
	a.f.mu.Unlock()
	me := &visitor{a: a, address: "198.51.100.1"}
	return a, me, me.console()
}

// console takes a seat and is its project's id.
func (v *visitor) console() string {
	v.a.t.Helper()
	path, _ := v.join().body["console"].(string)
	id, ok := strings.CutPrefix(path, consolePrefix)
	if !ok || !uuidPattern.MatchString(id) {
		v.a.t.Fatalf("console: %q", path)
	}
	return id
}

func payload(t *testing.T, r reply) map[string]any {
	t.Helper()
	p, ok := r.body["payload"].(map[string]any)
	if r.status != 200 || r.body["code"] != "ok" || !ok {
		t.Fatalf("answer %d %s", r.status, r.text)
	}
	return p
}

func items(t *testing.T, r reply) []any {
	t.Helper()
	out, ok := payload(t, r)["items"].([]any)
	if !ok {
		t.Fatalf("no items: %s", r.text)
	}
	return out
}

func apiReads(a *app) []string {
	a.f.mu.Lock()
	defer a.f.mu.Unlock()
	return slices.Clone(a.f.view.reads)
}

func TestConsoleShowsOnlyTheVisitorsProject(t *testing.T) {
	a, me, id := newConsoleApp(t)
	page := me.do("GET", consolePrefix+id, "", nil)
	if page.status != 200 || !strings.Contains(page.text, `<meta name="deploybot-demo"`) || strings.Contains(page.text, "manifest") ||
		page.header.Get("Content-Security-Policy") != headerCSP || page.header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("page %d %v %s", page.status, page.header, page.text)
	}
	if got := me.do("GET", "/_app/immutable/console.abc.js", "", nil); got.text != "console" {
		t.Errorf("the console's script: %d %s", got.status, got.text)
	}
	if got := me.do("GET", "/llms.txt", "", nil).text; strings.Contains(got, "console's") {
		t.Error("another file of the console is served")
	}

	if got := items(t, me.do("GET", viewPath+id+"/services", "", nil)); len(got) != 0 {
		t.Errorf("before the first deploy: %v", got)
	}
	want(t, me.do("POST", "/demo/action", `{"action":"deploy","version":"v1"}`, nil), 202, "")
	a.until("version 1 runs and its log is read", func() bool {
		s := me.seat()
		return len(s["lines"].([]any)) > 0 && s["container"] == "running" && s["version"] == "v1" && s["action"].(map[string]any)["state"] == "done"
	})

	base := viewPath + id
	replies := map[string]reply{}
	for _, path := range []string{"/v1/me", base, base + "/hosts", base + "/catalog", base + "/services?view=deploybot&x=" + otherID, base + "/routes", base + "/env-sets", base + "/catalog/app/deploys?host_id=" + otherID, base + "/catalog/app/deploys/" + thisOne} {
		replies[path] = me.do("GET", path, "", nil)
	}
	for _, path := range []string{base + "/catalog/app/status", base + "/catalog/app/logs"} {
		replies[path] = me.do("POST", path, `{"host_id":"`+otherID+`","lines":9999}`, nil)
	}
	for path, r := range replies {
		payload(t, r)
		for _, bad := range []string{marker, otherID, "@example", before, "2026-01-02T03:04:05Z\",\"enrolled"} {
			if strings.Contains(r.text, bad) {
				t.Errorf("%s holds %q: %s", path, bad, r.text)
			}
		}
	}
	// The visitor's account is the demo's: its address is nobody's business (api-v1 v1.131).
	if _, named := payload(t, replies["/v1/me"])["account"]; named {
		t.Error("the visitor gets the name of the demo's account")
	}
	if demo := payload(t, replies["/v1/me"])["demo"].(map[string]any); demo["back_url"] != "/" || demo["chat"] != false || demo["ends_in_seconds"].(float64) <= 0 {
		t.Errorf("demo: %v", demo)
	}
	service := items(t, replies[base+"/services?view=deploybot&x="+otherID])[0].(map[string]any)
	if service["image_digest"] != digestOf("1") || service["host_name"] != "demo-host" || service["health"].(map[string]any)["status"] != "up" {
		t.Errorf("service: %v", service)
	}
	if sets := items(t, replies[base+"/env-sets"]); len(sets) != 1 || !strings.Contains(replies[base+"/env-sets"].text, `{"is_secret":true,"key":"API_KEY","value":null}`) {
		t.Errorf("env sets: %v", sets)
	}
	if entry := items(t, replies[base+"/catalog"])[0].(map[string]any); entry["last_deployed_at"] != nil {
		t.Errorf("a deploy from before the visit: %v", entry)
	}
	if got := items(t, replies[base+"/catalog/app/deploys?host_id="+otherID]); len(got) != 1 {
		t.Errorf("deploys: %v", got)
	}
	if got := payload(t, replies[base+"/catalog/app/logs"])["lines"]; fmt.Sprint(got) != "[serving v1]" {
		t.Errorf("logs: %v", got)
	}
	for _, r := range apiReads(a) {
		if !strings.HasPrefix(r, "GET "+id+" ") {
			t.Errorf("the API was asked %s", r)
		}
	}
}

// The seats are set up from these two files, and Settings shows the second.
func TestSettingsShowsWhatTheSeatsWereSetUpWith(t *testing.T) {
	var entry struct {
		EnvSets []string `json:"env_sets"`
	}
	file, err := os.ReadFile("entries/seat.json")
	if err != nil || json.Unmarshal(file, &entry) != nil || !slices.Equal(entry.EnvSets, []string{seatEnv.Name}) {
		t.Fatalf("seat.json: %v %v", entry, err)
	}
	for _, k := range seatEnv.Keys {
		if k.Secret != (k.Value == nil) {
			t.Errorf("%s: a secret has no value here, and a plain key has one", k.Key)
		}
	}
	if len(seatEnv.Keys) != 3 {
		t.Errorf("keys: %v", seatEnv.Keys)
	}
}

func TestConsoleSaysWhetherThereIsAChat(t *testing.T) {
	a := newApp(t, fastTiming, func(c *config) { c.Console, c.chatKey, c.ChatModel = true, testChatKey, defaultModel })
	a.ready()
	me := &visitor{a: a, address: "198.51.100.1"}
	me.console()
	if demo := payload(t, me.do("GET", "/v1/me", "", nil))["demo"].(map[string]any); demo["chat"] != true {
		t.Errorf("demo: %v", demo)
	}
}

func TestConsoleRefusesTheRest(t *testing.T) {
	a, me, id := newConsoleApp(t)
	other := &visitor{a: a, address: "198.51.100.2"}
	theirs := other.console()
	base := viewPath + id
	ownHost := "/v1/hosts/" + a.f.bot.cfg.HostID
	was := len(apiReads(a))
	for _, path := range []string{
		"GET /v1/orgs", "GET /v1/me/passkeys", "GET /v1/notifications", "PUT /v1/me/language", "DELETE " + base, "PATCH " + base, "GET " + base + "/members", "GET " + base + "/databases", "PUT " + base + "/env-sets/app", "GET " + base + "/env-sets/app", "GET " + base + "/files",
		"POST " + base + "/catalog", "GET " + base + "/catalog/other/deploys", "POST " + base + "/catalog/app/deploy", "POST " + base + "/catalog/app/stop", "GET " + base + "/catalog/app/status",
		"GET " + viewPath + theirs, "GET " + viewPath + theirs + "/catalog", "POST " + viewPath + theirs + "/catalog/app/logs", "GET /v1/",
		"GET /v1/hosts", "GET /v1/hosts/" + otherID, "GET /v1/hosts/" + id, "GET /v1/hosts/" + otherID + "/metrics?m=cpu", "GET /v1/hosts/" + otherID + "/disks",
		"GET " + ownHost + "/processes", "GET " + ownHost + "/services", "GET " + ownHost + "/files", "GET " + ownHost + "/alert-settings", "GET " + ownHost + "/agent-upgrades", "POST " + ownHost + "/snapshot", "PATCH " + ownHost, "DELETE " + ownHost,
		"GET " + ownHost + "/metrics", "GET " + ownHost + "/metrics?m=docker", "GET " + ownHost + "/metrics?m=cpu%26path%3D/data",
	} {
		method, p, _ := strings.Cut(path, " ")
		if r := me.do(method, p, "", nil); r.status != 404 || r.body["code"] != "not_found" {
			t.Errorf("%s: %d %s", path, r.status, r.text)
		}
	}
	if now := len(apiReads(a)); now != was {
		t.Errorf("%d of them reached the API", now-was)
	}
	if got := a.charts.reads(); len(got) != 0 {
		t.Errorf("charts were asked for: %v", got)
	}
	// Not this visit's deploy, and not an id at all.
	for _, d := range []string{before, otherID, "x%2F..%2F..%2Fmembers"} {
		if r := me.do("GET", base+"/catalog/app/deploys/"+d, "", nil); r.status != 404 {
			t.Errorf("deploy %s: %d", d, r.status)
		}
	}
	stranger := &visitor{a: a, address: "198.51.100.3"}
	for who, v := range map[string]*visitor{"a stranger": stranger, "another visitor": other} {
		if r := v.do("GET", consolePrefix+id, "", nil); r.status != 303 || r.header.Get("Location") != "/" {
			t.Errorf("%s gets the page: %d", who, r.status)
		}
	}
	if r := stranger.do("GET", "/v1/me", "", nil); r.status != 401 || r.body["code"] != "unauthorized" {
		t.Errorf("a stranger: %d %s", r.status, r.text)
	}
	for _, p := range []string{"/projects/", "/hosts/", hostPrefix + otherID, hostPrefix + id, hostPrefix + a.f.bot.cfg.HostID + "/x"} {
		if r := me.do("GET", p, "", nil); r.status != 303 {
			t.Errorf("%s: %d", p, r.status)
		}
	}
	if r := stranger.do("GET", hostPrefix+a.f.bot.cfg.HostID, "", nil); r.status != 303 || r.header.Get("Location") != "/" {
		t.Errorf("a stranger gets the server's page: %d", r.status)
	}
}

func TestConsoleEndsWithTheVisit(t *testing.T) {
	a, me, id := newConsoleApp(t)
	base := viewPath + id
	payload(t, me.do("GET", base, "", nil))
	payload(t, me.do("GET", base, "", nil))
	if got := apiReads(a); len(got) != 1 {
		t.Fatalf("two reads within 5 seconds asked the API %d times", len(got))
	}
	old := *me
	want(t, me.do("POST", "/demo/end", "{}", nil), 200, "")
	for _, path := range []string{"/v1/me", base, base + "/services"} {
		if r := old.do("GET", path, "", nil); r.status != 401 {
			t.Errorf("%s after the end: %d", path, r.status)
		}
	}
	if r := old.do("GET", consolePrefix+id, "", nil); r.status != 303 {
		t.Errorf("the page after the end: %d", r.status)
	}
	// The next visitor of the same seat gets nothing that was kept.
	a.until("the seat is free again", func() bool {
		a.pool.mu.Lock()
		defer a.pool.mu.Unlock()
		return a.pool.seats[0].state == free
	})
	next := &visitor{a: a, address: "198.51.100.9"}
	if got := next.console(); got != id {
		t.Fatalf("another seat: %s", got)
	}
	was := len(apiReads(a))
	payload(t, next.do("GET", base, "", nil))
	if len(apiReads(a)) != was+1 {
		t.Error("the next visitor got the last one's copy")
	}
	if r := old.do("GET", base, "", nil); r.status != 401 {
		t.Errorf("the last visitor reads the next one's visit: %d", r.status)
	}
}

func TestConsoleToken(t *testing.T) {
	a, me, id := newConsoleApp(t)
	base := viewPath + id
	set := func(f func(*view)) {
		a.f.mu.Lock()
		defer a.f.mu.Unlock()
		f(&a.f.view)
	}
	payload(t, me.do("GET", base, "", nil))
	payload(t, me.do("GET", base+"/hosts", "", nil))
	set(func(v *view) {
		if v.exchanges != 1 {
			t.Errorf("%d exchanges for two reads", v.exchanges)
		}
		v.refuse = 1
	})
	payload(t, me.do("GET", base+"/routes", "", nil)) // a token that ended early is made again
	set(func(v *view) {
		if v.exchanges != 2 {
			t.Errorf("%d exchanges after a refusal", v.exchanges)
		}
		v.refuse, v.off = 1, true
	})
	if r := me.do("GET", base+"/catalog", "", nil); r.status != 503 || r.body["code"] != "unavailable" {
		t.Errorf("without the setting: %d %s", r.status, r.text)
	}
	log := a.logs.String()
	if !strings.Contains(log, "BOT_API_PROJECT_VIEW_CLIENTS") || strings.Contains(log, "view-"+id) || strings.Contains(log, marker) {
		t.Errorf("log: %s", log)
	}
}

func TestConsoleOff(t *testing.T) {
	a := newApp(t, fastTiming, nil)
	a.ready()
	me := &visitor{a: a, address: "198.51.100.1"}
	if r := me.join(); r.body["console"] != nil {
		t.Errorf("the button shows: %v", r.body["console"])
	}
	id := seatID(seatSlug(1))
	for _, path := range []string{"/v1/me", viewPath + id, consolePrefix + id} {
		if r := me.do("GET", path, "", nil); r.body["code"] != nil || strings.Contains(r.text, "the console") {
			t.Errorf("%s: %d %s", path, r.status, r.text)
		}
	}
}

// The real page has what markPage changes.
func TestMarkPage(t *testing.T) {
	raw, err := os.ReadFile("../console/src/app.html")
	if err != nil {
		t.Fatal(err)
	}
	got := string(markPage(nil, raw))
	if !strings.Contains(string(raw), "manifest.webmanifest") || strings.Contains(got, "manifest.webmanifest") || strings.Count(got, `name="deploybot-demo"`) != 1 {
		t.Fatal(got)
	}
}
