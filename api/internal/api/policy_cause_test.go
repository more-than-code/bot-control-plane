package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/more-than-code/bot-control-plane/api/internal/agentws"
)

// agent-protocol v1.33: a policy_denied deploy names the host check that
// refused it, the history and readiness say the same, and only an image
// refusal (or one that names no cause) gets the image snippet fix.
func TestPolicyDeniedCause(t *testing.T) {
	w := newWorld(t)
	owner := w.user("owner@ex.com", "Owner")
	sc := w.scene(owner, w.user("a@ex.com", "A"), w.user("v@ex.com", "V"), w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	project, host := sc.project.ID.String(), sc.host.ID.String()
	tok := w.token(owner.ID)
	created := createImage(t, w, tok, sc.project.ID, "web", `{"kind":"service","image":"ghcr.io/joe/app:1"}`)
	entryID := uuid.MustParse(created["id"].(string))
	var cause atomic.Value
	cause.Store("")
	conn := helloAgent(t, w, sc.host, sc.credPlain, sc.credID, allowImages(), nil)
	watchTasks(t, conn, func(msg map[string]any) map[string]any {
		rej := map[string]any{"v": 1, "type": "task_reject", "task_id": msg["task_id"], "error_code": "policy_denied"}
		if c := cause.Load().(string); c != "" {
			rej["cause"] = c
		}
		return rej
	})
	cases := []struct {
		cause, msg, fix string
	}{
		{"images_off", "the host's runner.toml does not enable images; an org admin turns them on on the host's Policy tab", "none"},
		{"project", "the host's allowlist does not include this project; an org admin adds it on the host's Policy tab", "allow_project"},
		{"image", "the host does not allow this image; an org admin allows it on the host's Policy tab", "host_policy_snippet"},
		{"digest", "the host allows this image only at other digests", "none"},
		{"shared_network", "a network in the spec is not open to this project on the host", "none"},
		{"host_network", "host networking is not allowed for this project on the host", "none"},
		{"private_port", "this host does not allow private ports; its root adds private_interface to runner.toml", "none"},
		// An older agent, or a cause this API does not know: today's text.
		{"", agentws.PolicyDenied, "host_policy_snippet"},
		{"acme/web", agentws.PolicyDenied, "host_policy_snippet"},
	}
	for i, tc := range cases {
		at := w.now.Add(time.Duration(i) * time.Second)
		w.srv.Now = func() time.Time { return at }
		cause.Store(tc.cause)
		status, env, _ := postImage(t, w, tok, project, "web", "deploy", host, "c-"+strconv.Itoa(i), nil)
		mustHTTP(t, status, env, http.StatusForbidden, "forbidden", tc.msg)
		rows, err := w.mem.ListImageDeploys(context.Background(), entryID, sc.host.ID)
		found := false
		for _, row := range rows {
			if row.StartedAt.Equal(at) && row.Reason != nil && strings.Contains(*row.Reason, tc.msg) {
				found = true
			}
		}
		if err != nil || len(rows) != i+1 || !found {
			t.Fatalf("%q: history %v %v", tc.cause, rows, err)
		}
		_, checks, _ := readinessOf(t, w, tok, project, "web", host)
		c := findCheck(t, checks, "host_policy")
		if c.Status != "missing" || c.Fix["action"] != tc.fix {
			t.Fatalf("%q: readiness %+v", tc.cause, c)
		}
		// api-v1 v1.77: this host is not console-managed, so readiness names
		// the root's step instead of the Policy tab.
		want := tc.msg
		if i := strings.Index(want, "; an org admin "); i >= 0 {
			want = want[:i] + rootPolicyClause
		}
		switch tc.fix {
		case "host_policy_snippet":
			if c.Message != "this host does not allow image ghcr.io/joe/app" || c.Fix["image_pattern"] != "ghcr.io/joe/app" {
				t.Fatalf("%q: snippet %+v", tc.cause, c)
			}
		case "allow_project":
			if c.Message != want || c.Fix["project"] != sc.project.Slug || c.Fix["host_id"] != host || c.Fix["managed"] != false {
				t.Fatalf("%q: allow %+v", tc.cause, c)
			}
		default:
			if c.Message != want {
				t.Fatalf("%q: message %q", tc.cause, c.Message)
			}
		}
	}
}

func TestRejectCause(t *testing.T) {
	for in, want := range map[string]string{
		"images_off": "images_off", "project": "project", "image": "image", "digest": "digest",
		"shared_network": "shared_network", "host_network": "host_network", "private_port": "private_port",
		"": "", "Image": "", "acme": "", "ghcr.io/joe/app": "",
	} {
		if got := agentws.RejectCause(in); got != want {
			t.Fatalf("%q: %q", in, got)
		}
	}
	if agentws.PolicyCauseMessage("nope") != agentws.PolicyDenied {
		t.Fatal("unknown cause message")
	}
}
