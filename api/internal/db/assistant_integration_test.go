package db

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
	"github.com/more-than-code/product-kit/server/usage"
	"github.com/more-than-code/product-kit/server/usage/usagetest"
)

// Chats with the support agent (api-v1 v1.116, migration 0072).

const assistantMigration = "0072_assistant.sql"

func TestAssistantMigrationText(t *testing.T) {
	if !numberedSQL(assistantMigration) || numberedSQL("0072_assistant.down.sql") {
		t.Fatal("0072 numbering")
	}
	body, err := migrations.FS.ReadFile(assistantMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	// Four tables, four indexes, the revoke and two grants.
	if stmts := splitSQL(string(body)); len(stmts) != 11 {
		t.Fatalf("0072 splits into %d statements, want 11", len(stmts))
	}
	down, err := migrations.FS.ReadFile("0072_assistant.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if s := string(down); !strings.Contains(s, "DELETE FROM app.schema_migrations WHERE name = '"+assistantMigration+"'") ||
		!strings.Contains(s, "\nBEGIN;") || !strings.HasSuffix(strings.TrimSpace(s), "COMMIT;") {
		t.Fatal("down script")
	}
}

// TestAssistantAsAPIRole runs the store with the grants the API has.
func TestAssistantAsAPIRole(t *testing.T) {
	ctx, owner, api := reportStores(t)
	p := func(t *testing.T) parity {
		return parity{t: t, st: api, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: newTag()}
	}
	t.Run("chats", func(t *testing.T) { assistantChats(p(t)) })
	t.Run("actions", func(t *testing.T) { assistantActions(p(t)) })
	t.Run("usage", func(t *testing.T) {
		usagetest.Run(t, func(t *testing.T) usage.Store {
			if _, err := owner.pool.Exec(ctx, `DELETE FROM app.ai_usage`); err != nil {
				t.Fatal(err)
			}
			return api.AIUsage()
		})
	})
	t.Run("stops", func(t *testing.T) {
		p := p(t)
		mine, theirs, turn := p.user("mine").ID.String(), p.user("theirs").ID.String(), uuid.NewString()
		stops := api.AssistantStops()
		for range 2 {
			if err := stops.RecordStop(ctx, mine, turn); err != nil {
				t.Fatal(err)
			}
		}
		if ok, err := stops.Stopped(ctx, mine, turn); err != nil || !ok {
			t.Fatalf("stopped %v %v", ok, err)
		}
		if ok, err := stops.Stopped(ctx, theirs, turn); err != nil || ok {
			t.Fatalf("another person's turn %v %v", ok, err)
		}
		if err := api.PruneAssistant(ctx, time.Time{}, time.Now().Add(time.Hour), time.Time{}); err != nil {
			t.Fatal(err)
		}
		if ok, err := stops.Stopped(ctx, mine, turn); err != nil || ok {
			t.Fatalf("kept after the sweep %v %v", ok, err)
		}
	})
	t.Run("old usage is swept", func(t *testing.T) {
		now := time.Now().UTC()
		for _, at := range []time.Time{now, now.Add(-91 * 24 * time.Hour)} {
			if err := api.AIUsage().Record(ctx, usage.Row{Account: "sweep", Plan: "sweep", CostMicroUSD: 1, At: at}); err != nil {
				t.Fatal(err)
			}
		}
		if err := api.PruneAssistant(ctx, time.Time{}, time.Time{}, now.Add(-90*24*time.Hour)); err != nil {
			t.Fatal(err)
		}
		if n, err := api.AIUsage().SpentSince(ctx, "sweep", time.Time{}); err != nil || n != 1 {
			t.Fatalf("%d %v", n, err)
		}
	})
	t.Run("a deleted account takes its chats along", func(t *testing.T) {
		var n int
		if err := owner.pool.QueryRow(ctx, `SELECT count(*) FROM pg_constraint
WHERE conname IN ('assistant_chats_user_fk', 'assistant_messages_chat_fk', 'assistant_turn_stops_user_fk') AND confdeltype = 'c'`).Scan(&n); err != nil || n != 3 {
			t.Fatalf("%d cascades %v", n, err)
		}
	})
}

func TestParityAssistant(t *testing.T) { runParity(t, assistantChats) }

func assistantTurn(turn uuid.UUID, question, answer, ended string, at time.Time) []store.AssistantMessage {
	part := func(text string) json.RawMessage {
		raw, _ := json.Marshal([]map[string]string{{"type": "text", "text": text}})
		return raw
	}
	return []store.AssistantMessage{
		{TurnID: turn, Role: store.AssistantRoleUser, Text: question, Parts: part(question), CreatedAt: at},
		{TurnID: turn, Role: store.AssistantRoleAgent, Text: answer, Parts: part(answer), Ended: ended, CreatedAt: at.Add(time.Second)},
	}
}

func assistantChats(p parity) {
	t, ctx, st := p.t, p.ctx, p.st
	mine, theirs := p.user("mine").ID, p.user("theirs").ID
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	texts := func(user, chat uuid.UUID, limit int) string {
		t.Helper()
		_, msgs, err := st.GetAssistantChat(ctx, user, chat, limit)
		must(err)
		var out []string
		for _, m := range msgs {
			out = append(out, m.Text)
		}
		return strings.Join(out, " ")
	}
	if ok, err := st.EmailConfirmed(ctx, mine); err != nil || !ok {
		t.Fatalf("confirmed %v %v", ok, err)
	}
	if ok, err := st.EmailConfirmed(ctx, uuid.New()); err != nil || ok {
		t.Fatalf("nobody's address is confirmed: %v %v", ok, err)
	}

	first, second := uuid.New(), uuid.New()
	turn, failed, again := uuid.New(), uuid.New(), uuid.New()
	must(st.StartAssistantChat(ctx, mine, first, "First", p.at))
	must(st.StartAssistantChat(ctx, mine, first, "Another title", p.at.Add(time.Minute)))
	if chats, err := st.ListAssistantChats(ctx, mine, 10); err != nil || len(chats) != 0 {
		t.Fatalf("a chat with no message is listed: %v %v", chats, err)
	}
	must(st.SaveAssistantTurn(ctx, mine, first, uuid.Nil, assistantTurn(turn, "q1", "a1", "finish", p.at.Add(2*time.Minute))))
	must(st.SaveAssistantTurn(ctx, mine, first, uuid.Nil, assistantTurn(failed, "q2", "", "error", p.at.Add(3*time.Minute))))
	action := uuid.New()
	retried := assistantTurn(again, "q2", "a2", "finish", p.at.Add(4*time.Minute))
	retried[0].FollowUp = &action
	must(st.SaveAssistantTurn(ctx, mine, first, failed, retried))
	chat, msgs, err := st.GetAssistantChat(ctx, mine, first, 10)
	if err != nil || chat.ID != first || chat.Title != "First" || !chat.CreatedAt.Equal(p.at) || !chat.UpdatedAt.Equal(p.at.Add(4*time.Minute+time.Second)) || len(msgs) != 4 {
		t.Fatalf("%+v %+v %v", chat, msgs, err)
	}
	if f := msgs[2].FollowUp; f == nil || *f != action || msgs[0].FollowUp != nil || msgs[3].FollowUp != nil {
		t.Fatalf("follow-ups %v %v %v", msgs[0].FollowUp, f, msgs[3].FollowUp)
	}
	last := msgs[3]
	var parts []map[string]string
	must(json.Unmarshal(last.Parts, &parts))
	if last.TurnID != again || last.Role != store.AssistantRoleAgent || last.Ended != "finish" || parts[0]["text"] != "a2" || !last.CreatedAt.Equal(p.at.Add(4*time.Minute+time.Second)) {
		t.Fatalf("last %+v", last)
	}
	if got := texts(mine, first, 10); got != "q1 a1 q2 a2" {
		t.Fatalf("messages %q", got)
	}
	if got := texts(mine, first, 2); got != "q2 a2" {
		t.Fatalf("the newest two %q", got)
	}

	// The same id is another chat for another person.
	if _, _, err := st.GetAssistantChat(ctx, theirs, first, 10); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("read another person's chat: %v", err)
	}
	if err := st.SaveAssistantTurn(ctx, theirs, first, turn, assistantTurn(uuid.New(), "x", "y", "finish", p.at)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("wrote to another person's chat: %v", err)
	}
	if err := st.DeleteAssistantChat(ctx, theirs, first); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("deleted another person's chat: %v", err)
	}
	must(st.StartAssistantChat(ctx, theirs, first, "Theirs", p.at))
	must(st.SaveAssistantTurn(ctx, theirs, first, uuid.Nil, assistantTurn(uuid.New(), "their", "own", "finish", p.at)))
	if got := texts(mine, first, 10); got != "q1 a1 q2 a2" {
		t.Fatalf("mixed with another person's: %q", got)
	}

	must(st.StartAssistantChat(ctx, mine, second, "Second", p.at))
	must(st.SaveAssistantTurn(ctx, mine, second, uuid.Nil, assistantTurn(uuid.New(), "q", "a", "finish", p.at.Add(time.Hour))))
	chats, err := st.ListAssistantChats(ctx, mine, 10)
	if err != nil || len(chats) != 2 || chats[0].ID != second || chats[1].ID != first {
		t.Fatalf("listed %+v %v", chats, err)
	}
	if chats, err = st.ListAssistantChats(ctx, mine, 1); err != nil || len(chats) != 1 {
		t.Fatalf("listed %+v %v", chats, err)
	}

	// Deleted at once, and a reply that ends later does not bring it back.
	must(st.DeleteAssistantChat(ctx, mine, second))
	if _, _, err := st.GetAssistantChat(ctx, mine, second, 10); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("deleted: %v", err)
	}
	if err := st.SaveAssistantTurn(ctx, mine, second, uuid.Nil, assistantTurn(uuid.New(), "q", "a", "finish", p.at)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("saved into a deleted chat: %v", err)
	}

	// The sweep goes by each message's own age.
	must(st.PruneAssistant(ctx, p.at.Add(150*time.Second), time.Time{}, time.Time{}))
	if got := texts(mine, first, 10); got != "q2 a2" {
		t.Fatalf("after the sweep %q", got)
	}
	if _, _, err := st.GetAssistantChat(ctx, theirs, first, 10); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("an old chat is kept: %v", err)
	}
}

