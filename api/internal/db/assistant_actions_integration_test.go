package db

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

// Changes the console assistant prepares (api-v1 v1.124, migration 0077).

const (
	assistantActionsMigration     = "0077_assistant_actions.sql"
	assistantActionsMigrationDown = "0077_assistant_actions.down.sql"
)

func TestAssistantActionsMigrationText(t *testing.T) {
	if !numberedSQL(assistantActionsMigration) || numberedSQL(assistantActionsMigrationDown) {
		t.Fatal("0077 numbering")
	}
	body, err := migrations.FS.ReadFile(assistantActionsMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	// The table, three indexes, the revoke, two grants, six columns, two checks
	// taken off and put back.
	if stmts := splitSQL(string(body)); len(stmts) != 17 {
		t.Fatalf("0077 splits into %d statements, want 17", len(stmts))
	}
	down, err := migrations.FS.ReadFile(assistantActionsMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(down); !strings.Contains(s, "DELETE FROM app.schema_migrations WHERE name = '"+assistantActionsMigration+"'") ||
		!strings.Contains(s, "\nBEGIN;") || !strings.HasSuffix(strings.TrimSpace(s), "COMMIT;") {
		t.Fatal("down script")
	}
}

// dropAssistantActions takes 0077 down on conn (already deploybot_owner) and
// forgets it, so that Migrate applies it again after an older migration it
// changed was taken down. A database without 0077 is left as it is.
func dropAssistantActions(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	var table *string
	if err := conn.QueryRow(ctx, `SELECT to_regclass('app.assistant_actions')::text`).Scan(&table); err != nil {
		t.Fatal(err)
	}
	if table == nil {
		return
	}
	dropAssistantRequests(t, ctx, conn) // 0094 changed the table
	body, err := migrations.FS.ReadFile(assistantActionsMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0077 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+assistantActionsMigration+`'`); err != nil {
		t.Fatal(err)
	}
}

func TestParityAssistantActions(t *testing.T) { runParity(t, assistantActions) }

func assistantActions(p parity) {
	t, ctx, st := p.t, p.ctx, p.st
	owner, other := p.user("actor"), p.user("other").ID
	mine := owner.ID
	org := p.org(mine)
	project := p.project(org, mine, "cards")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	chat := uuid.New()
	must(st.StartAssistantChat(ctx, mine, chat, "Cards", p.at))
	n := byte(0)
	plan := func(at time.Time) store.AssistantAction {
		t.Helper()
		n++
		hash := bytes.Repeat([]byte{n}, 16)
		hash = append(hash, project.ID[:]...)
		key := uuid.NewString()
		must(st.PutCatalogWriteConfirmation(ctx, hash, store.CatalogWriteConfirmation{
			UserID: mine, ProjectID: project.ID, Action: "create", EntryName: "e-" + key[:8], Body: json.RawMessage(`{"kind":"service","image":"nginx"}`),
			RequestHash: bytes.Repeat([]byte{1}, 32), IdempotencyKey: key, CreatedAt: at, ExpiresAt: at.Add(store.ConfirmationTTL), Via: audit.ViaAssistant,
		}))
		c, err := st.GetCatalogWriteConfirmation(ctx, hash)
		if err != nil || c.Via != audit.ViaAssistant {
			t.Fatalf("the plan's via %q %v", c.Via, err)
		}
		return store.AssistantAction{ID: uuid.New(), UserID: mine, ChatID: chat, Kind: "version", Level: "ordinary", ProjectID: project.ID, ProjectName: "P",
			Entry: "web", Changes: json.RawMessage(`[{"to": "b", "field": "image"}]`), Plan: "will", PlanTable: store.PlanCatalogWrite, PlanHash: hash,
			IdempotencyKey: key, State: store.ActionWaiting, CreatedAt: at, ExpiresAt: at.Add(store.ConfirmationTTL)}
	}
	put := func(at time.Time) store.AssistantAction {
		t.Helper()
		a := plan(at)
		must(st.PutAssistantAction(ctx, a))
		return a
	}
	state := func(a store.AssistantAction, want string, spent bool) store.AssistantAction {
		t.Helper()
		got, err := st.GetAssistantAction(ctx, mine, a.ID)
		must(err)
		if got.State != want {
			t.Fatalf("state %s, want %s", got.State, want)
		}
		c, err := st.GetCatalogWriteConfirmation(ctx, a.PlanHash)
		must(err)
		if (c.UsedAt != nil) != spent {
			t.Fatalf("%s: the plan is spent: %v, want %v", want, c.UsedAt != nil, spent)
		}
		return got
	}

	first := put(p.at)
	got := state(first, store.ActionWaiting, false)
	var changes []map[string]string
	must(json.Unmarshal(got.Changes, &changes))
	if got.ChatID != chat || got.Kind != "version" || got.Level != "ordinary" || got.ProjectID != project.ID || got.ProjectName != "P" || got.HostID != nil ||
		got.Entry != "web" || changes[0]["to"] != "b" || got.Plan != "will" || got.PlanTable != store.PlanCatalogWrite || !bytes.Equal(got.PlanHash, first.PlanHash) ||
		got.IdempotencyKey != first.IdempotencyKey || !got.CreatedAt.Equal(p.at) || !got.ExpiresAt.Equal(first.ExpiresAt) || got.DecidedAt != nil || got.DeployID != nil {
		t.Fatalf("%+v", got)
	}
	// Another person's action is not there.
	if _, err := st.GetAssistantAction(ctx, other, first.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("read: %v", err)
	}
	if _, err := st.ClaimAssistantAction(ctx, other, first.ID, p.at); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("claimed: %v", err)
	}
	if err := st.CancelAssistantAction(ctx, other, first.ID, p.at); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("cancelled: %v", err)
	}
	stray := plan(p.at)
	stray.ChatID = uuid.New()
	if err := st.PutAssistantAction(ctx, stray); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("an action without a chat: %v", err)
	}

	// A new card takes the waiting one back, with its plan.
	second := put(p.at.Add(time.Second))
	state(first, store.ActionWithdrawn, true)
	must(st.CancelAssistantAction(ctx, mine, second.ID, p.at.Add(2*time.Second)))
	state(second, store.ActionCancelled, true)
	if err := st.CancelAssistantAction(ctx, mine, second.ID, p.at); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("cancelled twice: %v", err)
	}
	if _, err := st.ClaimAssistantAction(ctx, mine, second.ID, p.at); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("claimed after cancel: %v", err)
	}

	// Two presses, and a press beside a withdrawal: one of them decides.
	third := put(p.at.Add(3 * time.Second))
	var won, lost int
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			var err error
			if i%4 == 3 {
				err = st.CancelAssistantAction(ctx, mine, third.ID, p.at.Add(4*time.Second))
			} else {
				_, err = st.ClaimAssistantAction(ctx, mine, third.ID, p.at.Add(4*time.Second))
			}
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				won++
			case errors.Is(err, store.ErrConflict):
				lost++
			default:
				t.Errorf("press: %v", err)
			}
		})
	}
	wg.Wait()
	if won != 1 || lost != 7 {
		t.Fatalf("%d decided it, %d refused", won, lost)
	}

	// Past its time it cannot be claimed.
	fourth := put(p.at.Add(5 * time.Second))
	if _, err := st.ClaimAssistantAction(ctx, mine, fourth.ID, fourth.ExpiresAt); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("claimed when expired: %v", err)
	}
	claimed, err := st.ClaimAssistantAction(ctx, mine, fourth.ID, p.at.Add(6*time.Second))
	if err != nil || claimed.State != store.ActionRunning || claimed.DecidedAt == nil || !claimed.DecidedAt.Equal(p.at.Add(6*time.Second)) {
		t.Fatalf("%+v %v", claimed, err)
	}
	state(fourth, store.ActionRunning, false)
	deploy := uuid.New()
	must(st.SetAssistantActionDeploy(ctx, fourth.ID, deploy))
	// Back to waiting (the passkey check was too old), and pressed again.
	must(st.EndAssistantAction(ctx, fourth.ID, store.AssistantActionEnd{State: store.ActionWaiting}))
	if got := state(fourth, store.ActionWaiting, false); got.DecidedAt != nil {
		t.Fatal("a waiting action has a decision")
	}
	_, err = st.ClaimAssistantAction(ctx, mine, fourth.ID, p.at.Add(7*time.Second))
	must(err)
	// A new card leaves a running one alone.
	fifth := put(p.at.Add(8 * time.Second))
	must(st.EndAssistantAction(ctx, fourth.ID, store.AssistantActionEnd{State: store.ActionFailed, Outcome: "failed", Detail: "exit 1"}))
	if got := state(fourth, store.ActionFailed, false); got.Outcome != "failed" || got.Detail != "exit 1" || got.DeployID == nil || *got.DeployID != deploy {
		t.Fatalf("%+v", got)
	}
	if err := st.EndAssistantAction(ctx, fourth.ID, store.AssistantActionEnd{State: store.ActionDone}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("ended twice: %v", err)
	}
	// Told to the assistant once, of several calls at once, and only when ended.
	for _, c := range []struct {
		user, id uuid.UUID
		want     error
	}{{other, fourth.ID, store.ErrNotFound}, {mine, uuid.New(), store.ErrNotFound}, {mine, fifth.ID, store.ErrConflict}, {mine, second.ID, store.ErrConflict}} {
		if err := st.FollowUpAssistantAction(ctx, c.user, c.id, p.at); !errors.Is(err, c.want) {
			t.Fatalf("followed up: %v, want %v", err, c.want)
		}
	}
	won, lost = 0, 0
	for range 4 {
		wg.Go(func() {
			err := st.FollowUpAssistantAction(ctx, mine, fourth.ID, p.at.Add(9*time.Second))
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				won++
			} else if errors.Is(err, store.ErrConflict) {
				lost++
			}
		})
	}
	wg.Wait()
	if got := state(fourth, store.ActionFailed, false); won != 1 || lost != 3 || got.FollowedUpAt == nil || !got.FollowedUpAt.Equal(p.at.Add(9*time.Second)) {
		t.Fatalf("%d followed it up, %d refused, at %v", won, lost, got.FollowedUpAt)
	}
	if err := st.SetAssistantActionDeploy(ctx, fifth.ID, deploy); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a deploy on a waiting action: %v", err)
	}

	list, err := st.ListAssistantActions(ctx, mine, chat)
	if err != nil || len(list) != 5 || list[0].ID != first.ID || list[4].ID != fifth.ID {
		t.Fatalf("%d listed %v", len(list), err)
	}
	if list, err := st.ListAssistantActions(ctx, other, chat); err != nil || len(list) != 0 {
		t.Fatalf("another person's list %d %v", len(list), err)
	}
	if n, err := st.CountAssistantActions(ctx, mine, p.at.Add(time.Second)); err != nil || n != 4 {
		t.Fatalf("counted %d %v", n, err)
	}

	// Protecting the project takes back what waits.
	_, err = st.SetProjectProtected(ctx, project.ID, true, p.at.Add(9*time.Second))
	must(err)
	if got, err := st.GetAssistantAction(ctx, mine, fifth.ID); err != nil || got.State != store.ActionWithdrawn {
		t.Fatalf("after protecting: %s %v", got.State, err)
	}

	// Gone with the chat.
	must(st.DeleteAssistantChat(ctx, mine, chat))
	if _, err := st.GetAssistantAction(ctx, mine, first.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("after the chat is deleted: %v", err)
	}
}

