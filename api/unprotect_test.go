package api

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/internal/testuser"
)

// memHost is the store as the command opens it.
type memHost struct {
	*memstore.Mem
	closed bool
}

func (m *memHost) Close() { m.closed = true }

// TestUnprotect runs the host's command with no API running: it needs only
// the database (docs/spec-protected-projects.md, "Getting back in").
func TestUnprotect(t *testing.T) {
	ctx, now := context.Background(), time.Now().UTC()
	mem := &memHost{Mem: memstore.New()}
	owner, err := testuser.Google(ctx, mem.Mem, testuser.Person{Subject: "o", Email: "o@ex.com", Name: "O", At: now})
	if err != nil {
		t.Fatal(err)
	}
	org, err := mem.CreateOrg(ctx, owner.ID, "Acme", "acme", "acme", now)
	if err != nil {
		t.Fatal(err)
	}
	var projects []store.Project
	for _, name := range []string{"Shop", "Other"} {
		p, err := mem.CreateProject(ctx, org.ID, owner.ID, name, strings.ToLower(name), now)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := mem.SetProjectProtected(ctx, p.ID, true, now); err != nil {
			t.Fatal(err)
		}
		projects = append(projects, p)
	}
	getenv := func(k string) string {
		return map[string]string{
			"BOT_API_LISTEN": "127.0.0.1:0", "DATABASE_URL": "postgres://user:hunter2@example.invalid/deploybot",
			"BOT_API_GOOGLE_CLIENT_ID": "id", "BOT_API_GOOGLE_CLIENT_SECRET": "secret",
			"BOT_API_DEVICE_VERIFICATION_URI": "http://127.0.0.1/device", "BOT_API_AGENT_WS_URL": "ws://127.0.0.1/agent/v1/ws",
			"BOT_API_OAUTH_REDIRECT_URIS": "http://127.0.0.1/callback",
		}[k]
	}
	open := func(context.Context, string) (hostStore, error) { return mem, nil }
	run := func(open func(context.Context, string) (hostStore, error), args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		code := unprotect(ctx, args, getenv, open, &out, &errOut)
		return code, out.String(), errOut.String()
	}
	protected := func(i int) bool {
		p, err := mem.GetProject(ctx, projects[i].ID)
		if err != nil {
			t.Fatal(err)
		}
		return p.Protected
	}

	usage := "usage: deploybot-server unprotect <organization-name>/<project-slug>\n"
	for _, args := range [][]string{{}, {"acme"}, {"acme/"}, {"/shop"}, {"acme/shop/x"}, {"acme/shop", "acme/other"}, {"acme/shop", "--force"}} {
		if code, out, errOut := run(open, args...); code != 1 || out != "" || errOut != usage {
			t.Fatalf("%q: %d %q %q", args, code, out, errOut)
		}
	}
	for _, name := range []string{"acme/nope", "nope/shop"} {
		if code, out, errOut := run(open, name); code != 1 || out != "" || errOut != "no such project\n" {
			t.Fatalf("%s: %d %q %q", name, code, out, errOut)
		}
	}
	down := func(context.Context, string) (hostStore, error) { return nil, errors.New("database connection failed") }
	if code, out, errOut := run(down, "acme/shop"); code != 1 || out != "" || strings.Contains(errOut, "hunter2") {
		t.Fatalf("no database: %d %q %q", code, out, errOut)
	}
	if !protected(0) || !protected(1) {
		t.Fatal("a refused command changed something")
	}

	mem.closed = false
	if code, out, errOut := run(open, "acme/shop"); code != 0 || out != "protection is off for acme/shop\n" || errOut != "" || !mem.closed {
		t.Fatalf("%d %q %q closed %v", code, out, errOut, mem.closed)
	}
	if protected(0) || !protected(1) {
		t.Fatal("it is not that project alone")
	}
	rows := mem.AllAudits()
	if len(rows) != 1 || rows[0].Action != audit.ActionProjectUnprotect || rows[0].Via != audit.ViaSystem ||
		rows[0].ActorUserID != nil || !strings.Contains(string(rows[0].Detail), `"via":"host"`) {
		t.Fatalf("audit %+v", rows)
	}
	// Again says the same and writes nothing.
	if code, out, _ := run(open, "acme/shop"); code != 0 || out != "protection is off for acme/shop\n" || len(mem.AllAudits()) != 1 {
		t.Fatalf("again: %d %q", code, out)
	}
}
