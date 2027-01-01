package db

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

// Requests and steps of the console's assistant, and who made a request
// (api-v1 v1.157, migration 0094).

const (
	assistantRequestsMigration     = "0094_assistant_requests.sql"
	assistantRequestsMigrationDown = "0094_assistant_requests.down.sql"
)

func TestAssistantRequestsMigrationText(t *testing.T) {
	if !numberedSQL(assistantRequestsMigration) || numberedSQL(assistantRequestsMigrationDown) {
		t.Fatal("0094 numbering")
	}
	body, err := migrations.FS.ReadFile(assistantRequestsMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	// The actions and the five tables of requests.
	if stmts := splitSQL(string(body)); len(stmts) != 6 {
		t.Fatalf("0094 splits into %d statements, want 6", len(stmts))
	}
	down, err := migrations.FS.ReadFile(assistantRequestsMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(down); !strings.Contains(s, "DELETE FROM app.schema_migrations WHERE name = '"+assistantRequestsMigration+"'") ||
		!strings.Contains(s, "\nBEGIN;") || !strings.HasSuffix(strings.TrimSpace(s), "COMMIT;") {
		t.Fatal("down script")
	}
}

// dropAssistantRequests takes 0094 down on conn (already deploybot_owner) and
// forgets it, so that Migrate applies it again after an older migration it
// changed was taken down. A database without 0094 is left as it is.
func dropAssistantRequests(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	var there bool
	if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = 'app' AND table_name = 'assistant_actions' AND column_name = 'request_type')`).Scan(&there); err != nil {
		t.Fatal(err)
	}
	if !there {
		return
	}
	body, err := migrations.FS.ReadFile(assistantRequestsMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0094 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+assistantRequestsMigration+`'`); err != nil {
		t.Fatal(err)
	}
}

// askWorld is a withdrawWorld with a chat of its person.
type askWorld struct {
	withdrawWorld
	chat uuid.UUID
}

func newAskWorld(p parity) askWorld {
	w := askWorld{withdrawWorld: newWithdrawWorld(p), chat: uuid.New()}
	w.must(w.st.StartAssistantChat(w.ctx, w.user, w.chat, "Asks", w.at))
	return w
}

func (w askWorld) action(table, kind string, hash []byte, at time.Time) store.AssistantAction {
	org, db := w.org, w.db.ID
	a := store.AssistantAction{ID: uuid.New(), UserID: w.user, ChatID: w.chat, Kind: kind, Level: "ordinary", OrgID: &org, OrgName: "Org",
		Entry: "main", Changes: json.RawMessage(`[]`), PlanTable: table, PlanHash: hash, IdempotencyKey: uuid.NewString(), RequestType: kind,
		State: store.ActionOpen, CreatedAt: at, ExpiresAt: w.at.Add(time.Hour)}
	if table == store.PlanStep {
		a.ProjectID, a.DatabaseID, a.ExpiresAt = w.project, &db, at.Add(5*time.Minute)
	}
	return a
}

func (w askWorld) wantState(a store.AssistantAction, want string) store.AssistantAction {
	w.t.Helper()
	got, err := w.st.GetAssistantAction(w.ctx, w.user, a.ID)
	w.must(err)
	if got.State != want {
		w.t.Fatalf("%s of %s: state %s, want %s", got.PlanTable, got.Kind, got.State, want)
	}
	return got
}

func (w askWorld) wantOpen(at time.Time, want *store.AssistantAction) {
	w.t.Helper()
	got, err := w.st.OpenAssistantRequest(w.ctx, w.user, w.chat, at)
	if want == nil {
		w.is(err, store.ErrNotFound)
		return
	}
	w.must(err)
	if got.ID != want.ID {
		w.t.Fatalf("the open request is %s of %s", got.Kind, got.ID)
	}
}

func TestParityAssistantRequests(t *testing.T) { runParity(t, assistantRequests) }