// TestAssistantActionsMigration runs 0077 up, down, and up again on a test
// database that holds rows of the assistant.
func TestAssistantActionsMigration(t *testing.T) {
	ctx, d, _ := reportStores(t)
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	t.Cleanup(func() {
		if err := Migrate(context.Background(), url); err != nil {
			t.Errorf("restore 0077: %v", err)
		}
	})
	applied := func(want bool) {
		t.Helper()
		var tables, columns, checks int
		if err := d.pool.QueryRow(ctx, `SELECT
(SELECT count(*) FROM information_schema.tables WHERE table_schema = 'app' AND table_name = 'assistant_actions'),
(SELECT count(*) FROM information_schema.columns WHERE table_schema = 'app' AND
    (column_name = 'via' AND table_name LIKE '%confirmations' OR column_name = 'follow_up' AND table_name = 'assistant_messages')),
(SELECT count(*) FROM pg_constraint WHERE conname IN ('audit_log_via_chk', 'image_deploys_via_chk') AND pg_get_constraintdef(oid) LIKE '%assistant%')`).Scan(&tables, &columns, &checks); err != nil {
			t.Fatal(err)
		}
		if want && (tables != 1 || columns != 6 || checks != 2) || !want && tables+columns+checks != 0 {
			t.Fatalf("applied %v: %d tables, %d columns, %d checks", want, tables, columns, checks)
		}
		if want {
			assertTablePrivs(t, d, ctx, "assistant_actions", true, true, false, true, []string{"state", "outcome", "detail", "deploy_id", "decided_at", "followed_up_at"})
		}
	}
	applied(true)
	p := parity{t: t, st: d, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: newTag()}
	user := p.user("migrated").ID
	if err := d.InsertAudit(ctx, store.AuditRow{At: p.at, ActorUserID: &user, Via: audit.ViaAssistant, Action: "assistant_action.confirm", Decision: audit.DecisionAllowed}); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	dropAssistantActions(t, ctx, conn)
	applied(false)
	var via string
	if err := d.pool.QueryRow(ctx, `SELECT via FROM app.audit_log WHERE actor_user_id = $1::uuid`, user.String()).Scan(&via); err != nil || via != "console" {
		t.Fatalf("the row says %q %v", via, err)
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("up again: %v", err)
	}
	applied(true)
}

