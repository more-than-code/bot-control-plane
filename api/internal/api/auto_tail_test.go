package api

import (
	"context"
	"strings"
	"testing"

	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
)

// TestAutoTailHook: an agent auto action's lines are redacted with the
// entry's secret values and capped like a deploy tail (api-v1 v1.68 item 2).
func TestAutoTailHook(t *testing.T) {
	w, sc, tok, _ := refsWorld(t, allowImages())
	createImage(t, w, tok, sc.project.ID, "web", `{"kind":"service","image":"nginx","env_sets":["db"]}`)
	entry, err := w.mem.GetCatalogEntry(context.Background(), sc.project.ID, "web")
	if err != nil {
		t.Fatal(err)
	}
	img, err := catalog.ParseStored(entry.ImageRaw)
	if err != nil {
		t.Fatal(err)
	}
	lines := []string{"connecting with " + refPassword}
	for i := 0; i < 60; i++ {
		lines = append(lines, "tick")
	}
	lines = append(lines, "password "+refPassword+" refused")
	tail, ok := w.srv.AutoTailHook(context.Background(), sc.project.ID, entry.ID, img, lines)
	if !ok {
		t.Fatal("hook failed")
	}
	if len(tail) != maxAgentLines || strings.Contains(strings.Join(tail, "\n"), refPassword) || !strings.HasPrefix(tail[len(tail)-1], "password") {
		t.Fatalf("tail %d %q", len(tail), tail[len(tail)-1])
	}
}