// assistantRequests also runs as the API's own role below.
func assistantRequests(p parity) {
	w := newAskWorld(p)
	st, ctx := w.st, w.ctx
	at := func(sec int) time.Time { return w.at.Add(time.Duration(sec) * time.Second) }

	for i, kind := range []string{"setup", "database", "restore", "move", "volume_copy", "removal", "host_approval"} {
		hash := w.open[kind]
		w.wantOpen(at(0), nil)
		a := w.action(store.PlanRequest, kind, hash, at(i))
		w.must(st.PutAssistantAction(ctx, a))
		got := w.wantState(a, store.ActionOpen)
		if got.ProjectID != uuid.Nil || got.OrgID == nil || *got.OrgID != w.org || got.OrgName != "Org" || got.RequestType != kind || got.DatabaseID != nil || !bytes.Equal(got.PlanHash, hash) {
			w.t.Fatalf("%+v", got)
		}
		w.wantOpen(at(i), &a)
		// Not past the request's own end, and not in another chat.
		w.wantOpen(at(0).Add(48*time.Hour), nil)
		_, err := st.OpenAssistantRequest(ctx, w.user, uuid.New(), at(i))
		w.is(err, store.ErrNotFound)
		// It cannot be confirmed, and no other card comes beside it.
		_, err = st.ClaimAssistantAction(ctx, w.user, a.ID, at(i))
		w.is(err, store.ErrConflict)
		w.is(st.PutAssistantAction(ctx, w.action(store.PlanRequest, "unlock", w.open["unlock"], at(i))), store.ErrConflict)
		w.is(st.PutAssistantAction(ctx, w.action(store.PlanStep, "backup", bytes.Repeat([]byte{9}, 32), at(i))), store.ErrConflict)
		// Taking it back may stand beside it.
		back := w.action(store.PlanStep, "take_back", hash, at(i))
		w.must(st.PutAssistantAction(ctx, back))
		w.must(st.CancelAssistantAction(ctx, w.user, back.ID, at(i)))
		w.wantState(back, store.ActionCancelled)
		w.wantOpen(at(i), &a)
		if i%2 == 0 {
			_, err = st.WithdrawRequest(ctx, hash, w.user, at(i))
			w.must(err)
			w.wantOpen(at(i), nil)
			w.must(st.SettleAssistantRequest(ctx, a.ID, store.AssistantActionEnd{State: store.ActionDone, Outcome: "approved", Detail: "d"}, at(i)))
			if got := w.wantState(a, store.ActionDone); got.Outcome != "approved" || got.Detail != "d" || got.DecidedAt == nil || !got.DecidedAt.Equal(at(i)) {
				w.t.Fatalf("%+v", got)
			}
			w.is(st.SettleAssistantRequest(ctx, a.ID, store.AssistantActionEnd{State: store.ActionDone}, at(i)), store.ErrNotFound)
			w.is(st.CancelAssistantAction(ctx, w.user, a.ID, at(i)), store.ErrConflict)
			w.must(st.FollowUpAssistantAction(ctx, w.user, a.ID, at(i)))
		} else {
			w.must(w.decline(kind, hash, at(i)))
			w.must(st.CancelAssistantAction(ctx, w.user, a.ID, at(i)))
			w.wantState(a, store.ActionCancelled)
		}
	}

	// A step is confirmed once, waits for nothing else, and a new card ends it.
	first := w.action(store.PlanStep, "backup", bytes.Repeat([]byte{1}, 32), at(20))
	w.must(st.PutAssistantAction(ctx, first))
	w.is(st.SettleAssistantRequest(ctx, first.ID, store.AssistantActionEnd{State: store.ActionDone}, at(20)), store.ErrNotFound)
	second := w.action(store.PlanStep, "backup", bytes.Repeat([]byte{2}, 32), at(21))
	w.must(st.PutAssistantAction(ctx, second))
	w.wantState(first, store.ActionWithdrawn)
	_, err := st.ClaimAssistantAction(ctx, w.user, second.ID, second.ExpiresAt)
	w.is(err, store.ErrConflict)
	got, err := st.ClaimAssistantAction(ctx, w.user, second.ID, at(22))
	w.must(err)
	if got.State != store.ActionRunning || got.DatabaseID == nil || *got.DatabaseID != w.db.ID || got.ProjectID != w.project {
		w.t.Fatalf("%+v", got)
	}
	_, err = st.ClaimAssistantAction(ctx, w.user, second.ID, at(22))
	w.is(err, store.ErrConflict)
	w.must(st.EndAssistantAction(ctx, second.ID, store.AssistantActionEnd{State: store.ActionDone, Outcome: "queued"}))

	// Protection leaves the new forms as they are.
	third := w.action(store.PlanStep, "backup", bytes.Repeat([]byte{3}, 32), at(23))
	w.must(st.PutAssistantAction(ctx, third))
	_, err = st.SetProjectProtected(ctx, w.project, false, at(23))
	w.must(err)
	_, err = st.SetProjectProtected(ctx, w.project, true, at(24))
	w.must(err)
	w.wantState(third, store.ActionOpen)
}

