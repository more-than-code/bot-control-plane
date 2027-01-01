package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Changes of the setup by card (docs/spec-deploy-agent.md, step 3).

func (aw *actionWorld) rows(t *testing.T, a store.AssistantAction) []string {
	t.Helper()
	var list []assistantField
	if err := json.Unmarshal(a.Changes, &list); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range list {
		out = append(out, f.Field+": "+f.From+" > "+f.To)
	}
	return out
}

func (aw *actionWorld) wantCard(t *testing.T, tool, input, kind, entry, level string, want ...string) store.AssistantAction {
	t.Helper()
	a := aw.card(t, tool, input)
	if a.Kind != kind || a.Entry != entry || a.Level != level || a.Plan == "" {
		t.Errorf("%s: %s of %s, %s: %q", tool, a.Kind, a.Entry, a.Level, a.Plan)
	}
	if got := aw.rows(t, a); !slices.Equal(got, want) {
		t.Errorf("%s: rows\n%s\nwant\n%s", tool, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	return a
}

func (aw *actionWorld) spec(t *testing.T, entry string) map[string]any {
	t.Helper()
	spec, _ := createImageGet(t, aw.world, aw.tok, aw.sc.project.ID, entry)["spec"].(map[string]any)
	return spec
}

func (aw *actionWorld) setup(more string) string {
	return `{"project_id":"` + aw.project + `",` + more + `}`
}

// servicePort is an open port of the project's service.
func (aw *actionWorld) servicePort(t *testing.T) string {
	t.Helper()
	svc, err := aw.mem.GetService(t.Context(), aw.sc.svc.ID, aw.now)
	if err != nil || len(svc.Ports) == 0 {
		t.Fatalf("%+v %v", svc, err)
	}
	return strconv.Itoa(svc.Ports[0])
}

func TestAssistantPreparesEntries(t *testing.T) {
	aw := newActionWorld(t, "on")
	const before = `"ghcr.io/acme/web:1.2"`
	// Eight settings, eight rows; what is not named stays.
	a := aw.wantCard(t, "prepare_entry", aw.setup(`"action":"change","entry":"web","settings":{"image":"ghcr.io/other/web:2","ports":[{"host":8081,"container":80,"public":true}],
		"env":{"MODE":"fast now","LEVEL":"1"},"volumes":{"cache":{"target":"/cache","read_only":true}},"command":["serve","--all"],"restart":"on-failure","memory_mb":256}`),
		"change", "web", "interrupts",
		"image: ghcr.io/acme/web:1.2 > ghcr.io/other/web:2", "ports: 127.0.0.1:8080→80 > public 8081→80", "env:LEVEL:  > 1", `env:MODE:  > "fast now"`,
		"volumes: data→/v > data→/v, cache→/cache (ro)", "command: serve > serve --all", "restart: unless-stopped > on-failure", "memory:  > 256 MB")
	if image, _ := json.Marshal(aw.spec(t, "web")["image"]); string(image) != before {
		t.Fatalf("changed before Confirm: %s", image)
	}
	aw.wantDone(t, a.ID, "done", "succeeded")
	spec := aw.spec(t, "web")
	if spec["image"] != "ghcr.io/other/web:2" || len(spec["volumes"].([]any)) != 2 || len(spec["env_sets"].([]any)) != 1 || len(spec["env"].(map[string]any)) != 2 {
		t.Errorf("the entry: %v", spec)
	}
	// null takes away, one name or a whole setting. Only a setting: ordinary.
	a = aw.wantCard(t, "prepare_entry", aw.setup(`"action":"change","entry":"web","settings":{"env":{"MODE":null},"memory_mb":null}`),
		"change", "web", "ordinary", `env:MODE: "fast now" > `, "memory: 256 MB > ")
	aw.wantDone(t, a.ID, "done", "succeeded")
	aw.wantCard(t, "prepare_entry", aw.setup(`"action":"change","entry":"web","settings":{"image":"ghcr.io/other/web:3"}`),
		"change", "web", "ordinary", "image: ghcr.io/other/web:2 > ghcr.io/other/web:3")

	a = aw.wantCard(t, "prepare_entry", aw.setup(`"action":"create","entry":"api","settings":{"image":"ghcr.io/acme/api:1","kind":"service","volumes":{"d":{"target":"/d"}}}`),
		"create", "api", "ordinary", "image:  > ghcr.io/acme/api:1", "kind:  > service", "volumes:  > d→/d", "restart:  > unless-stopped", "healthy_after_sec:  > 30")
	aw.wantDone(t, a.ID, "done", "succeeded")
	a = aw.wantCard(t, "prepare_entry", aw.setup(`"action":"copy","entry":"api","new_name":"api2"`), "copy", "api2", "ordinary", "copied_from:  > api", "volumes:  > new and empty: d")
	aw.wantDone(t, a.ID, "done", "succeeded")
	if aw.spec(t, "api2")["image"] != "ghcr.io/acme/api:1" {
		t.Error("no copy")
	}
	a = aw.wantCard(t, "prepare_entry", aw.setup(`"action":"delete","entry":"api2"`), "delete", "api2", "highest")
	aw.wantDone(t, a.ID, "done", "succeeded")
	if _, err := aw.mem.GetCatalogEntry(t.Context(), aw.sc.project.ID, "api2"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("still there: %v", err)
	}
	if aw.tasks.count() != 2 {
		t.Errorf("%d tasks: something was sent to the host", aw.tasks.count())
	}
}

func TestAssistantPreparesEnvSettings(t *testing.T) {
	aw := newActionWorld(t, "on")
	putEnv(t, aw.world, aw.tok, aw.project, "conf", "TOKEN="+testSaved+"\n")
	status, env, raw := pkCall(t, aw.world, aw.tok, http.MethodPut, "/v1/projects/"+aw.project+"/env-sets/conf/keys/MODE", `{"value":"slow","is_secret":false}`)
	if status != http.StatusOK || env.Code != "ok" {
		t.Fatal(raw)
	}
	a := aw.wantCard(t, "prepare_env_settings", aw.setup(`"env_set":"conf","values":{"MODE":"very fast","LEVEL":"none"}`),
		"env", "conf", "ordinary", "env:LEVEL:  > none", `env:MODE: slow > "very fast"`)
	aw.wantDone(t, a.ID, "done", "succeeded")
	a = aw.wantCard(t, "prepare_env_settings", aw.setup(`"env_set":"conf","values":{"LEVEL":null}`), "env", "conf", "ordinary", "env:LEVEL: none > ")
	// The set changed after the card.
	if status, _, raw := pkCall(t, aw.world, aw.tok, http.MethodPut, "/v1/projects/"+aw.project+"/env-sets/conf/keys/MODE", `{"value":"x"}`); status != http.StatusOK {
		t.Fatal(raw)
	}
	if got := aw.wantDone(t, a.ID, "failed", "changed"); !strings.Contains(got.Detail, "changed since the plan") {
		t.Errorf("detail %q", got.Detail)
	}
	mats, _ := aw.mem.ListEnvMaterial(t.Context(), aw.sc.project.ID, "conf")
	if len(mats) != 3 {
		t.Errorf("%d settings", len(mats))
	}
}

func TestAssistantPreparesRoutes(t *testing.T) {
	aw := newActionWorld(t, "on")
	dns := &fakeTXT{}
	aw.srv.Resolver = dns
	owner := aw.tok
	c := edgeCast{w: aw.world, sc: aw.sc, tok: owner, dns: dns, org: "/v1/orgs/" + aw.sc.project.OrgID.String()}
	c.verifiedDomain(t, "example.com")
	c.planAndConfirm(t, owner, "web", `[{"hostname":"a.example.com","port":80,"client_ip_from":"cloudflare","no_store_paths":["/x/"]},
		{"hostname":"b.example.com","path_prefix":"/one","port":80},{"hostname":"b.example.com","path_prefix":"/two","port":80}]`, "r-1")
	routes := func(list string) string { return aw.setup(`"entry":"web","routes":[` + list + `]`) }

	if _, err := aw.use(t, aw.turn, "prepare_routes", routes(`{"hostname":"b.example.com","remove":true}`)); !errors.Is(err, errAssistantPath) {
		t.Errorf("two paths: %v", err)
	}
	a := aw.wantCard(t, "prepare_routes", routes(`{"hostname":"b.example.com","path_prefix":"/two","remove":true},{"hostname":"c.example.com","port":80}`),
		"routes", "web", "interrupts", "route:b.example.com/two: port 80 > ", "route:c.example.com:  > port 80")
	aw.wantDone(t, a.ID, "done", "succeeded")
	now, err := aw.mem.ListProjectRoutes(t.Context(), aw.sc.project.ID)
	if err != nil || len(now) != 3 || now[0].ClientIPFrom == nil || len(now[0].NoStorePaths) != 1 {
		t.Fatalf("the routes: %+v %v", now, err)
	}

	// A route added after the card is not taken away by it.
	a = aw.card(t, "prepare_routes", routes(`{"hostname":"c.example.com","remove":true}`))
	c.planAndConfirm(t, owner, "web", `[{"hostname":"a.example.com","port":80},{"hostname":"d.example.com","port":80}]`, "r-2")
	aw.wantDone(t, a.ID, "failed", "changed")
	if now, _ = aw.mem.ListProjectRoutes(t.Context(), aw.sc.project.ID); len(now) != 2 {
		t.Errorf("the routes: %+v", now)
	}
}

// A deleted entry takes its web addresses along, so the card names each of them.
func TestAssistantPreparesDeleteWithRoutes(t *testing.T) {
	aw := newActionWorld(t, "on")
	dns := &fakeTXT{}
	aw.srv.Resolver = dns
	c := edgeCast{w: aw.world, sc: aw.sc, tok: aw.tok, dns: dns, org: "/v1/orgs/" + aw.sc.project.OrgID.String()}
	c.verifiedDomain(t, "example.com")
	c.planAndConfirm(t, aw.tok, "web", `[{"hostname":"a.example.com","path_prefix":"/api","port":80}]`, "r-1")
	routes := func(list string) string { return aw.setup(`"entry":"web","routes":[` + list + `]`) }
	for _, in := range []string{`{"hostname":"a.example.com","remove":true}`, `{"hostname":"a.example.com","port":80}`} {
		if _, err := aw.use(t, aw.turn, "prepare_routes", routes(in)); !errors.Is(err, errAssistantPath) {
			t.Errorf("%s: %v", in, err)
		}
	}
	a := aw.wantCard(t, "prepare_routes", routes(`{"hostname":"a.example.com","path_prefix":"/","port":80}`), "routes", "web", "interrupts", "route:a.example.com:  > port 80")
	aw.wantDone(t, a.ID, "done", "succeeded")
	a = aw.wantCard(t, "prepare_routes", routes(`{"hostname":"a.example.com","remove":true}`), "routes", "web", "interrupts", "route:a.example.com: port 80 > ")
	aw.wantDone(t, a.ID, "done", "succeeded")

	at := aw.now
	aw.srv.Now = func() time.Time { return at }
	remove := aw.setup(`"action":"delete","entry":"web"`)
	at = at.Add(time.Second)
	a = aw.wantCard(t, "prepare_entry", remove, "delete", "web", "highest", "route:a.example.com/api: port 80 > ")
	if !strings.Contains(a.Plan, "its web addresses stop leading to it: https://a.example.com/api") {
		t.Errorf("the plan: %s", a.Plan)
	}
	// An address that came after the card is not taken away by it.
	at = at.Add(time.Second)
	c.planAndConfirm(t, aw.tok, "web", `[{"hostname":"a.example.com","path_prefix":"/api","port":80},{"hostname":"b.example.com","port":80}]`, "r-2")
	aw.wantDone(t, a.ID, "failed", "changed")
	if now, _ := aw.mem.ListProjectRoutes(t.Context(), aw.sc.project.ID); len(now) != 2 {
		t.Fatalf("the routes: %+v", now)
	}
	at = at.Add(time.Second)
	a = aw.wantCard(t, "prepare_entry", remove, "delete", "web", "highest", "route:a.example.com/api: port 80 > ", "route:b.example.com: port 80 > ")
	aw.wantDone(t, a.ID, "done", "succeeded")

	// So do the secrets kept for it alone, which a copy gets too. No name of one is told.
	createImage(t, aw.world, aw.tok, aw.sc.project.ID, "keyed", `{"kind":"service","image":"nginx","secret_env":{"SIGNING":{"generate":{"kind":"hex"}}}}`)
	a = aw.wantCard(t, "prepare_entry", aw.setup(`"action":"copy","entry":"keyed","new_name":"keyed2"`), "copy", "keyed2", "ordinary",
		"copied_from:  > keyed", "private_keys:  > 1 key, with the same values")
	aw.wantDone(t, a.ID, "done", "succeeded")
	a = aw.wantCard(t, "prepare_entry", aw.setup(`"action":"delete","entry":"keyed2"`), "delete", "keyed2", "highest", "private_keys: 1 key > ")
	aw.wantDone(t, a.ID, "done", "succeeded")
}

func TestAssistantPreparesHealthChecks(t *testing.T) {
	aw := newActionWorld(t, "on")
	svc, err := aw.mem.GetService(t.Context(), aw.sc.svc.ID, aw.now)
	if err != nil || svc.ProjectID == nil || len(svc.Ports) == 0 {
		t.Fatalf("%+v %v", svc, err)
	}
	p := aw.servicePort(t)
	checks := func(list string) string {
		return aw.setup(`"service_id":"` + svc.ID.String() + `","checks":[` + list + `]`)
	}
	a := aw.wantCard(t, "prepare_health_checks", checks(`{"protocol":"http","port":`+p+`,"path":"/healthz"}`),
		"health_checks", svc.Name, "ordinary", "check:http "+p+":  > /healthz, status 200-399, every 60 s")
	if a.HostID == nil || *a.HostID != svc.HostID {
		t.Error("the card does not name the host")
	}
	aw.wantDone(t, a.ID, "done", "succeeded")
	// What is not named stays, the path that the model does not see too.
	a = aw.wantCard(t, "prepare_health_checks", checks(`{"protocol":"http","port":`+p+`,"interval_sec":90,"enabled":false},{"protocol":"tcp","port":`+p+`}`),
		"health_checks", svc.Name, "ordinary",
		"check:http "+p+": /healthz, status 200-399, every 60 s > /healthz, status 200-399, every 90 s, off", "check:tcp "+p+":  > every 60 s")
	aw.wantDone(t, a.ID, "done", "succeeded")
	a = aw.wantCard(t, "prepare_health_checks", checks(`{"protocol":"http","port":`+p+`,"remove":true}`),
		"health_checks", svc.Name, "ordinary", "check:http "+p+": /healthz, status 200-399, every 90 s, off > ")
	aw.wantDone(t, a.ID, "done", "succeeded")
	if list, _ := aw.mem.ListHealthChecks(t.Context(), svc.ID); len(list) != 1 || list[0].Protocol != "tcp" {
		t.Errorf("checks %+v", list)
	}
	if _, err := aw.use(t, aw.newTurn(t), "prepare_health_checks", checks(`{"protocol":"tcp","port":1,"remove":true}`)); !errors.Is(err, errAssistantMissing) {
		t.Errorf("a check that is not there: %v", err)
	}
}

func TestAssistantPreparesRemoval(t *testing.T) {
	aw := newActionWorld(t, "on")
	a := aw.wantCard(t, "prepare_remove", aw.input("web", ""), "remove", "web", "highest")
	if a.HostID == nil || aw.tasks.count() != 2 {
		t.Fatalf("host %v, %d tasks", a.HostID, aw.tasks.count())
	}
	aw.reply = imageStatusReply
	aw.wantDone(t, a.ID, "done", "succeeded")
	if aw.tasks.count() != 3 {
		t.Errorf("%d tasks", aw.tasks.count())
	}
}

// The container of an entry that is deleted already has a route of its own.
func TestAssistantPreparesLeftoverRemoval(t *testing.T) {
	aw := newActionWorld(t, "on")
	if _, err := aw.use(t, aw.turn, "prepare_remove", aw.input("gone", "")); !errors.Is(err, errAssistantMissing) {
		t.Fatalf("nothing is there: %v", err)
	}
	name := aw.sc.project.Slug + "-gone"
	if err := aw.mem.UpsertDiscovered(context.Background(), aw.sc.host.ID, []store.Discovered{{Name: name, Kind: "container", ContainerName: &name}}, aw.now, true, true); err != nil {
		t.Fatal(err)
	}
	tasks := aw.tasks.count()
	a := aw.wantCard(t, "prepare_remove", aw.input("gone", ""), "remove", "gone", "highest")
	if a.HostID == nil || aw.tasks.count() != tasks {
		t.Fatalf("host %v, %d tasks", a.HostID, aw.tasks.count())
	}
	aw.reply = imageStatusReply
	aw.wantDone(t, a.ID, "done", "succeeded")
}

func TestAssistantSetupRefusals(t *testing.T) {
	aw := newActionWorld(t, "on")
	entry := func(settings string) string {
		return aw.setup(`"action":"change","entry":"web","settings":` + settings)
	}
	set := func(values string) string { return aw.setup(`"env_set":"vault","values":` + values) }
	for name, c := range map[string]struct {
		tool, input string
		want        error
	}{
		"saved values of an entry":     {"prepare_entry", entry(`{"secret_env":{"A":"vault.API_KEY"}}`), errAssistantSetting},
		"files":                        {"prepare_entry", entry(`{"files":[]}`), errAssistantSetting},
		"a secret by its name":         {"prepare_entry", entry(`{"env":{"DB_PASSWORD":"x"}}`), errAssistantSecret},
		"a secret by its form":         {"prepare_entry", entry(`{"env":{"NOTE":"ghp_0123456789abcdefghijklmnop"}}`), errAssistantSecret},
		"a secret in a command":        {"prepare_entry", entry(`{"command":["serve","--password=hunter22"]}`), errAssistantSecret},
		"no change":                    {"prepare_entry", entry(`{"image":"ghcr.io/acme/web:1.2"}`), errAssistantNothing},
		"no settings":                  {"prepare_entry", entry(`{}`), errAssistantInput},
		"a row that is too long":       {"prepare_entry", entry(`{"env":{"NOTE":"` + strings.Repeat("é", cardValueChars) + `"}}`), errAssistantLong},
		"another action":               {"prepare_entry", aw.setup(`"action":"rename","entry":"web"`), errAssistantAction},
		"a program":                    {"prepare_entry", aw.setup(`"action":"delete","entry":"job"`), errAssistantProgram},
		"a program's container":        {"prepare_remove", aw.input("job", ""), errAssistantProgram},
		"a saved secret":               {"prepare_env_settings", set(`{"API_KEY":"x"}`), errAssistantSecret},
		"removing a saved secret":      {"prepare_env_settings", set(`{"API_KEY":null}`), errAssistantSecret},
		"a new secret by its name":     {"prepare_env_settings", set(`{"SMTP_PASSWORD":"x"}`), errAssistantSecret},
		"a new secret by its form":     {"prepare_env_settings", set(`{"URL":"postgres://u:pw@db/x"}`), errAssistantSecret},
		"no such env set":              {"prepare_env_settings", aw.setup(`"env_set":"none","values":{"A":"1"}`), errAssistantMissing},
		"a route that is not there":    {"prepare_routes", aw.setup(`"entry":"web","routes":[{"hostname":"a.example.com","remove":true}]`), errAssistantMissing},
		"a service of another project": {"prepare_health_checks", `{"project_id":"` + aw.host + `","service_id":"` + aw.sc.svc.ID.String() + `","checks":[{"protocol":"tcp","port":1}]}`, errAssistantMissing},
	} {
		if _, err := aw.use(t, aw.turn, c.tool, c.input); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if list, _ := aw.mem.ListAssistantActions(t.Context(), aw.person.ID, aw.turn.chat); len(list) != 0 {
		t.Errorf("%d cards", len(list))
	}
	// A viewer's role allows none of them.
	port := aw.servicePort(t)
	viewer := aw.turnOf(t, aw.viewer)
	viewer.mayPrepare = true
	for tool, input := range map[string]string{
		"prepare_entry": aw.setup(`"action":"create","entry":"x","settings":{"image":"nginx","kind":"service"}`), "prepare_env_settings": set(`{"A":"1"}`),
		"prepare_health_checks": aw.setup(`"service_id":"` + aw.sc.svc.ID.String() + `","checks":[{"protocol":"tcp","port":` + port + `}]`),
	} {
		if _, err := aw.use(t, viewer, tool, input); !errors.Is(err, errAssistantRole) && !errors.Is(err, errAssistantDenied) {
			t.Errorf("a viewer's %s: %v", tool, err)
		}
	}
}

// Every setting of an entry has a row, so a card cannot leave one out.
func TestImageRowsShowEverySetting(t *testing.T) {
	mb, h := 5, "rollback"
	values := map[string]any{
		"Kind": "job", "Image": "nginx:2", "Command": []string{"x"}, "Entrypoint": []string{"x"}, "Ports": []catalog.Port{{Host: 1, Container: 1}},
		"Env": map[string]string{"A": ""}, "EnvSets": []string{"x"}, "Volumes": []catalog.Volume{{Name: "x", Target: "/x"}}, "Healthcheck": &catalog.Healthcheck{},
		"Logging": &catalog.LogLimit{}, "HealthPolicy": &catalog.HealthPolicy{OnUnhealthy: &h}, "Restart": "x", "User": "x", "HealthyAfterSec": 5, "MemoryMB": &mb,
		"TimeoutSec": 5, "Networks": []string{"x"}, "Network": "host",
	}
	raised := []string{"Image", "Command", "Entrypoint", "Ports", "Volumes", "User", "Networks", "Network"}
	for _, f := range reflect.VisibleFields(reflect.TypeFor[catalog.Image]()) {
		switch f.Name {
		case "SecretEnv", "Files": // entryRows refuses a change of them
			continue
		case "RegistryHost": // part of the image
			continue
		}
		value, ok := values[f.Name]
		if !ok {
			t.Errorf("%s: a new setting needs a row on the card", f.Name)
			continue
		}
		var next catalog.Image
		reflect.ValueOf(&next).Elem().FieldByName(f.Name).Set(reflect.ValueOf(value))
		rows, level := imageRows(catalog.Image{}, next)
		if len(rows) != 1 || rows[0].To == "" || (level == levelInterrupts) != slices.Contains(raised, f.Name) {
			t.Errorf("%s: %+v %s", f.Name, rows, level)
		}
	}
}

// A turn that nobody typed keeps to the entry of the change it follows, and never
// deletes anything.
func TestAssistantFollowsWithSetup(t *testing.T) {
	aw := newActionWorld(t, "on")
	turn := func(a store.AssistantAction) *assistantTurn {
		turn := aw.newTurn(t)
		turn.followUp = &a
		return turn
	}
	host := aw.sc.host.ID
	stopped := store.AssistantAction{ProjectID: aw.sc.project.ID, Entry: "web", HostID: &host, Kind: changeStop}
	vault := store.AssistantAction{ProjectID: aw.sc.project.ID, Entry: "web", Kind: changeEnv}
	for name, c := range map[string]struct {
		after       store.AssistantAction
		tool, input string
		want        error
	}{
		"its settings":                {stopped, "prepare_entry", aw.setup(`"action":"change","entry":"web","settings":{"restart":"on-failure"}`), nil},
		"a copy under another name":   {stopped, "prepare_entry", aw.setup(`"action":"copy","entry":"web","new_name":"web2"`), errAssistantFollows},
		"a delete":                    {stopped, "prepare_entry", aw.setup(`"action":"delete","entry":"web"`), errAssistantFollows},
		"a removal":                   {stopped, "prepare_remove", aw.input("web", ""), errAssistantFollows},
		"an env set":                  {stopped, "prepare_env_settings", aw.setup(`"env_set":"vault","values":{"A":"1"}`), errAssistantFollows},
		"the entry named like a set":  {vault, "prepare_deploy", aw.input("web", ""), errAssistantFollows},
		"settings like the env set's": {vault, "prepare_entry", aw.setup(`"action":"change","entry":"web","settings":{"restart":"on-failure"}`), errAssistantFollows},
	} {
		if _, err := aw.use(t, turn(c.after), c.tool, c.input); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

// A setup change on a protected project waits for the passkey as the others do.
func TestAssistantSetupOnAProtectedProject(t *testing.T) {
	aw := newActionWorld(t, "on")
	port := aw.servicePort(t)
	dns := &fakeTXT{}
	aw.srv.Resolver = dns
	edgeCast{w: aw.world, sc: aw.sc, tok: aw.tok, dns: dns, org: "/v1/orgs/" + aw.sc.project.OrgID.String()}.verifiedDomain(t, "example.com")
	if _, err := aw.mem.SetProjectProtected(t.Context(), aw.sc.project.ID, true, aw.now); err != nil {
		t.Fatal(err)
	}
	for tool, input := range map[string]string{
		"prepare_entry":         aw.setup(`"action":"change","entry":"web","settings":{"restart":"on-failure"}`),
		"prepare_env_settings":  aw.setup(`"env_set":"vault","values":{"A":"1"}`),
		"prepare_routes":        aw.setup(`"entry":"web","routes":[{"hostname":"a.example.com","port":80}]`),
		"prepare_health_checks": aw.setup(`"service_id":"` + aw.sc.svc.ID.String() + `","checks":[{"protocol":"tcp","port":` + port + `}]`),
		"prepare_remove":        aw.input("web", ""),
	} {
		a := aw.card(t, tool, input)
		if !aw.srv.actionView(context.Background(), a).Passkey {
			t.Errorf("%s: the card does not ask for the passkey", tool)
		}
		if status, code, _, raw := aw.press(t, aw.tok, "confirm", a.ID); status != http.StatusForbidden || code == "ok" {
			t.Errorf("%s: %d %s", tool, status, raw)
		}
	}
	if rows := auditRows(t, aw.world, aw.sc.project.ID); slices.ContainsFunc(rows, func(r store.AuditEntry) bool {
		return r.Action == audit.ActionCatalogUpdate && r.Decision == audit.DecisionAllowed
	}) {
		t.Error("it changed")
	}
}
