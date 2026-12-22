package api

import (
	"net/http"
	"testing"

	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

func privatePortPrograms(p *store.HostPrivatePorts) *store.HostPrograms {
	return &store.HostPrograms{Enabled: true, RunAs: []string{"joe"}, Images: true, Docker: true, PolicyHash: "abc", PrivatePorts: p}
}

// TestPrivatePortsHTTP covers api-v1 v1.83 over HTTP: the write rule, the
// stored and returned field, the host's private_ports, the three gates on
// deploy and rollback (console and confirm), their readiness rows, and the
// task spec.
func TestPrivatePortsHTTP(t *testing.T) {
	w := newWorld(t)
	owner := w.user("owner@ex.com", "Owner")
	sc := w.scene(owner, w.user("a@ex.com", "A"), w.user("v@ex.com", "V"), w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	tok := w.token(owner.ID)
	project, host := sc.project.ID.String(), sc.host.ID.String()

	status, env, _ := mustCall(t, w, tok, http.MethodPost, "/v1/projects/"+project+"/catalog",
		`{"name":"bad","kind":"image","spec":{"kind":"service","image":"nginx","ports":[{"host":80,"container":80,"public":true,"private":true}]}}`)
	mustHTTP(t, status, env, http.StatusBadRequest, "bad_request", "invalid ports")
	createImage(t, w, tok, sc.project.ID, "db", `{"kind":"service","image":"nginx","ports":[{"host":5432,"container":5432,"private":true},{"host":9090,"container":90}]}`)
	createImage(t, w, tok, sc.project.ID, "plain", `{"kind":"service","image":"nginx","ports":[{"host":8080,"container":80}]}`)
	ports, _ := createImageGet(t, w, tok, sc.project.ID, "db")["spec"].(map[string]any)["ports"].([]any)
	if len(ports) != 2 || ports[0].(map[string]any)["private"] != true {
		t.Fatalf("GET ports %#v", ports)
	}
	if _, ok := ports[1].(map[string]any)["private"]; ok {
		t.Fatal("a port that is not private shows the key")
	}

	programs := allowImages()
	programs["private_ports"] = map[string]any{"interface": "tailscale0", "address": "100.101.102.103"}
	conn := helloAgent(t, w, sc.host, sc.credPlain, sc.credID, programs, nil)
	log := watchTasks(t, conn, func(msg map[string]any) map[string]any {
		return imageDeployReply(msg, shaDigest(2))
	})
	_, env, _ = mustCall(t, w, tok, http.MethodGet, "/v1/hosts/"+host, "")
	shown, _ := objectPayload(t, env)["programs"].(map[string]any)
	if p, _ := shown["private_ports"].(map[string]any); p["interface"] != "tailscale0" || p["address"] != "100.101.102.103" {
		t.Fatalf("host programs %#v", shown)
	}

	delegated := tokenKind(t, w, owner.ID, store.KindDelegated)
	good := &store.HostPrivatePorts{Interface: "tailscale0", Address: "100.101.102.103"}
	for i, tc := range []struct {
		ports     *store.HostPrivatePorts
		status    int
		code, msg string
	}{
		{nil, http.StatusConflict, "unsupported_agent", "this host's agent does not support private ports; upgrade bot-agent"},
		{&store.HostPrivatePorts{}, http.StatusBadRequest, "bad_request", "this host does not allow private ports; its root adds private_interface to runner.toml"},
		{&store.HostPrivatePorts{Interface: "tailscale0"}, http.StatusBadRequest, "bad_request", "this host's private interface tailscale0 has no address; check the private network on the host"},
	} {
		key := string(rune('a' + i))
		// The plan is issued on a host that allows it; confirm checks again.
		setPrograms(t, w, sc.host.ID, privatePortPrograms(good))
		status, env, _ = postImage(t, w, delegated, project, "db", "deploy", host, "del-"+key, nil)
		mustHTTP(t, status, env, http.StatusAccepted, "ok", "ok")
		id, _ := objectPayload(t, env)["confirmation_id"].(string)

		setPrograms(t, w, sc.host.ID, privatePortPrograms(tc.ports))
		before := log.count()
		status, env, _ = mustCall(t, w, delegated, http.MethodPost, "/v1/confirmations/"+id, confirmBody("del-"+key))
		mustHTTP(t, status, env, tc.status, tc.code, tc.msg)
		status, env, _ = postImage(t, w, tok, project, "db", "deploy", host, "dep-"+key, nil)
		mustHTTP(t, status, env, tc.status, tc.code, tc.msg)
		status, env, _ = postImage(t, w, tok, project, "db", "rollback", host, "rb-"+key, map[string]any{"digest": shaDigest(2)})
		mustHTTP(t, status, env, tc.status, tc.code, tc.msg)
		if log.count() != before {
			t.Fatalf("%s: a refused action sent a task", tc.msg)
		}
		_, checks, _ := readinessOf(t, w, tok, project, "db", host)
		if c := findCheck(t, checks, "host_policy"); c.Status != "missing" || c.Message != tc.msg || c.Fix["action"] != "none" {
			t.Fatalf("readiness %+v", c)
		}
		status, env, _ = postImage(t, w, tok, project, "plain", "deploy", host, "plain-"+key, nil)
		mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	}

	setPrograms(t, w, sc.host.ID, privatePortPrograms(good))
	status, env, _ = postImage(t, w, tok, project, "db", "deploy", host, "ok-1", nil)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	frame, _ := log.raw(log.count() - 1)["spec"].(map[string]any)
	nested, _ := frame["spec"].(map[string]any)
	sent, _ := nested["ports"].([]any)
	if len(sent) != 2 || sent[0].(map[string]any)["private"] != true {
		t.Fatalf("task ports %#v", nested["ports"])
	}
	_, checks, _ := readinessOf(t, w, tok, project, "db", host)
	if c := findCheck(t, checks, "host_policy"); c.Status == "missing" {
		t.Fatalf("an allowed host reads missing: %+v", c)
	}
}