// Who made a request is kept, in both stores.
func TestParityRequestVia(t *testing.T) {
	runParity(t, func(p parity) {
		w := newBackupWorld(p)
		hash := func() []byte { _, h, err := secret.NewToken(); w.must(err); return h }
		meta := func(via string) store.RequestMeta {
			return store.RequestMeta{UserID: w.user, ProjectID: w.project, CreatedAt: w.at, ExpiresAt: w.at.Add(time.Hour), Via: via}
		}
		second := p.enroll(w.org, nil, w.user, "via2").ID
		for _, via := range []string{audit.ViaMCP, audit.ViaAssistant, audit.ViaConsole, ""} {
			h, got := hash(), map[string]string{}
			setup := setupRow(w.user, w.org, "via"+p.tag, nil, w.at)
			setup.Via = via
			w.must(w.st.CreateSetupRequest(w.ctx, h, setup))
			s, err := w.st.GetSetupRequest(w.ctx, h)
			w.must(err)
			got["setup"] = s.Via
			h = hash()
			w.must(w.st.CreateDatabaseRequest(w.ctx, h, store.DatabaseRequest{RequestMeta: meta(via), Kind: store.DatabaseRequestSetup, Name: "via", Settings: w.database("via", w.at).DatabaseSettings}))
			d, err := w.st.GetDatabaseRequest(w.ctx, h)
			w.must(err)
			got["database"] = d.Via
			h = hash()
			w.must(w.st.CreateVolumeCopyRequest(w.ctx, h, store.VolumeCopyRequest{RequestMeta: meta(via),
				VolumeCopyAsk: store.VolumeCopyAsk{Entry: "web", Volume: "data", ToVolume: "data", FromHostID: w.host, ToHostID: second, Mode: store.VolumeCopyFinal}}))
			v, err := w.st.GetVolumeCopyRequest(w.ctx, h)
			w.must(err)
			got["volume_copy"] = v.Via
			h = hash()
			removal := removalRow(w.user, w.org, w.at, uuid.New())
			removal.Via = via
			w.must(w.st.CreateRemovalRequest(w.ctx, h, removal))
			r, err := w.st.GetRemovalRequest(w.ctx, h)
			w.must(err)
			got["removal"] = r.Via
			h = hash()
			machine, _ := p.openEnroll("192.0.2.94", "via", w.at)
			approval := approvalRow(w.user, w.org, nil, w.at, machine)
			approval.Via = via
			_, err = w.st.CreateHostApproval(w.ctx, h, approval)
			w.must(err)
			a, err := w.st.GetHostApproval(w.ctx, h)
			w.must(err)
			got["host_approval"] = a.Via
			w.must(w.st.DeclineHostApproval(w.ctx, h, w.user, w.at)) // one open per person
			for kind, stored := range got {
				if stored != via {
					w.t.Errorf("%s: via %q, want %q", kind, stored, via)
				}
			}
		}
	})
}

