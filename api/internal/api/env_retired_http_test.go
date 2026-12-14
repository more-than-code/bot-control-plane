package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
)

// TestRetiredSecretRedaction (api-v1 v1.74, DD 89hd): after Regenerate the
// old value stays redacted in logs and auto action tails until the entry
// is redeployed on every host it ran on; then the retired row is pruned.
func TestRetiredSecretRedaction(t *testing.T) {
	w, sc, tok, _ := refsWorld(t, allowImages())
	ctx := context.Background()
	project := sc.project.ID.String()
	host := sc.host.ID.String()
	genKey(t, w, tok, project, "gen", "API_KEY", `{"kind":"password"}`)
	old := reveal(t, w, tok, project, "gen", "API_KEY")
	createImage(t, w, tok, sc.project.ID, "web", `{"kind":"service","image":"nginx","env_sets":["gen"]}`)
	status, env, _ := postImage(t, w, tok, project, "web", "deploy", host, "rt-1", nil)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	entry, err := w.mem.GetCatalogEntry(ctx, sc.project.ID, "web")
	if err != nil {
		t.Fatal(err)
	}
	img, err := catalog.ParseStored(entry.ImageRaw)
	if err != nil {
		t.Fatal(err)
	}

	status, env, _ = mustCall(t, w, tok, http.MethodPost, regeneratePath(project, "gen", "API_KEY"), `{"generate":{"kind":"password"}}`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	fresh := reveal(t, w, tok, project, "gen", "API_KEY")
	if fresh == old {
		t.Fatal("regenerate kept the value")
	}
	// The running container still holds the old value: its logs (the agent
	// echoes the env of the deploy it runs) and auto action lines hide it.
	status, env, raw := postImage(t, w, tok, project, "web", "logs", host, "", nil)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if strings.Contains(raw, old) || strings.Contains(raw, old[:8]) {
		t.Fatal("logs show the replaced value")
	}
	tail, ok := w.srv.AutoTailHook(ctx, sc.project.ID, entry.ID, img, []string{"old " + old, "new " + fresh})
	if !ok || strings.Contains(strings.Join(tail, "\n"), old[:8]) || strings.Contains(strings.Join(tail, "\n"), fresh[:8]) {
		t.Fatalf("auto tail %v %v", ok, tail)
	}

	// A redeploy on the only host, a minute later, prunes the retired value.
	later := w.srv.now().Add(time.Minute)
	w.srv.Now = func() time.Time { return later }
	status, env, _ = postImage(t, w, tok, project, "web", "deploy", host, "rt-2", nil)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if rows, err := w.mem.ListLiveRetired(ctx, sc.project.ID, entry.ID); err != nil || len(rows) != 0 {
		t.Fatalf("live after redeploy %d %v", len(rows), err)
	}
	if n, err := w.mem.PruneRetired(ctx, nil); err != nil || n != 0 {
		t.Fatalf("not pruned by the deploy: %d %v", n, err)
	}
	tail, ok = w.srv.AutoTailHook(ctx, sc.project.ID, entry.ID, img, []string{"old " + old})
	if !ok || !strings.Contains(strings.Join(tail, "\n"), old) {
		t.Fatalf("an old value nothing runs is still redacted: %v %v", ok, tail)
	}
}

// TestRetiredSecretFailsClosed: a retired value that does not open makes
// redactValuesCheck report failed, so an auto action tail is not stored.
func TestRetiredSecretFailsClosed(t *testing.T) {
	w, sc, tok, _ := refsWorld(t, allowImages())
	ctx := context.Background()
	project := sc.project.ID.String()
	host := sc.host.ID.String()
	// The entry references no secret: only the retired value can fail.
	createImage(t, w, tok, sc.project.ID, "plainweb", `{"kind":"service","image":"nginx"}`)
	status, env, _ := postImage(t, w, tok, project, "plainweb", "deploy", host, "fc-1", nil)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	putKey(t, w, tok, project, "other", "TOKEN", "typed-token-value-0001", nil)
	putKey(t, w, tok, project, "other", "TOKEN", "typed-token-value-0002", nil)
	entry, err := w.mem.GetCatalogEntry(ctx, sc.project.ID, "plainweb")
	if err != nil {
		t.Fatal(err)
	}
	img, err := catalog.ParseStored(entry.ImageRaw)
	if err != nil {
		t.Fatal(err)
	}
	// Rule 2 does not look at the sets the entry references now.
	tail, ok := w.srv.AutoTailHook(ctx, sc.project.ID, entry.ID, img, []string{"saw typed-token-value-0001"})
	if !ok || strings.Contains(tail[0], "typed-token-value-0001") {
		t.Fatalf("retired value of another set %v %v", ok, tail)
	}
	w.srv.Secrets = testBoxByte(t, 8)
	if tail, ok := w.srv.AutoTailHook(ctx, sc.project.ID, entry.ID, img, []string{"saw typed-token-value-0001"}); ok || tail != nil {
		t.Fatalf("stored a tail with an unopened retired value: %v", tail)
	}
}
