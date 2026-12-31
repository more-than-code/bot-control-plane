package agentws

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/internal/testuser"
)

// agent-protocol v1.31: keys of hello.programs this API does not know are
// ignored; known keys keep their checks.
func TestParseProgramsIgnoresUnknownKeys(t *testing.T) {
	base := `{"enabled":true,"run_as":["joe"],"allow_shell":false,"policy_hash":"abc","images":true,"docker":true,"docker_health":true,"projects":["p"]}`
	want, ok := parsePrograms(json.RawMessage(base))
	if !ok || want == nil {
		t.Fatalf("base %#v %v", want, ok)
	}
	for _, extra := range []string{
		`"future_flag":true`,
		`"future_object":{"a":[1,2],"b":null}`,
		`"future_flag":true,"another_one":"x"`,
	} {
		got, ok := parsePrograms(json.RawMessage(base[:len(base)-1] + "," + extra + "}"))
		if !ok || !reflect.DeepEqual(got, want) {
			t.Fatalf("with %s: %#v %v, want %#v", extra, got, ok, want)
		}
	}
	for _, bad := range []string{
		base[:len(base)-1] + `,"future_flag":true,"docker":"yes"}`,
		base[:len(base)-1] + `,"future_flag":true,"projects":["Bad Slug"]}`,
		base[:len(base)-1] + `,"project_listed":true}`,
		base[:len(base)-1] + `,"future_flag":true,"project_listed":false}`,
		base[:len(base)-1] + `,"future_flag":true,"edge":{"enabled":true,"extra":1}}`,
		`["enabled"]`,
	} {
		if _, ok := parsePrograms(json.RawMessage(bad)); ok {
			t.Fatalf("accepted %s", bad)
		}
	}
}

// agent-protocol v1.43: the flag stands beside edge, and an agent without it
// cannot show the edge's log.
func TestParseProgramsEdgeLogs(t *testing.T) {
	for raw, want := range map[string]bool{
		`{"enabled":true,"edge":{"enabled":true}}`:                  false,
		`{"enabled":true,"edge":{"enabled":true},"edge_logs":true}`: true,
	} {
		got, ok := parsePrograms(json.RawMessage(raw))
		if !ok || got == nil || got.EdgeLogs != want {
			t.Fatalf("%s: %#v %v", raw, got, ok)
		}
	}
}

// A hello whose programs carry a key this API does not know leaves the
// host's programs enabled (before v1.31 they were stored as disabled).
func TestHelloUnknownProgramsKeyKeepsHostEnabled(t *testing.T) {
	ctx := context.Background()
	st := memstore.New()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	now := func() time.Time { return time.Now().UTC() }
	hub := New(st, audit.Writer{Store: st, Log: log, Now: now}, log, now)
	srv := httptest.NewServer(hub)
	t.Cleanup(func() {
		hub.CloseAll()
		srv.Close()
	})
	url := "ws" + strings.TrimPrefix(srv.URL, "http")
	user, err := testuser.Google(ctx, st, testuser.Person{Subject: "sub", Email: "a@b.c", Name: "A", At: now()})
	if err != nil {
		t.Fatal(err)
	}
	project, err := st.CreateProject(ctx, st.PersonalOrg(user.ID), user.ID, "P", "p", now())
	if err != nil {
		t.Fatal(err)
	}
	joinPlain, joinHash, err := secret.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateJoinToken(ctx, project.OrgID, joinHash, nil, &store.TokenGrant{ProjectID: project.ID, Level: "deploy"}, user.ID, now().Add(time.Hour), now()); err != nil {
		t.Fatal(err)
	}
	enrollConn := dial(t, url, "")
	writeMsg(t, enrollConn, map[string]any{
		"v": 1, "type": "enroll", "join_token": joinPlain,
		"hostname": "pi", "agent_version": "0.1.0", "os": "linux", "arch": "arm64", "always_on": true,
	})
	enrolled := readMsg(t, enrollConn)
	hostID, err := uuid.Parse(enrolled["host_id"].(string))
	if err != nil {
		t.Fatal(err)
	}

	conn := dial(t, url, enrolled["credential"].(string))
	writeMsg(t, conn, map[string]any{
		"v": 1, "type": "hello", "host_id": hostID.String(), "credential_id": enrolled["credential_id"].(string),
		"agent_version": "0.9.0", "os": "linux", "arch": "arm64", "services": []any{},
		"programs": map[string]any{
			"enabled": true, "run_as": []string{"joe"}, "allow_shell": false, "policy_hash": "abc",
			"images": true, "docker": true, "docker_health": true, "future_flag": true,
		},
	})
	hello := readMsg(t, conn)
	cfg, _ := hello["config"].(map[string]any)
	if cfg["docker_health"] != true {
		t.Fatalf("known flag lost: config %#v", cfg)
	}
	host, err := st.GetHost(ctx, hostID)
	if err != nil || host.Programs == nil || !host.Programs.Enabled || !host.Programs.DockerHealth ||
		!reflect.DeepEqual(host.Programs.RunAs, []string{"joe"}) {
		t.Fatalf("stored programs %#v %v", host.Programs, err)
	}
	if host.Specs != nil {
		t.Fatalf("specs %#v from a hello without them", host.Specs)
	}

	// agent-protocol v1.39: specs are stored, and a later hello without them
	// keeps the stored ones.
	for _, specs := range []any{json.RawMessage(goodSpecs), nil} {
		conn := dial(t, url, enrolled["credential"].(string))
		writeMsg(t, conn, map[string]any{
			"v": 1, "type": "hello", "host_id": hostID.String(), "credential_id": enrolled["credential_id"].(string),
			"agent_version": "0.9.1", "os": "linux", "arch": "arm64", "services": []any{}, "specs": specs,
		})
		if hello := readMsg(t, conn); hello["type"] != "hello_ok" {
			t.Fatalf("hello %#v", hello)
		}
		host, err := st.GetHost(ctx, hostID)
		if err != nil {
			t.Fatal(err)
		}
		if raw, _ := json.Marshal(host.Specs); string(raw) != goodSpecs {
			t.Fatalf("after specs %v: stored %s", specs, raw)
		}
	}
}

// programsKeys keeps only fields with a JSON name, so a HostPrograms field
// without one (or an embedded struct) would be dropped from every hello and
// always read as its zero value. Every exported field must carry a name.
func TestHostProgramsFieldsHaveJSONNames(t *testing.T) {
	ty := reflect.TypeFor[store.HostPrograms]()
	for i := range ty.NumField() {
		f := ty.Field(i)
		if !f.IsExported() {
			continue
		}
		if f.Anonymous {
			t.Errorf("HostPrograms.%s is embedded; hello.programs keys come from named fields only", f.Name)
			continue
		}
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" || name == "-" {
			t.Errorf("HostPrograms.%s has no json name; knownProgramsKeys would drop it from hello.programs", f.Name)
			continue
		}
		if !programsKeys[name] {
			t.Errorf("HostPrograms.%s (%q) missing from programsKeys", f.Name, name)
		}
	}
}