// TestAssistantRequestsMigration runs 0094 up, down, and up again on a test
// database that holds both new forms, and lets the statements of the version
// before act on them.
func TestAssistantRequestsMigration(t *testing.T) {
	ctx, d, _ := reportStores(t)
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	lockMigrations(t)
	t.Cleanup(func() {
		if err := Migrate(context.Background(), url); err != nil {
			t.Errorf("restore 0094: %v", err)
		}
	})
	applied := func(want bool) {
		t.Helper()
		var via, columns, checks int
		if err := d.pool.QueryRow(ctx, `SELECT
(SELECT count(*) FROM information_schema.columns WHERE table_schema = 'app' AND column_name = 'via' AND table_name = ANY ($1)),
(SELECT count(*) FROM information_schema.columns WHERE table_schema = 'app' AND table_name = 'assistant_actions' AND column_name IN ('org_id', 'org_name', 'request_type', 'database_id')),
(SELECT count(*) FROM pg_constraint WHERE conname IN ('assistant_actions_state_chk', 'assistant_actions_plan_table_chk') AND (pg_get_constraintdef(oid) LIKE '%''open''%' OR pg_get_constraintdef(oid) LIKE '%''step''%'))`,
			[]string{"setup_requests", "database_requests", "volume_copy_requests", "removal_requests", "host_approval_requests"}).Scan(&via, &columns, &checks); err != nil {
			t.Fatal(err)
		}
		if want && (via != 5 || columns != 4 || checks != 2) || !want && via+columns+checks != 0 {
			t.Fatalf("applied %v: %d via, %d columns, %d checks", want, via, columns, checks)
		}
	}
	applied(true)
	p := parity{t: t, st: d, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: newTag()}
	w := newAskWorld(p)
	request := w.action(store.PlanRequest, "removal", w.open["removal"], w.at)
	w.must(d.PutAssistantAction(ctx, request))
	step := w.action(store.PlanStep, "take_back", w.open["removal"], w.at.Add(time.Second))
	w.must(d.PutAssistantAction(ctx, step))

	for name, set := range map[string]string{
		"a waiting request":       `state = 'waiting'`,
		"an unknown state":        `state = 'expired'`,
		"a request without type":  `request_type = ''`,
		"a plan that is open":     `plan_table = 'catalog'`,
		"a table that is not one": `plan_table = 'plan'`,
	} {
		if _, err := d.pool.Exec(ctx, `UPDATE app.assistant_actions SET `+set+` WHERE id = $1::uuid`, request.ID.String()); !checkViolation(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := d.pool.Exec(ctx, `UPDATE app.setup_requests SET via = 'x' WHERE id_hash = $1`, w.open["setup"]); !checkViolation(err) {
		t.Errorf("an unknown via: %v", err)
	}

	// The version before reads, takes back what waits, cancels and prepares
	// (v0.2.78, api/internal/db/assistant_actions.go).
	old := func(what string, want int64, sql string, args ...any) {
		t.Helper()
		tag, err := d.pool.Exec(ctx, sql, args...)
		if err != nil || tag.RowsAffected() != want {
			t.Errorf("the version before, %s: %d rows %v", what, tag.RowsAffected(), err)
		}
	}
	old("reading", 2, `SELECT id::text, user_id::text, chat_id::text, kind, level, project_id::text, project_name, host_id::text, host_name, entry,
       changes::text, plan, plan_table, plan_hash, idempotency_key, state, outcome, detail, deploy_id::text, created_at, expires_at, decided_at, followed_up_at
FROM app.assistant_actions WHERE user_id = $1::uuid AND chat_id = $2::uuid ORDER BY created_at, id`, w.user.String(), w.chat.String())
	old("a claim", 0, `UPDATE app.assistant_actions SET state = 'running', decided_at = $3
WHERE user_id = $1::uuid AND id = $2::uuid AND state = 'waiting' AND expires_at > $3`, w.user.String(), step.ID.String(), w.at)
	old("ending what waits", 0, `UPDATE app.assistant_actions SET state = $1, decided_at = $2
WHERE state = 'waiting' AND user_id = $3::uuid AND chat_id = $4::uuid`, "withdrawn", w.at, w.user.String(), w.chat.String())
	old("preparing", 1, `INSERT INTO app.assistant_actions (id, user_id, chat_id, kind, level, project_id, project_name, host_id, host_name, entry,
    changes, plan, plan_table, plan_hash, idempotency_key, state, created_at, expires_at)
VALUES ($1::uuid, $2::uuid, $3::uuid, 'stop', 'interrupts', $4::uuid, 'P', NULL, '', 'web', '[]', 'will', 'catalog', $5, 'k', 'waiting', $6, $7)`,
		uuid.NewString(), w.user.String(), w.chat.String(), w.project.String(), askKey(), w.at, w.at.Add(time.Minute))
	old("making a request", 1, `INSERT INTO app.removal_requests (id_hash, user_id, org_id, items, reason, state, created_at, expires_at)
VALUES ($1, $2::uuid, $3::uuid, '[]', '', 'pending', $4, $5)`, askKey(), w.user.String(), w.org.String(), w.at, w.at.Add(time.Minute))
	if list, err := d.ListAssistantActions(ctx, w.user, w.chat); err != nil || len(list) != 3 {
		t.Fatalf("%d actions %v", len(list), err)
	}

	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	dropAssistantRequests(t, ctx, conn)
	applied(false)
	var left int
	var state string
	if err := conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM app.assistant_actions WHERE user_id = $1::uuid), (SELECT state FROM app.removal_requests WHERE id_hash = $2)`,
		w.user.String(), w.open["removal"]).Scan(&left, &state); err != nil || left != 1 || state != store.RequestPending {
		t.Fatalf("after down: %d actions, the request is %s, %v", left, state, err)
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("up again: %v", err)
	}
	applied(true)
	if got, err := d.GetRemovalRequest(ctx, w.open["removal"]); err != nil || got.Via != "" {
		t.Fatalf("a request from before: %q %v", got.Via, err)
	}
	if _, err := d.GetAssistantAction(ctx, w.user, request.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the request's card after down: %v", err)
	}
}

// The API's own role may do all of it: no grant is missing.
func TestAssistantRequestsAsAPIRole(t *testing.T) {
	ctx, _, api := reportStores(t)
	assistantRequests(parity{t: t, st: api, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: newTag()})
}

// askKey is a key that no earlier run on the same database has used.
func askKey() []byte {
	key := sha256.Sum256([]byte(uuid.NewString()))
	return key[:]
}
