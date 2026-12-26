package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// checkFixture is an access fixture whose host answers docker_usage with
// containers and images.
func checkDockerReply(images, containers []any) func(map[string]any) map[string]any {
	return func(map[string]any) map[string]any {
		return map[string]any{"type": "task_result", "state": "succeeded", "payload": map[string]any{"outcome": "ok", "summary": map[string]any{
			"totals": map[string]any{
				"images":      map[string]any{"count": 22, "active": 3, "size": 900, "reclaimable": 361},
				"containers":  map[string]any{"count": 6, "active": 2, "size": 40, "reclaimable": 10},
				"volumes":     map[string]any{"count": 0, "active": 0, "size": 0, "reclaimable": 0},
				"build_cache": map[string]any{"count": 0, "active": 0, "size": 0, "reclaimable": 0},
			},
			"images": images, "volumes": []any{}, "containers": containers,
		}}}
	}
}

func dockerContainer(name, state string) map[string]any {
	return map[string]any{"name": name, "state": state, "size": 7}
}

func checkAudits(w *world) []store.AuditEntry {
	var out []store.AuditEntry
	for _, a := range w.mem.AllAudits() {
		if a.Action == audit.ActionHostCheck {
			out = append(out, a)
		}
	}
	return out
}

// reportContainers puts containers on the fixture's host, first seen a month
// ago, as the agent reports them: one with Deploybot's labels is called after
// its entry, "entry=container", any other after itself. Call it after
// dockerAgent, whose hello reports no services.
func reportContainers(t *testing.T, fx *accessFixture, names ...string) {
	t.Helper()
	items := []store.Discovered{}
	for _, name := range names {
		item := store.Discovered{Name: name, Kind: "container", ContainerName: strPtr(name)}
		if entry, container, ok := strings.Cut(name, "="); ok {
			item.Name, item.ContainerName = entry, strPtr(container)
			item.Owner = &store.DiscoveredOwner{Kind: "image", Project: fx.sc.project.Slug, Entry: entry}
		}
		items = append(items, item)
	}
	if err := fx.w.mem.UpsertDiscovered(context.Background(), fx.sc.host.ID, items, fx.w.now.Add(-30*24*time.Hour), true, false); err != nil {
		t.Fatal(err)
	}
}

func putCheckEntry(t *testing.T, fx *accessFixture, name, kind string) {
	t.Helper()
	if _, err := fx.w.mem.CreateCatalogEntry(context.Background(), fx.sc.project.ID, store.CatalogWrite{
		Name: name, Kind: "image", ImageRaw: json.RawMessage(`{"kind":"` + kind + `","image":"nginx:1"}`), SpecHash: "h",
		CommandDisplay: "nginx", Actor: fx.users[actOwnerOwner].ID, At: fx.w.now,
	}); err != nil {
		t.Fatal(err)
	}
}

type checkReport struct {
	At        string          `json:"at"`
	SampledAt *time.Time      `json:"sampled_at"`
	Items     []hostCheckItem `json:"items"`
	Docker    map[string]any  `json:"docker"`

	ImageCleanup hostCheckCleanup `json:"image_cleanup"`
}