// TestAssistantMigration runs 0072 up, down, and up again on a test database.
func TestAssistantMigration(t *testing.T) {
	ctx, d, _ := reportStores(t)
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	t.Cleanup(func() {
		if err := Migrate(context.Background(), url); err != nil {
			t.Errorf("restore 0072: %v", err)
		}
	})
	applied := func(want int) {
		t.Helper()
		var tables int
		if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables
WHERE table_schema = 'app' AND table_name IN ('assistant_chats', 'assistant_messages', 'assistant_turn_stops', 'ai_usage')`).Scan(&tables); err != nil || tables != want {
			t.Fatalf("%d tables, want %d, %v", tables, want, err)
		}
		if want == 0 {
			return
		}
		assertTablePrivs(t, d, ctx, "assistant_chats", true, true, false, true, []string{"updated_at"})
		for _, table := range []string{"assistant_messages", "assistant_turn_stops", "ai_usage"} {
			assertTablePrivs(t, d, ctx, table, true, true, false, true, nil)
		}
	}
	applied(4)
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	// 0077 builds on these tables.
	dropAssistantActions(t, ctx, conn)
	body, err := migrations.FS.ReadFile("0072_assistant.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0072 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+assistantMigration+`'`); err != nil {
		t.Fatal(err)
	}
	applied(0)
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("up again: %v", err)
	}
	applied(4)
}
