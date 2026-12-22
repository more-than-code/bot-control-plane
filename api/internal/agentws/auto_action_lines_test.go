package agentws

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/internal/testuser"
)

// TestAutoActionLines: api-v1 v1.68. The config enables lines only for a
// host that advertised programs.auto_action_lines; an auto_action's lines
// go through the tail hook into the row's log tail; bad lines drop the
// frame; a failed hook or no hook stores the row without a tail.
func TestAutoActionLines(t *testing.T) {
	ctx := context.Background()
	st := memstore.New()
	log := slog.New(slog.NewTextHandler(&lockedBuf{}, nil))
	clock := &autoClock{at: time.Now().UTC().Truncate(time.Second)}
	now := clock.now
	hub := New(st, audit.Writer{Store: st, Log: log, Now: now}, log, now)
	srv := httptest.NewServer(hub)
	t.Cleanup(func() {
		hub.CloseAll()
		srv.Close()
	})
	url := "ws" + strings.TrimPrefix(srv.URL, "http")
	user, err := testuser.Google(ctx, st, store.GoogleSignIn{Subject: "sub", Email: "a@b.c", Name: "A", At: now()})
	if err != nil {
		t.Fatal(err)
	}
	project, err := st.CreateProject(ctx, st.PersonalOrg(user.ID), user.ID, "P", "p", now())
	if err != nil {
		t.Fatal(err)
	}
	roll := autoEntry(t, st, project.ID, user.ID, "roll", autoPolicy("restart"), now())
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
	digest := autoDigest('1')
	began, err := st.BeginImageOp(ctx, roll.ID, hostID, strings.Repeat("a", 64), user.ID, "console", now().Add(-2*time.Hour), now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.FinishImageDeploy(ctx, began.ID, "succeeded", &digest, nil, now().Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}

	hello := func(lines bool) (*websocket.Conn, map[string]any) {
		conn := dial(t, url, enrolled["credential"].(string))
		programs := map[string]any{
			"enabled": true, "run_as": []string{"joe"}, "allow_shell": false, "policy_hash": "abc",
			"images": true, "docker": true, "healthcheck": true, "health_policy": true,
		}
		if lines {
			programs["auto_action_lines"] = true
		}
		writeMsg(t, conn, map[string]any{
			"v": 1, "type": "hello", "host_id": hostID.String(), "credential_id": enrolled["credential_id"],
			"agent_version": "0.2.22", "os": "linux", "arch": "arm64", "services": []any{}, "programs": programs,
		})
		got := readMsg(t, conn)
		if got["type"] != "hello_ok" {
			t.Fatalf("hello %#v", got)
		}
		cfg, _ := got["config"].(map[string]any)
		return conn, cfg
	}
	send := func(conn *websocket.Conn, lines any) store.ImageDeploy {
		t.Helper()
		id := uuid.New().String()
		f := autoFrame(id, "p", "roll", "restart", "ok", digest, now())
		if lines != nil {
			f["lines"] = lines
		}
		writeMsg(t, conn, f)
		expectAck(t, conn, id)
		rows, err := st.ListImageDeploys(ctx, roll.ID, hostID)
		if err != nil || len(rows) == 0 {
			t.Fatal(err)
		}
		row, err := st.GetImageDeploy(ctx, roll.ID, hostID, rows[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		clock.add(time.Minute)
		return row
	}

	// An agent without the flag gets no config key.
	old, cfg := hello(false)
	if _, ok := cfg["auto_action_lines"]; ok {
		t.Fatalf("config %v", cfg)
	}
	old.CloseNow()

	conn, cfg := hello(true)
	if cfg["auto_action_lines"] != true {
		t.Fatalf("config %v", cfg)
	}
	// No hook: the row is stored without a tail.
	if row := send(conn, []string{"a"}); row.Outcome != "auto_restarted" || len(row.LogTail) != 0 {
		t.Fatalf("no hook %+v", row)
	}
	var gotProject, gotEntry uuid.UUID
	var gotImage string
	failHook := false
	hub.SetTailHook(func(_ context.Context, projectID, entryID uuid.UUID, img catalog.Image, lines []string) ([]string, bool) {
		gotProject, gotEntry, gotImage = projectID, entryID, img.Image
		if failHook {
			return nil, false
		}
		out := make([]string, len(lines))
		for i, l := range lines {
			out[i] = strings.ReplaceAll(l, "sekret", "[REDACTED]")
		}
		return out, true
	})
	if row := send(conn, []string{"boot", "token sekret", "unhealthy"}); !reflect.DeepEqual(row.LogTail, []string{"boot", "token [REDACTED]", "unhealthy"}) ||
		gotProject != project.ID || gotEntry == uuid.Nil || !strings.Contains(gotImage, "redis") {
		t.Fatalf("hooked %+v project %v image %q", row.LogTail, gotProject, gotImage)
	}
	// Absent and empty lines store no tail.
	if row := send(conn, nil); len(row.LogTail) != 0 {
		t.Fatalf("absent %+v", row.LogTail)
	}
	if row := send(conn, []string{}); len(row.LogTail) != 0 {
		t.Fatalf("empty %+v", row.LogTail)
	}
	// A hook that cannot open a secret: no tail, the row is still stored.
	failHook = true
	if row := send(conn, []string{"x"}); row.Outcome != "auto_restarted" || len(row.LogTail) != 0 {
		t.Fatalf("failed hook %+v", row)
	}
	failHook = false
	// Bad lines drop the frame (acked, nothing stored).
	before, _ := st.ListImageDeploys(ctx, roll.ID, hostID)
	for name, lines := range map[string]any{
		"too many":  make([]string, 51),
		"too long":  []string{strings.Repeat("x", 2049)},
		"not array": "x",
	} {
		id := uuid.New().String()
		f := autoFrame(id, "p", "roll", "restart", "ok", digest, now())
		f["lines"] = lines
		writeMsg(t, conn, f)
		expectAck(t, conn, id)
		if after, _ := st.ListImageDeploys(ctx, roll.ID, hostID); len(after) != len(before) {
			t.Fatalf("%s: stored", name)
		}
	}
}