func runCheck(t *testing.T, fx *accessFixture) checkReport {
	t.Helper()
	code, env := fx.do(actOwnerAdmin, http.MethodPost, fx.hostPath("/check"), "")
	mustHTTP(t, code, env, http.StatusOK, "ok", "ok")
	raw, err := json.Marshal(env.Payload)
	if err != nil {
		t.Fatal(err)
	}
	var out checkReport
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func checkItem(t *testing.T, r checkReport, name string) hostCheckItem {
	t.Helper()
	var found []hostCheckItem
	for _, it := range r.Items {
		if it.Name == name {
			found = append(found, it)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%s listed %d times in %+v", name, len(found), r.Items)
	}
	return found[0]
}

// TestHostCheckWho: org owners and admins, delegated ones too, get the
// report; a project member gets 403 and a caller who cannot see the host 404.
func TestHostCheckWho(t *testing.T) {
	fx := newAccessFixture(t)
	dockerAgent(t, fx, "0.2.17", dockerOK)
	const ok, no, miss = http.StatusOK, http.StatusForbidden, http.StatusNotFound
	want := cellWant(no, ok, no, no, no, miss)
	for _, actor := range accessActors {
		code, env := fx.do(actor, http.MethodPost, fx.hostPath("/check"), "")
		if code != want[actor] {
			t.Fatalf("%s: %d %s %s, want %d", actor, code, env.Code, env.Msg, want[actor])
		}
	}
	tok := tokenKind(t, fx.w, fx.users[actOwnerOwner].ID, store.KindDelegated)
	code, env := fx.w.do(tok, http.MethodPost, fx.hostPath("/check"), "")
	mustHTTP(t, code, env, http.StatusOK, "ok", "ok")
}

// TestHostCheckLeavesOutEdge: the edge is Deploybot's own container, reported
// without a project (owner kind edge), so it is never a stray, whether it runs
// or not and whichever source names it.
func TestHostCheckLeavesOutEdge(t *testing.T) {
	for _, state := range []string{"running", "exited"} {
		for _, reported := range []bool{true, false} {
			fx := newAccessFixture(t)
			dockerAgent(t, fx, "0.2.17", checkDockerReply([]any{}, []any{dockerContainer(edgeContainer, state), dockerContainer("redis", "exited")}))
			names := []string{"redis"}
			if reported {
				names = append(names, edgeContainer)
			}
			reportContainers(t, fx, names...)
			r := runCheck(t, fx)
			checkItem(t, r, "redis")
			if len(r.Items) != 1 {
				t.Errorf("edge %s, reported %v: %+v", state, reported, r.Items)
			}
		}
	}
}

// TestHostCheckContainers covers the container rules of spec 4.2 and 4.3.
func TestHostCheckContainers(t *testing.T) {
	fx := newAccessFixture(t)
	slug := fx.sc.project.Slug
	putCheckEntry(t, fx, "api", "service")
	putCheckEntry(t, fx, "migrate", "job")
	dockerAgent(t, fx, "0.2.17", checkDockerReply(
		[]any{
			map[string]any{"ref": "nginx:alpine", "id": "0123456789ab", "size": 63, "containers": 0},
			map[string]any{"ref": "<none>", "id": "482174b88d3b", "size": 242, "containers": 0},
			map[string]any{"ref": "app:1", "id": "aaaaaaaaaaaa", "size": 9, "containers": 1},
		},
		[]any{
			dockerContainer(slug+"-console-prev", "exited"), dockerContainer(slug+"-db-prev", "exited"), dockerContainer("redis", "running"),
			dockerContainer(slug+"-api", "running"), dockerContainer(slug+"-api-prev", "exited"),
			dockerContainer(slug+"-migrate", "exited"), dockerContainer(slug+"-gone-prev", "created"),
		},
	))
	reportContainers(t, fx, "console="+slug+"-console-prev", "old="+slug+"-old", slug+"-db-prev", "redis", "hidden")
	r := runCheck(t, fx)

	cases := []struct {
		name, section, state, notes string
		entry                       string
		exists, look                bool
	}{
		{slug + "-console-prev", checkOutside, "stopped", noteNotInCatalog, "console", false, true},
		{slug + "-old", checkOutside, "", noteNotInCatalog, "old", false, true},
		// The name fits, but the container has no Deploybot labels.
		{slug + "-db-prev", checkOutside, "stopped", noteOutsideStopped + "," + noteNotDeploybots, "", false, true},
		{"redis", checkOutside, "running", noteNotDeploybots, "", false, false},
		{"hidden", checkOutside, "", noteNotDeploybots, "", false, false},
		{slug + "-api-prev", checkDocker, "stopped", noteKeptRollback, "api", true, false},
		{slug + "-migrate", checkDocker, "stopped", noteJob, "migrate", true, false},
		// Known from Docker's list only, where a name proves nothing.
		{slug + "-gone-prev", checkDocker, "stopped", "", "", false, false},
	}
	for _, tc := range cases {
		it := checkItem(t, r, tc.name)
		state := ""
		if it.State != nil {
			state = *it.State
		}
		if it.Kind != "container" || it.Section != tc.section || state != tc.state || strings.Join(it.Notes, ",") != tc.notes || it.WorthALook != tc.look {
			t.Errorf("%s: %+v state %q", tc.name, it, state)
		}
		switch {
		case tc.entry == "" && it.Entry != nil:
			t.Errorf("%s: entry %+v", tc.name, *it.Entry)
		case tc.entry != "" && (it.Entry == nil || it.Entry.Name != tc.entry || it.Entry.Exists != tc.exists || it.Entry.ProjectID != fx.sc.project.ID):
			t.Errorf("%s: entry %+v", tc.name, it.Entry)
		}
	}
	for _, it := range r.Items {
		if it.Name == slug+"-api" || it.Name == "app:1" {
			t.Errorf("listed %+v", it)
		}
	}
	if im := checkItem(t, r, "482174b88d3b"); im.Kind != "image" || im.Section != checkDocker || im.Size == nil || *im.Size != 242 || im.WorthALook {
		t.Errorf("image %+v", im)
	}
	checkItem(t, r, "nginx:alpine")
	if r.Docker["images_unused"] != float64(19) || r.Docker["reclaimable"] != float64(361) || r.Docker["containers_stopped"] != float64(4) {
		t.Errorf("docker %+v", r.Docker)
	}
	plain := false
	for _, it := range r.Items {
		if it.WorthALook && plain {
			t.Fatalf("a row worth a look after a plain one: %+v", r.Items)
		}
		plain = plain || !it.WorthALook
	}
	rows := checkAudits(fx.w)
	if len(rows) != 1 || rows[0].Decision != audit.DecisionAllowed || rows[0].Result == nil || *rows[0].Result != "succeeded" ||
		!strings.Contains(string(rows[0].Detail), `"worth_a_look":3`) {
		t.Fatalf("audit %+v %s", rows, rows[0].Detail)
	}
}

// TestHostCheckPrograms: a found port first seen two days ago is new, one
// from two months ago is not; a sampled program carries its age and use.
func TestHostCheckPrograms(t *testing.T) {
	fx := newAccessFixture(t)
	dockerAgent(t, fx, "0.2.16", dockerOK)
	ctx := context.Background()
	now, host := fx.w.now, fx.sc.host.ID
	user := "joe"
	fx.w.mem.PutDiscovered(host, "port-2904", "process", []int{2904}, &user, now.Add(-2*24*time.Hour))
	fx.w.mem.PutDiscovered(host, "port-22", "process", []int{22}, nil, now.Add(-7*24*time.Hour))
	fx.w.mem.PutDiscovered(host, "postgres", "systemd", []int{5432}, nil, now.Add(-60*24*time.Hour))
	if _, err := fx.w.mem.InsertBatch(ctx, host, uuid.New(), []store.Sample{procSample(now, 41, "postgres"), procSample(now, 42, "postgres")}, now); err != nil {
		t.Fatal(err)
	}
	r := runCheck(t, fx)

	if it := checkItem(t, r, "port-2904"); it.Kind != "port" || !it.WorthALook || strings.Join(it.Notes, ",") != noteNewListener ||
		it.User == nil || *it.User != "joe" || it.CPUUsage != nil || it.MemoryRSS != nil {
		t.Errorf("new port %+v", it)
	}
	if it := checkItem(t, r, "port-22"); it.WorthALook || len(it.Notes) != 0 {
		t.Errorf("a week old %+v", it)
	}
	if it := checkItem(t, r, "postgres"); it.Kind != "program" || it.WorthALook || it.CPUUsage == nil || *it.CPUUsage != 2 || it.MemoryRSS == nil || *it.MemoryRSS != 2 {
		t.Errorf("sampled %+v", it)
	}
	// Declared and deployed rows are not "outside the catalog".
	for _, it := range r.Items {
		if it.Name == "api" || it.Name == "web" {
			t.Errorf("listed %+v", it)
		}
	}
	// Docker's part is missing, and the report says why.
	if len(r.Docker) != 1 || r.Docker["error"] != "agent_too_old" || r.SampledAt == nil {
		t.Errorf("docker %+v sampled %v", r.Docker, r.SampledAt)
	}
}

// TestHostCheckGone: a row missing from the latest report is not listed.
func TestHostCheckGone(t *testing.T) {
	fx := newAccessFixture(t)
	dockerAgent(t, fx, "0.2.16", dockerOK)
	reportContainers(t, fx, "redis", "old-redis")
	if err := fx.w.mem.UpsertDiscovered(context.Background(), fx.sc.host.ID,
		[]store.Discovered{{Name: "redis", Kind: "container", ContainerName: strPtr("redis")}}, fx.w.now, true, true); err != nil {
		t.Fatal(err)
	}
	r := runCheck(t, fx)
	if len(r.Items) != 1 || r.Items[0].Name != "redis" {
		t.Fatalf("items %+v", r.Items)
	}
}

func TestHostCheckRefusals(t *testing.T) {
	t.Run("offline", func(t *testing.T) {
		fx := newAccessFixture(t)
		code, env := fx.do(actOwnerOwner, http.MethodPost, fx.hostPath("/check"), "")
		mustHTTP(t, code, env, http.StatusServiceUnavailable, "host_offline", "host unavailable")
		rows := checkAudits(fx.w)
		if len(rows) != 1 || rows[0].Decision != audit.DecisionDenied || rows[0].ErrorCode == nil || *rows[0].ErrorCode != "host_offline" {
			t.Fatalf("audit %+v", rows)
		}
	})
	t.Run("revoked", func(t *testing.T) {
		fx := newAccessFixture(t)
		code, env := fx.do(actOwnerOwner, http.MethodDelete, fx.hostPath("/credential"), "")
		mustHTTP(t, code, env, http.StatusOK, "ok", "ok")
		code, env = fx.do(actOwnerOwner, http.MethodPost, fx.hostPath("/check"), "")
		mustHTTP(t, code, env, http.StatusNotFound, "not_found", "not found")
	})
	t.Run("Docker refused", func(t *testing.T) {
		fx := newAccessFixture(t)
		dockerAgent(t, fx, "0.2.17", func(map[string]any) map[string]any {
			return map[string]any{"type": "task_result", "state": "failed", "error_code": "docker_usage_disabled"}
		})
		reportContainers(t, fx, "redis")
		if r := runCheck(t, fx); r.Docker["error"] != "docker_usage_disabled" || len(r.Items) == 0 {
			t.Fatalf("report %+v", r)
		}
	})
}

// TestHostCheckOnePerHost: a second check while one runs is 409 busy; a
// check during a Docker usage request reports without Docker's part.
func TestHostCheckOnePerHost(t *testing.T) {
	fx := newAccessFixture(t)
	release := make(chan struct{})
	tasks := dockerAgent(t, fx, "0.2.17", func(map[string]any) map[string]any {
		<-release
		return dockerOK(nil)
	})
	first := make(chan httpResult, 1)
	start := func(path string) {
		go func() {
			code, env := fx.do(actOwnerOwner, http.MethodPost, fx.hostPath(path), "")
			first <- httpResult{code, env}
		}()
		select {
		case <-tasks:
		case <-time.After(5 * time.Second):
			t.Fatal("no task")
		}
	}
	start("/check")
	code, env := fx.do(actOwnerAdmin, http.MethodPost, fx.hostPath("/check"), "")
	mustHTTP(t, code, env, http.StatusConflict, "busy", msgHostCheckBusy)
	release <- struct{}{}
	got := <-first
	mustHTTP(t, got.status, got.env, http.StatusOK, "ok", "ok")

	start("/docker-usage")
	if r := runCheck(t, fx); r.Docker["error"] != "busy" {
		t.Fatalf("docker %+v", r.Docker)
	}
	close(release)
	got = <-first
	mustHTTP(t, got.status, got.env, http.StatusOK, "ok", "ok")
}

// TestContainerNames: labelled reads the row, never the container's name
// alone; live prefers an entry that exists over a longer slug.
func TestContainerNames(t *testing.T) {
	short, long := uuid.New(), uuid.New()
	names := &containerNames{
		projects: []store.Project{{ID: long, Slug: "shop-web"}, {ID: short, Slug: "shop"}},
		entries:  map[uuid.UUID]map[string]bool{short: {"web-api": false}, long: {}},
	}
	for _, tc := range []struct {
		row, container string
		project        uuid.UUID
		exists         bool
	}{
		{"db", "shop-web-db-prev", long, false},
		{"web-db", "shop-web-db-prev", short, false},
		{"web-db", "shop-web-db", short, false},
		{"web-api", "shop-web-api", short, true},
		{"old-prev", "shop-old-prev", short, false},
		{"shop-web-db-prev", "shop-web-db-prev", uuid.Nil, false},
		{"shop-web-db-2", "shop-web-db", uuid.Nil, false},
		{"db", "other-db", uuid.Nil, false},
	} {
		got := names.labelled(store.Service{Name: tc.row, ContainerName: &tc.container})
		if tc.project == uuid.Nil {
			if got != nil {
				t.Errorf("%s in %s: %+v", tc.container, tc.row, *got)
			}
			continue
		}
		if got == nil || got.Name != tc.row || got.ProjectID != tc.project || got.Exists != tc.exists {
			t.Errorf("%s in %s: %+v", tc.container, tc.row, got)
		}
	}
	if got, note := names.live("shop-web-api-prev"); got == nil || got.ProjectID != short || note != noteKeptRollback {
		t.Errorf("live %+v %q", got, note)
	}
	if got, note := names.live("shop-web-db-prev"); got != nil || note != "" {
		t.Errorf("live %+v %q", got, note)
	}
}

// TestHostCheckLeavesOutBackups: a backup run's container and the image that
// backups use come and go; nobody should clean them up by hand.
func TestHostCheckLeavesOutBackups(t *testing.T) {
	fx := newAccessFixture(t)
	yes := true
	container := fx.sc.project.Slug + "-" + store.BackupEntryPrefix + "shop"
	images := []any{unusedImage(imageID("a"), true, backupImage), unusedImage(imageID("b"), true, "ghcr.io/more-than-code/deploybot-backup@sha256:"+strings.Repeat("0", 64))}
	usage := checkDockerReply([]any{}, []any{dockerContainer(container, "exited")})
	tasks := dockerAgent(t, fx, "0.2.26", func(task map[string]any) map[string]any {
		if task["kind"] == "docker_usage" {
			return usage(task)
		}
		return map[string]any{"type": "task_result", "state": "succeeded", "payload": map[string]any{"outcome": "ok", "images": images, "more": false}}
	})
	allowCleanup(t, fx, &yes)
	r := runCheck(t, fx)
	// Only an older backup image, which nothing uses any more, is listed.
	if len(r.Items) != 1 || r.Items[0].Image == nil || r.Items[0].Image.ID != imageID("b") {
		t.Fatalf("items %+v", r.Items)
	}
	for range 2 {
		<-tasks
	}
}