// TestParityAssistantPlanTables: a cancelled card spends its plan, whichever
// table holds it. The API may not leave a plan behind that still runs.
func TestParityAssistantPlanTables(t *testing.T) {
	runParity(t, func(p parity) {
		owner := p.user("plan-tables")
		org := p.org(owner.ID)
		project := p.project(org, owner.ID, "plantables")
		must := func(err error) {
			p.t.Helper()
			if err != nil {
				p.t.Fatal(err)
			}
		}
		host := p.enroll(org, nil, owner.ID, "plan-tables")
		must(p.st.UpsertDiscovered(p.ctx, host.ID, []store.Discovered{{Name: "x", Kind: "process", Ports: []int{3000}}}, p.at, true, true))
		service := p.service(host.ID, "x")
		spec, specHash, display := catalogSpec(p.t, "pnpm run dev")
		entry, err := p.st.CreateCatalogEntry(p.ctx, project.ID, store.CatalogWrite{Name: "ptweb", Spec: spec, SpecHash: specHash, CommandDisplay: display, Actor: owner.ID, At: p.at})
		must(err)
		chat := uuid.New()
		must(p.st.StartAssistantChat(p.ctx, owner.ID, chat, "Plans", p.at))

		sum, until := bytes.Repeat([]byte{1}, 32), p.at.Add(store.ConfirmationTTL)
		tables := map[string]struct {
			put func(hash []byte, key string) error
			get func(hash []byte) (*time.Time, string, error)
		}{
			store.PlanCatalog: {func(hash []byte, key string) error {
				return p.st.PutConfirmation(p.ctx, hash, store.CatalogConfirmation{UserID: owner.ID, ProjectID: project.ID, EntryID: entry.ID, HostID: host.ID,
					Action: "deploy", SpecHash: specHash, RequestHash: sum, IdempotencyKey: key, CreatedAt: p.at, ExpiresAt: until, Via: audit.ViaAssistant})
			}, func(hash []byte) (*time.Time, string, error) {
				c, err := p.st.GetConfirmation(p.ctx, hash)
				return c.UsedAt, c.Via, err
			}},
			store.PlanCatalogWrite: {func(hash []byte, key string) error {
				return p.st.PutCatalogWriteConfirmation(p.ctx, hash, store.CatalogWriteConfirmation{UserID: owner.ID, ProjectID: project.ID, Action: "create", EntryName: "pt-new",
					Body: json.RawMessage(`{"kind":"service","image":"nginx"}`), RequestHash: sum, IdempotencyKey: key, CreatedAt: p.at, ExpiresAt: until, Via: audit.ViaAssistant})
			}, func(hash []byte) (*time.Time, string, error) {
				c, err := p.st.GetCatalogWriteConfirmation(p.ctx, hash)
				return c.UsedAt, c.Via, err
			}},
			store.PlanService: {func(hash []byte, key string) error {
				return p.st.PutServiceConfirmation(p.ctx, hash, store.ServiceConfirmation{UserID: owner.ID, ProjectID: &project.ID, ServiceID: service.ID, Action: "health_checks",
					RequestHash: sum, CurrentHash: sum, Checks: []store.HealthCheckInput{}, IdempotencyKey: key, CreatedAt: p.at, ExpiresAt: until, Via: audit.ViaAssistant})
			}, func(hash []byte) (*time.Time, string, error) {
				c, err := p.st.GetServiceConfirmation(p.ctx, hash)
				return c.UsedAt, c.Via, err
			}},
			store.PlanEnvSet: {func(hash []byte, key string) error {
				return p.st.PutEnvSetConfirmation(p.ctx, hash, store.EnvSetConfirmation{UserID: owner.ID, ProjectID: project.ID, SetName: "pt-set",
					Body: json.RawMessage(`{"action":"update"}`), RequestHash: sum, IdempotencyKey: key, CreatedAt: p.at, ExpiresAt: until, Via: audit.ViaAssistant})
			}, func(hash []byte) (*time.Time, string, error) {
				c, err := p.st.GetEnvSetConfirmation(p.ctx, hash)
				return c.UsedAt, c.Via, err
			}},
			store.PlanEdge: {func(hash []byte, key string) error {
				return p.st.PutEdgeConfirmation(p.ctx, hash, store.EdgeConfirmation{UserID: owner.ID, Kind: store.EdgePlanRoutes, ProjectID: &project.ID, EntryID: &entry.ID,
					Body: json.RawMessage(`{}`), RequestHash: sum, IdempotencyKey: key, CreatedAt: p.at, ExpiresAt: until, Via: audit.ViaAssistant})
			}, func(hash []byte) (*time.Time, string, error) {
				c, err := p.st.GetEdgeConfirmation(p.ctx, hash)
				return c.UsedAt, c.Via, err
			}},
		}
		if len(tables) != len(spendPlan) {
			p.t.Fatalf("%d plan tables here, %d in spendPlan", len(tables), len(spendPlan))
		}
		for table, plan := range tables {
			_, hash, err := secret.NewToken()
			must(err)
			key := "pt-" + table
			must(plan.put(hash, key))
			if used, via, err := plan.get(hash); err != nil || used != nil || via != audit.ViaAssistant {
				p.t.Fatalf("%s: a new plan %v %q %v", table, used, via, err)
			}
			id := uuid.New()
			must(p.st.PutAssistantAction(p.ctx, store.AssistantAction{ID: id, UserID: owner.ID, ChatID: chat, Kind: "change", Level: "ordinary", ProjectID: project.ID,
				ProjectName: "P", Entry: "ptweb", Changes: json.RawMessage(`[]`), Plan: "will", PlanTable: table, PlanHash: hash, IdempotencyKey: key,
				State: store.ActionWaiting, CreatedAt: p.at, ExpiresAt: until}))
			must(p.st.CancelAssistantAction(p.ctx, owner.ID, id, p.at.Add(time.Second)))
			if used, _, err := plan.get(hash); err != nil || used == nil {
				p.t.Fatalf("%s: a cancelled card's plan is not spent (%v)", table, err)
			}
		}
	})
}
