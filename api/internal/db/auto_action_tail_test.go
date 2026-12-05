package db

import (
	"context"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// TestAutoActionLogTail: RecordAutoAction stores the auto action's log tail
// (api-v1 v1.68 item 2), as the owner and as deploybot_api (the role the
// server uses; table-level INSERT from migration 0009), and a replayed id
// does not change it. A row without lines reads back no tail.
func TestAutoActionLogTail(t *testing.T) {
	apiURL := os.Getenv("DEPLOYBOT_TEST_API_DATABASE_URL")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, _, host, entries := autoStoreFixture(t, ctx, 2)
	if apiURL == "" {
		t.Fatal("DEPLOYBOT_TEST_API_DATABASE_URL is not set: give the deploybot_api login on the same test database")
	}
	api, err := Open(ctx, apiURL)
	if err != nil {
		t.Fatal("api login connect failed")
	}
	defer api.Close()
	var role string
	if err := api.pool.QueryRow(ctx, `SELECT current_user`).Scan(&role); err != nil || role != "deploybot_api" {
		t.Fatalf("api login is %q (%v), want deploybot_api", role, err)
	}
	at := time.Now().UTC().Truncate(time.Second)
	lines := []string{"panic: migration failed", "exit status 1"}
	for i, s := range []*DB{d, api} {
		id := uuid.New()
		row, inserted, err := s.RecordAutoAction(ctx, store.AutoAction{ID: id, EntryID: entries[i].ID, HostID: host.ID, Outcome: "auto_rolled_back", At: at, LogTail: lines})
		if err != nil || !inserted {
			t.Fatalf("store %d: inserted %v err %v", i, inserted, err)
		}
		got, err := s.GetImageDeploy(ctx, entries[i].ID, host.ID, row.ID)
		if err != nil || !reflect.DeepEqual(got.LogTail, lines) {
			t.Fatalf("store %d: tail %v err %v", i, got.LogTail, err)
		}
		if _, inserted, err := s.RecordAutoAction(ctx, store.AutoAction{ID: id, EntryID: entries[i].ID, HostID: host.ID, Outcome: "auto_rolled_back", At: at.Add(time.Second), LogTail: []string{"other"}}); err != nil || inserted {
			t.Fatalf("store %d replay: inserted %v err %v", i, inserted, err)
		}
		if got, _ := s.GetImageDeploy(ctx, entries[i].ID, host.ID, row.ID); !reflect.DeepEqual(got.LogTail, lines) {
			t.Fatalf("store %d: replay changed the tail to %v", i, got.LogTail)
		}
	}
	row, _, err := d.RecordAutoAction(ctx, store.AutoAction{ID: uuid.New(), EntryID: entries[0].ID, HostID: host.ID, Outcome: "auto_restarted", At: at.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := d.GetImageDeploy(ctx, entries[0].ID, host.ID, row.ID); err != nil || len(got.LogTail) != 0 {
		t.Fatalf("no lines: tail %v err %v", got.LogTail, err)
	}
}
