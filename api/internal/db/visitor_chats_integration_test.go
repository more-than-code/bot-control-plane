package db

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
	"github.com/more-than-code/product-kit/server/visitorchat"
)

// What visitors ask (api-v1 v1.133, migration 0082).

const (
	visitorChatsMigration     = "0082_visitor_chats.sql"
	visitorChatsMigrationDown = "0082_visitor_chats.down.sql"
)

func TestVisitorChatsMigrationText(t *testing.T) {
	if !numberedSQL(visitorChatsMigration) || numberedSQL(visitorChatsMigrationDown) {
		t.Fatal("0082 numbering")
	}
	body, err := migrations.FS.ReadFile(visitorChatsMigration)
	if err != nil {
		t.Fatal(err)
	}
	// Three tables, an index, the revoke and two grants.
	if stmts := splitSQL(string(body)); len(stmts) != 7 {
		t.Fatalf("0082 splits into %d statements, want 7", len(stmts))
	}
	down, err := migrations.FS.ReadFile(visitorChatsMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(down); !strings.Contains(s, "DELETE FROM app.schema_migrations WHERE name = '"+visitorChatsMigration+"'") ||
		!strings.Contains(s, "\nBEGIN;") || !strings.HasSuffix(strings.TrimSpace(s), "COMMIT;") {
		t.Fatal("down script")
	}
}

func TestParityVisitorChats(t *testing.T) {
	runParity(t, func(p parity) { clearVisitors(p); visitorChatsScenario(p) })
}

// TestVisitorChatsAsAPIRole runs the scenario with the grants the API has.
func TestVisitorChatsAsAPIRole(t *testing.T) {
	ctx, _, api := reportStores(t)
	p := parity{t: t, st: api, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: newTag()}
	clearVisitors(p)
	visitorChatsScenario(p)
}

func clearVisitors(p parity) {
	p.t.Helper()
	if err := p.st.DeleteVisitorChats(p.ctx); err != nil {
		p.t.Fatal(err)
	}
	if _, err := p.st.RemoveVisitorKey(p.ctx); err != nil {
		p.t.Fatal(err)
	}
}

func visitorChatsScenario(p parity) {
	t, st, ctx := p.t, p.st, p.ctx
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	yes := func(want bool) func(bool, error) {
		return func(got bool, err error) {
			t.Helper()
			if err != nil || got != want {
				t.Fatalf("%v %v, want %v", got, err, want)
			}
		}
	}
	day := func(n int) time.Time { return time.Date(2026, 12, n, 0, 0, 0, 0, time.UTC) }
	one, two := bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)
	lim := store.VisitorLimits{PerDay: 3, Chats: 5, Bytes: 1000}
	chat := func(id, name string, n int, dropped int, turns ...visitorchat.KeptTurn) store.VisitorChat {
		return store.VisitorChat{ID: strings.Repeat("A", 20) + id, Chat: name, Language: "zh-CN", Day: day(n), Turns: turns, Dropped: dropped}
	}
	turn := func(q, a string) visitorchat.KeptTurn {
		return visitorchat.KeptTurn{Question: q, Answer: a, End: visitorchat.KeptAnswered}
	}

	// The key.
	if at, err := st.VisitorKeyMade(ctx); err != nil || at != nil {
		t.Fatalf("%v %v", at, err)
	}
	yes(false)(st.VisitorKeyIs(ctx, one))
	first := chat("1", "ask", 20, 0, turn("What does it cost?", "It is free 100%."), turn("Et <b>pi4</b>?", "Nein"))
	if err := st.SaveVisitorChat(ctx, one, first, lim); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("saved without a key: %v", err)
	}
	must(st.SetVisitorKey(ctx, one, p.at))
	yes(true)(st.VisitorKeyIs(ctx, one))
	must(st.SetVisitorKey(ctx, two, p.at.Add(time.Hour)))
	yes(false)(st.VisitorKeyIs(ctx, one))
	if at, err := st.VisitorKeyMade(ctx); err != nil || at == nil || !at.Equal(p.at.Add(time.Hour)) {
		t.Fatalf("%v %v", at, err)
	}
	if err := st.SaveVisitorChat(ctx, one, first, lim); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("saved with the old key: %v", err)
	}

	// Saving: once by id, and within each limit.
	if n, last, err := st.VisitorChatTotals(ctx); err != nil || n != 0 || last != nil {
		t.Fatalf("%d %v %v", n, last, err)
	}
	must(st.SaveVisitorChat(ctx, two, first, lim))
	again := first
	again.Turns = []visitorchat.KeptTurn{turn("other", "")}
	must(st.SaveVisitorChat(ctx, two, again, lim))
	must(st.SaveVisitorChat(ctx, two, chat("3", "demo", 20, 2, turn("Redeploy", "Done")), lim))
	must(st.SaveVisitorChat(ctx, two, chat("2", "ask", 20, 0, turn("它要多少钱？", "")), lim))
	full := func(c store.VisitorChat, lim store.VisitorLimits) {
		t.Helper()
		if err := st.SaveVisitorChat(ctx, two, c, lim); !errors.Is(err, store.ErrConflict) {
			t.Fatalf("over a limit: %v", err)
		}
	}
	full(chat("4", "ask", 20, 0, turn("a", "b")), lim)
	must(st.SaveVisitorChat(ctx, two, chat("0", "ask", 22, 1, turn("Is it free?", "Yes")), lim))
	full(chat("5", "ask", 22, 0, turn(strings.Repeat("x", 990), "")), lim)
	must(st.SaveVisitorChat(ctx, two, chat("6", "ask", 21, 0, turn("ÄGYPTEN", "")), lim))
	full(chat("7", "ask", 23, 0, turn("a", "b")), lim)
	if n, last, err := st.VisitorChatTotals(ctx); err != nil || n != 5 || last == nil || !last.Equal(day(22)) {
		t.Fatalf("%d %v %v", n, last, err)
	}

	// Search: newest day first, then by id, in pages.
	find := func(q store.VisitorSearch, want string) []store.VisitorChat {
		t.Helper()
		if q.Limit == 0 {
			q.Limit = 10
		}
		got, err := st.SearchVisitorChats(ctx, q)
		must(err)
		ids := ""
		for _, c := range got {
			ids += c.ID[20:]
		}
		if ids != want {
			t.Fatalf("%+v finds %q, want %q", q, ids, want)
		}
		return got
	}
	all := find(store.VisitorSearch{}, "06123")
	if !reflect.DeepEqual(all[2], first) {
		t.Fatalf("%+v", all[2])
	}
	page := find(store.VisitorSearch{Limit: 3}, "061")
	find(store.VisitorSearch{Limit: 3, After: &store.Cursor{At: page[2].Day, ID: page[2].ID}}, "23")
	d20 := day(20)
	find(store.VisitorSearch{Day: &d20, Chat: "ask"}, "12")
	find(store.VisitorSearch{Words: []string{"FREE"}}, "01")
	find(store.VisitorSearch{Words: []string{"free", "cost"}}, "1")
	find(store.VisitorSearch{Words: []string{"多少钱"}}, "2")
	find(store.VisitorSearch{Words: []string{"100%"}}, "1")
	find(store.VisitorSearch{Words: []string{"%"}, Day: &d20}, "1")
	find(store.VisitorSearch{Words: []string{"answered"}}, "")

	// A week.
	counts, err := st.CountVisitorChats(ctx, day(20), day(21))
	if want := []store.VisitorCount{{Chat: "ask", Chats: 3, Questions: 4}, {Chat: "demo", Chats: 1, Questions: 1, Dropped: 2}}; err != nil || !reflect.DeepEqual(counts, want) {
		t.Fatalf("%+v %v", counts, err)
	}
	between, err := st.VisitorChatsBetween(ctx, day(20), day(21), 0)
	if err != nil || len(between) != 4 || between[0].ID != first.ID || between[3].ID[20:] != "6" {
		t.Fatalf("%+v %v", between, err)
	}
	if part, err := st.VisitorChatsBetween(ctx, day(20), day(21), first.Size()+1); err != nil || len(part) != 1 {
		t.Fatalf("%+v %v", part, err)
	}

	// Its summary, made and mailed once.
	week := day(13)
	yes(true)(st.ClaimVisitorSummary(ctx, week, p.at))
	yes(false)(st.ClaimVisitorSummary(ctx, week, p.at))
	yes(false)(st.MailVisitorSummary(ctx, week, &p.at)) // nothing to mail yet
	must(st.ReleaseVisitorSummary(ctx, week))
	yes(true)(st.ClaimVisitorSummary(ctx, week, p.at))
	must(st.FinishVisitorSummary(ctx, week, json.RawMessage(`{"a":1}`)))
	must(st.ReleaseVisitorSummary(ctx, week)) // a made one stays
	yes(true)(st.MailVisitorSummary(ctx, week, &p.at))
	yes(false)(st.MailVisitorSummary(ctx, week, &p.at))
	yes(true)(st.MailVisitorSummary(ctx, week, nil))
	yes(true)(st.MailVisitorSummary(ctx, week, &p.at))
	if err := st.FinishVisitorSummary(ctx, day(6), json.RawMessage(`{}`)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("finished what was not claimed: %v", err)
	}
	yes(true)(st.ClaimVisitorSummary(ctx, day(20), p.at))
	sums, err := st.ListVisitorSummaries(ctx, 5)
	if err != nil || len(sums) != 2 || !sums[0].Week.Equal(day(20)) || sums[0].Result != nil || sums[0].MailedAt != nil || !sums[0].StartedAt.Equal(p.at) ||
		string(bytes.ReplaceAll(sums[1].Result, []byte(" "), nil)) != `{"a":1}` || sums[1].MailedAt == nil {
		t.Fatalf("%+v %v", sums, err)
	}
	if sums, err := st.ListVisitorSummaries(ctx, 1); err != nil || len(sums) != 1 {
		t.Fatalf("%+v %v", sums, err)
	}

	// Deleting.
	must(st.DeleteVisitorChat(ctx, first.ID))
	if err := st.DeleteVisitorChat(ctx, first.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("deleted twice: %v", err)
	}
	must(st.PruneVisitorChats(ctx, day(20), day(13)))
	find(store.VisitorSearch{}, "06")
	if sums, err := st.ListVisitorSummaries(ctx, 5); err != nil || len(sums) != 1 {
		t.Fatalf("%+v %v", sums, err)
	}
	must(st.DeleteVisitorChats(ctx))
	find(store.VisitorSearch{}, "")
	if sums, err := st.ListVisitorSummaries(ctx, 5); err != nil || len(sums) != 0 {
		t.Fatalf("%+v %v", sums, err)
	}
	yes(true)(st.RemoveVisitorKey(ctx))
	yes(false)(st.RemoveVisitorKey(ctx))
	yes(false)(st.VisitorKeyIs(ctx, two))
}

func assertVisitorPrivs(t *testing.T, d *DB, ctx context.Context) {
	t.Helper()
	assertTablePrivs(t, d, ctx, "visitor_chats", true, true, false, true, nil)
	assertTablePrivs(t, d, ctx, "visitor_summaries", true, true, true, true, []string{"week", "started_at", "result", "mailed_at"})
	assertTablePrivs(t, d, ctx, "visitor_chat_key", true, true, true, true, []string{"one", "key_hash", "made_at"})
}

// TestVisitorChatsMigration runs 0082 up, down and up again on a test database.
func TestVisitorChatsMigration(t *testing.T) {
	ctx, d, _ := reportStores(t)
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	t.Cleanup(func() {
		if err := Migrate(context.Background(), url); err != nil {
			t.Errorf("restore 0082: %v", err)
		}
	})
	assertVisitorPrivs(t, d, ctx)
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	body, err := migrations.FS.ReadFile(visitorChatsMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0082 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+visitorChatsMigration+`'`); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema = 'app' AND table_name LIKE 'visitor_%'`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("after down: %d %v", left, err)
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("up again: %v", err)
	}
	assertVisitorPrivs(t, d, ctx)
}
