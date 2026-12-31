package db

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

// Copy requests (api-v1 v1.90, migration 0054).

const copyMigration = "0054_env_copy_requests.sql"

// copyUpdateCols are the columns deploybot_api may update.
var copyUpdateCols = []string{"done_at", "expires_at", "keys", "state"}

func TestCopyRequestsMigrationText(t *testing.T) {
	if !numberedSQL(copyMigration) || numberedSQL("0054_env_copy_requests.down.sql") {
		t.Fatal("0054 numbering")
	}
	body, err := migrations.FS.ReadFile(copyMigration)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	for _, want := range []string{
		"CREATE TABLE app.env_copy_requests",
		"CHECK (from_project_id <> to_project_id)",
		"CHECK (state IN ('pending', 'approved', 'declined'))",
		"GRANT SELECT, INSERT, DELETE ON TABLE app.env_copy_requests TO deploybot_api",
		"GRANT UPDATE (keys, state, done_at, expires_at) ON TABLE app.env_copy_requests TO deploybot_api",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("0054 missing %s", want)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	// The table, four indexes, the revoke and two grants.
	if stmts := splitSQL(text); len(stmts) != 8 {
		t.Fatalf("0054 splits into %d statements, want 8", len(stmts))
	}
	down, err := migrations.FS.ReadFile("0054_env_copy_requests.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	downText := string(down)
	if !strings.Contains(downText, "DELETE FROM app.schema_migrations WHERE name = '"+copyMigration+"'") ||
		!strings.Contains(downText, "DROP TABLE IF EXISTS app.env_copy_requests;") ||
		!strings.Contains(downText, "\nBEGIN;") || !strings.HasSuffix(strings.TrimSpace(downText), "COMMIT;") {
		t.Fatal("down script")
	}
}

// openCopyTestDB is a migrated connection to the test database.
func openCopyTestDB(t *testing.T, ctx context.Context) (*DB, string) {
	t.Helper()
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip()
	}
	d, err := Open(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	t.Cleanup(d.Close)
	if !onTestDatabase(ctx, d) {
		t.Fatal("refusing a database that is not deploybot_test or deploybot_test_*")
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return d, url
}

func copyTable(d *DB, ctx context.Context) (applied bool, err error) {
	var table *string
	err = d.pool.QueryRow(ctx, `SELECT to_regclass('app.env_copy_requests')::text`).Scan(&table)
	return table != nil, err
}

// TestCopyRequestsMigration runs 0054 up, down, and up again on a test database.
func TestCopyRequestsMigration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, url := openCopyTestDB(t, ctx)
	forget := func() {
		if _, err := d.pool.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name IN ('`+withdrawMigration+`', '`+copyMigration+`')`); err != nil {
			t.Error(err)
		}
		if err := Migrate(ctx, url); err != nil {
			t.Errorf("restore migrate: %v", err)
		}
	}
	t.Cleanup(func() {
		// Put 0054 back when a failed run left it rolled back.
		ctx, cancel = context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if applied, err := copyTable(d, ctx); err == nil && !applied {
			forget()
		}
	})
	assertUp := func() {
		t.Helper()
		if applied, err := copyTable(d, ctx); err != nil || !applied {
			t.Fatalf("0054 not applied %v", err)
		}
		assertTablePrivs(t, d, ctx, "env_copy_requests", true, true, false, true, copyUpdateCols)
	}
	assertUp()
	// No column could hold a value or the id itself.
	var cols string
	if err := d.pool.QueryRow(ctx, `
SELECT string_agg(column_name, ',' ORDER BY column_name) FROM information_schema.columns
WHERE table_schema = 'app' AND table_name = 'env_copy_requests'`).Scan(&cols); err != nil ||
		cols != "created_at,done_at,expires_at,from_project_id,from_set,id_hash,keys,reason,state,to_project_id,to_set,user_id" {
		t.Fatalf("columns %s %v", cols, err)
	}

	// The CHECKs refuse a stored expired state, a pending row with done_at,
	// and one project on both sides.
	at := time.Now().UTC().Truncate(time.Second)
	w := newCopyWorld(t, d, ctx, at)
	hash := w.create(w.src, "src", w.dst, "dst", at, "ID")
	for name, sql := range map[string]string{
		"stored expired":  `UPDATE app.env_copy_requests SET state = 'expired' WHERE id_hash = $1`,
		"pending done_at": `UPDATE app.env_copy_requests SET done_at = now() WHERE id_hash = $1`,
		"same project":    `UPDATE app.env_copy_requests SET from_project_id = to_project_id, from_set = to_set WHERE id_hash = $1`,
	} {
		if _, err := d.pool.Exec(ctx, sql, hash); !checkViolation(err) {
			t.Fatalf("%s %v", name, err)
		}
	}

	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	down, err := migrations.FS.ReadFile("0054_env_copy_requests.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range splitSQL(string(down)) {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("down: %v", err)
		}
	}
	if applied, err := copyTable(d, ctx); err != nil || applied {
		t.Fatalf("0054 still there %v", err)
	}
	// Values stay in their sets.
	if set, err := d.GetEnvSet(ctx, w.src, "src"); err != nil || len(set.Keys) == 0 {
		t.Fatalf("set after down %v", err)
	}
	forget()
	assertUp()
}

// copyWorld is two projects of one organization, each with a set whose
// values are sealed for their place: src/src has ID and KEY (secret), HOST
// (plain) and PH (placeholder); dst/dst has HAS (secret) and PHS (a secret
// placeholder).
type copyWorld struct {
	t        *testing.T
	st       store.Store
	ctx      context.Context
	box      *seal.Box
	org      uuid.UUID
	user     uuid.UUID
	src, dst uuid.UUID
}

func newCopyWorld(t *testing.T, st store.Store, ctx context.Context, at time.Time) *copyWorld {
	t.Helper()
	p := parity{t: t, st: st, ctx: ctx, at: at, tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]}
	box, err := seal.New(bytes.Repeat([]byte{8}, 32))
	if err != nil {
		t.Fatal(err)
	}
	owner := p.user("cpo")
	org := p.org(owner.ID)
	w := &copyWorld{t: t, st: st, ctx: ctx, box: box, org: org, user: owner.ID,
		src: p.project(org, owner.ID, "cpsrc").ID, dst: p.project(org, owner.ID, "cpdst").ID}
	for _, s := range []struct {
		project uuid.UUID
		set     string
	}{{w.src, "src"}, {w.dst, "dst"}} {
		if _, err := st.PutEnvSet(ctx, s.project, s.set, nil, owner.ID, at, false); err != nil {
			t.Fatal(err)
		}
	}
	w.put(w.src, "src", "ID", "id-value", true, at)
	w.put(w.src, "src", "KEY", "key-value", true, at)
	w.put(w.src, "src", "HOST", "host-value", false, at)
	w.put(w.src, "src", "PH", "x", true, at)
	w.put(w.dst, "dst", "HAS", "kept-value", true, at)
	w.put(w.dst, "dst", "PHS", "x", true, at)
	markNeedsValue(t, st, w.src, "src", "PH")
	markNeedsValue(t, st, w.dst, "dst", "PHS")
	return w
}

func (w *copyWorld) put(project uuid.UUID, set, key, value string, isSecret bool, at time.Time) {
	w.t.Helper()
	put := store.EnvKeyPut{Key: key, Secret: &isSecret, Plain: value}
	var err error
	if put.Nonce, put.Ciphertext, err = w.box.Seal(seal.EnvAAD(project.String(), set, key), []byte(value)); err != nil {
		w.t.Fatal(err)
	}
	put.KeyVersion = seal.KeyVersion
	if _, _, err := w.st.PutEnvKey(w.ctx, project, set, put, w.user, at); err != nil {
		w.t.Fatal(err)
	}
}

func copyRow(user, src uuid.UUID, srcSet string, dst uuid.UUID, dstSet string, at time.Time, keys ...string) store.CopyRequest {
	in := store.CopyRequest{
		RequestMeta:   store.RequestMeta{UserID: user, ProjectID: dst, Reason: "why", CreatedAt: at, ExpiresAt: at.Add(store.CopyRequestTTL)},
		Set:           dstSet,
		FromProjectID: src,
		FromSet:       srcSet,
	}
	for _, k := range keys {
		from, to, named := strings.Cut(k, ">")
		if !named {
			to = from
		}
		in.Keys = append(in.Keys, store.CopyKey{From: from, To: to, State: store.CopyProposed})
	}
	return in
}

func (w *copyWorld) create(src uuid.UUID, srcSet string, dst uuid.UUID, dstSet string, at time.Time, keys ...string) []byte {
	w.t.Helper()
	_, hash, _ := secret.NewToken()
	if err := w.st.CreateCopyRequest(w.ctx, hash, copyRow(w.user, src, srcSet, dst, dstSet, at, keys...)); err != nil {
		w.t.Fatalf("create: %v", err)
	}
	return hash
}

// sealer opens for the source and seals for the target, as the API does.
func (w *copyWorld) sealer(src uuid.UUID, srcSet string, dst uuid.UUID, dstSet string) store.EnvCopySealer {
	return func(c store.CopyCheck) (store.EnvSecret, error) {
		plain := []byte(c.Source.Plain)
		if c.Source.IsSecret {
			var err error
			if plain, err = w.box.Open(seal.EnvAAD(src.String(), srcSet, c.From), c.Source.Nonce, c.Source.Ciphertext); err != nil {
				return store.EnvSecret{}, err
			}
		}
		if !c.Secret {
			return store.EnvSecret{Plain: string(plain)}, nil
		}
		nonce, ciphertext, err := w.box.Seal(seal.EnvAAD(dst.String(), dstSet, c.To), plain)
		return store.EnvSecret{Nonce: nonce, Ciphertext: ciphertext, KeyVersion: seal.KeyVersion}, err
	}
}

func (w *copyWorld) approve(hash []byte, at time.Time, to ...string) (store.CopyRequest, error) {
	return w.st.ApproveCopyRequest(w.ctx, hash, w.user, at, to, w.sealer(w.src, "src", w.dst, "dst"))
}

// value describes a stored key: "absent", "placeholder", "plain:x" or "secret:x".
func (w *copyWorld) value(project uuid.UUID, set, key string) string {
	w.t.Helper()
	mats, err := w.st.ListEnvMaterial(w.ctx, project, set)
	if err != nil {
		w.t.Fatal(err)
	}
	for _, m := range mats {
		switch {
		case m.Key != key:
		case m.NeedsValue:
			return "placeholder"
		case !m.IsSecret:
			return "plain:" + m.Plain
		default:
			plain, err := w.box.Open(seal.EnvAAD(project.String(), set, key), m.Nonce, m.Ciphertext)
			if err != nil {
				w.t.Fatalf("open %s: %v", key, err)
			}
			return "secret:" + string(plain)
		}
	}
	return "absent"
}

// TestParityCopyRequests: create, replace, limit, approve, decline, expiry,
// prune, deletes and the open list, in both stores.
func TestParityCopyRequests(t *testing.T) {
	runParity(t, func(p parity) {
		t := p.t
		w := newCopyWorld(t, p.st, p.ctx, p.at)
		other := p.user("cpx")
		get := func(h []byte) store.CopyRequest {
			t.Helper()
			r, err := p.st.GetCopyRequest(p.ctx, h)
			if err != nil {
				t.Fatal(err)
			}
			return r
		}
		tryCreate := func(in store.CopyRequest) error {
			_, hash, _ := secret.NewToken()
			return p.st.CreateCopyRequest(p.ctx, hash, in)
		}

		// Create rules.
		for name, in := range map[string]store.CopyRequest{
			"no source set":  copyRow(w.user, w.src, "nope", w.dst, "dst", p.at, "ID"),
			"no target set":  copyRow(w.user, w.src, "src", w.dst, "nope", p.at, "ID"),
			"no project":     copyRow(w.user, uuid.New(), "src", w.dst, "dst", p.at, "ID"),
			"swapped places": copyRow(w.user, w.dst, "src", w.src, "dst", p.at, "ID"),
		} {
			if err := tryCreate(in); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("%s %v", name, err)
			}
		}
		org2, err := p.st.CreateOrg(p.ctx, w.user, "Second", "second-"+p.tag, "", p.at)
		if err != nil {
			t.Fatal(err)
		}
		far := p.project(org2.ID, w.user, "cpfar")
		if _, err := p.st.PutEnvSet(p.ctx, far.ID, "dst", nil, w.user, p.at, false); err != nil {
			t.Fatal(err)
		}
		if err := tryCreate(copyRow(w.user, w.src, "src", far.ID, "dst", p.at, "ID")); !errors.Is(err, store.ErrCopyOrgs) {
			t.Fatalf("two organizations %v", err)
		}

		// One open request per user and pair of sets; the reverse is another.
		first := w.create(w.src, "src", w.dst, "dst", p.at, "ID")
		h := w.create(w.src, "src", w.dst, "dst", p.at, "ID>PHS", "KEY", "HOST", "KEY>HOST2")
		back := w.create(w.dst, "dst", w.src, "src", p.at, "HAS")
		if get(first).StateAt(p.at) != store.RequestExpired || get(h).StateAt(p.at) != store.RequestPending || get(back).StateAt(p.at) != store.RequestPending {
			t.Fatal("replace")
		}
		r := get(h)
		if r.UserID != w.user || r.ProjectID != w.dst || r.Set != "dst" || r.FromProjectID != w.src || r.FromSet != "src" || r.Reason != "why" ||
			len(r.Keys) != 4 || r.Keys[0] != (store.CopyKey{From: "ID", To: "PHS", State: store.CopyProposed}) || r.DoneAt != nil || !r.ExpiresAt.Equal(p.at.Add(24*time.Hour)) {
			t.Fatalf("get %#v", r)
		}
		if _, err := p.st.GetCopyRequest(p.ctx, secret.Hash("unknown")); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("unknown %v", err)
		}

		// The open list names the target project and the source.
		list, err := p.st.ListOpenRequests(p.ctx, w.user, p.at, 60)
		if err != nil {
			t.Fatal(err)
		}
		var subjects []string
		for _, o := range list {
			if o.Type == store.RequestTypeCopy {
				subjects = append(subjects, o.ProjectID.String()+" "+o.Subject)
			}
		}
		if len(subjects) != 2 || !strings.Contains(strings.Join(subjects, ";"), w.dst.String()+" cpsrc.src") {
			t.Fatalf("open list %v", subjects)
		}

		// Refused approvals write nothing and leave it pending.
		sealer := w.sealer(w.src, "src", w.dst, "dst")
		if _, err := p.st.ApproveCopyRequest(p.ctx, h, other.ID, p.at, []string{"KEY"}, sealer); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("other user %v", err)
		}
		if _, err := w.approve(h, p.at.Add(store.CopyRequestTTL), "KEY"); !errors.Is(err, store.ErrRequestExpired) {
			t.Fatalf("expired %v", err)
		}
		if _, err := w.approve(h, p.at, "KEY", "NOPE"); !errors.Is(err, store.ErrInvalid) {
			t.Fatalf("unknown name %v", err)
		}
		boom := errors.New("boom")
		calls := 0
		if _, err := p.st.ApproveCopyRequest(p.ctx, h, w.user, p.at, []string{"PHS", "KEY"}, func(c store.CopyCheck) (store.EnvSecret, error) {
			if calls++; calls == 2 {
				return store.EnvSecret{}, boom
			}
			return sealer(c)
		}); !errors.Is(err, boom) {
			t.Fatalf("sealer error %v", err)
		}
		if w.value(w.dst, "dst", "PHS") != "placeholder" || w.value(w.dst, "dst", "KEY") != "absent" {
			t.Fatal("a failed approval wrote a value")
		}

		// A target key that got a value meanwhile, and a source that lost its.
		taken := w.create(w.src, "src", w.dst, "dst", p.at, "ID>HAS", "PH", "KEY")
		var blocked *store.CopyBlockedError
		if _, err := w.approve(taken, p.at, "HAS", "PH", "KEY"); !errors.As(err, &blocked) || len(blocked.Blocked) != 2 || !errors.Is(err, store.ErrConflict) {
			t.Fatalf("blocked %v", err)
		}
		if w.value(w.dst, "dst", "HAS") != "secret:kept-value" || w.value(w.dst, "dst", "KEY") != "absent" || get(taken).State != store.RequestPending {
			t.Fatal("blocked approval changed something")
		}

		// Approve: the ticked keys are copied, the rest skipped.
		h = w.create(w.src, "src", w.dst, "dst", p.at, "ID>PHS", "KEY", "HOST", "KEY>HOST2")
		done, err := w.approve(h, p.at.Add(time.Minute), "PHS", "KEY", "HOST")
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range []store.CopyRequest{done, get(h)} {
			if r.State != store.RequestApproved || r.DoneAt == nil || !r.DoneAt.Equal(p.at.Add(time.Minute)) ||
				fmt.Sprint(r.Keys) != "[{ID PHS copied} {KEY KEY copied} {HOST HOST copied} {KEY HOST2 skipped}]" {
				t.Fatalf("approved %#v", r)
			}
		}
		for key, want := range map[string]string{"PHS": "secret:id-value", "KEY": "secret:key-value", "HOST": "plain:host-value", "HOST2": "absent", "HAS": "secret:kept-value"} {
			if got := w.value(w.dst, "dst", key); got != want {
				t.Fatalf("%s is %s", key, got)
			}
		}
		if w.value(w.src, "src", "ID") != "secret:id-value" || w.value(w.src, "src", "KEY") != "secret:key-value" {
			t.Fatal("source changed")
		}
		set, err := p.st.GetEnvSet(p.ctx, w.dst, "dst")
		if err != nil || !set.UpdatedAt.Equal(p.at.Add(time.Minute)) {
			t.Fatalf("target set %v %v", set.UpdatedAt, err)
		}
		for _, k := range set.Keys {
			if k.Generated || k.RevealPending || k.NeedsValue {
				t.Fatalf("flags %+v", k)
			}
		}
		if _, err := w.approve(h, p.at, "HOST2"); !errors.Is(err, store.ErrRequestUsed) {
			t.Fatalf("second approve %v", err)
		}
		if err := p.st.DeclineCopyRequest(p.ctx, h, w.user, p.at); !errors.Is(err, store.ErrRequestUsed) {
			t.Fatalf("decline approved %v", err)
		}

		// Decline: only the owner, only while pending and unexpired.
		if err := p.st.DeclineCopyRequest(p.ctx, back, other.ID, p.at); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("other decline %v", err)
		}
		if err := p.st.DeclineCopyRequest(p.ctx, back, w.user, p.at.Add(store.CopyRequestTTL)); !errors.Is(err, store.ErrRequestExpired) {
			t.Fatalf("expired decline %v", err)
		}
		if err := p.st.DeclineCopyRequest(p.ctx, back, w.user, p.at); err != nil {
			t.Fatal(err)
		}
		if r := get(back); r.State != store.RequestDeclined || r.DoneAt == nil {
			t.Fatalf("declined %#v", r)
		}

		// The open limit counts pending requests; a replacement still fits.
		setName := func(i int) string { return fmt.Sprintf("lim%d", i) }
		var last []byte
		for i := range store.MaxOpenRequests + 1 {
			if _, err := p.st.PutEnvSet(p.ctx, w.dst, setName(i), nil, w.user, p.at, false); err != nil {
				t.Fatal(err)
			}
			if i < store.MaxOpenRequests {
				last = w.create(w.src, "src", w.dst, setName(i), p.at, "ID")
			}
		}
		if err := tryCreate(copyRow(w.user, w.src, "src", w.dst, setName(store.MaxOpenRequests), p.at, "ID")); !errors.Is(err, store.ErrTooManyCopyRequests) {
			t.Fatalf("over the limit %v", err)
		}
		last2 := w.create(w.src, "src", w.dst, setName(store.MaxOpenRequests-1), p.at, "ID")
		if get(last).StateAt(p.at) != store.RequestExpired {
			t.Fatal("not replaced at the limit")
		}

		// Deleting either set removes its requests.
		if err := p.st.DeleteEnvSet(p.ctx, w.dst, setName(store.MaxOpenRequests-1)); err != nil {
			t.Fatal(err)
		}
		if _, err := p.st.GetCopyRequest(p.ctx, last2); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("after target delete %v", err)
		}
		if err := p.st.DeleteEnvSet(p.ctx, w.src, "src"); err != nil {
			t.Fatal(err)
		}
		if _, err := p.st.GetCopyRequest(p.ctx, h); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("after source delete %v", err)
		}

		// Rows RequestKeep past expiry go with the next create.
		later := p.at.Add(store.CopyRequestTTL + store.RequestKeep + time.Hour)
		w.create(w.dst, "dst", w.src, w.keepSet(), later, "HAS")
		if _, err := p.st.GetCopyRequest(p.ctx, back); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("not pruned %v", err)
		}
	})
}

// keepSet makes a set in the source project and returns its name.
func (w *copyWorld) keepSet() string {
	w.t.Helper()
	if _, err := w.st.PutEnvSet(w.ctx, w.src, "keep", nil, w.user, time.Now(), false); err != nil {
		w.t.Fatal(err)
	}
	return "keep"
}

// TestParityCopyRequestProjects: a deleted project on either side, and a
// project moved to another organization between asking and approving.
func TestParityCopyRequestProjects(t *testing.T) {
	runParity(t, func(p parity) {
		t := p.t
		for _, side := range []string{"source", "target"} {
			w := newCopyWorld(t, p.st, p.ctx, p.at)
			h := w.create(w.src, "src", w.dst, "dst", p.at, "ID")
			project := map[string]uuid.UUID{"source": w.src, "target": w.dst}[side]
			if err := p.st.DeleteProject(p.ctx, project, p.at); err != nil {
				t.Fatal(err)
			}
			if _, err := p.st.GetCopyRequest(p.ctx, h); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("read, deleted %s: %v", side, err)
			}
			if _, err := w.approve(h, p.at, "ID"); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("approve, deleted %s: %v", side, err)
			}
			if err := p.st.DeclineCopyRequest(p.ctx, h, w.user, p.at); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("decline, deleted %s: %v", side, err)
			}
			_, hash, _ := secret.NewToken()
			if err := p.st.CreateCopyRequest(p.ctx, hash, copyRow(w.user, w.src, "src", w.dst, "dst", p.at, "ID")); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("create, deleted %s: %v", side, err)
			}
			if list, err := p.st.ListOpenRequests(p.ctx, w.user, p.at, 60); err != nil || len(list) != 0 {
				t.Fatalf("open list, deleted %s: %v %v", side, list, err)
			}
		}
		w := newCopyWorld(t, p.st, p.ctx, p.at)
		h := w.create(w.src, "src", w.dst, "dst", p.at, "ID")
		org, err := p.st.CreateOrg(p.ctx, w.user, "Moved", "moved-"+p.tag, "", p.at)
		if err != nil {
			t.Fatal(err)
		}
		switch s := p.st.(type) {
		case *memstore.Mem:
			s.SetProjectOrg(w.dst, org.ID)
		case *DB:
			if _, err := s.pool.Exec(p.ctx, `UPDATE app.projects SET org_id = $2::uuid WHERE id = $1::uuid`, w.dst.String(), org.ID.String()); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := w.approve(h, p.at, "ID"); !errors.Is(err, store.ErrCopyOrgs) {
			t.Fatalf("moved %v", err)
		}
		if w.value(w.dst, "dst", "ID") != "absent" {
			t.Fatal("moved project got the value")
		}
	})
}

// TestParityCopyRequestRaces: approvals in opposite directions at once do
// not deadlock, approve and decline of one request have one winner, and an
// approval against a set delete ends without a deadlock.
func TestParityCopyRequestRaces(t *testing.T) {
	runParity(t, func(p parity) {
		t := p.t
		w := newCopyWorld(t, p.st, p.ctx, p.at)
		there, back := w.sealer(w.src, "src", w.dst, "dst"), w.sealer(w.dst, "dst", w.src, "src")
		both := func(a, b func() error) (error, error) {
			var ea, eb error
			var wg sync.WaitGroup
			wg.Add(2)
			go func() { defer wg.Done(); ea = a() }()
			go func() { defer wg.Done(); eb = b() }()
			wg.Wait()
			return ea, eb
		}
		approve := func(h []byte, to string, seal store.EnvCopySealer) func() error {
			return func() error {
				_, err := p.st.ApproveCopyRequest(p.ctx, h, w.user, p.at, []string{to}, seal)
				return err
			}
		}
		for i := range 10 {
			a, b := fmt.Sprintf("A%d", i), fmt.Sprintf("B%d", i)
			h1 := w.create(w.src, "src", w.dst, "dst", p.at, "ID>"+a)
			h2 := w.create(w.dst, "dst", w.src, "src", p.at, "HAS>"+b)
			if e1, e2 := both(approve(h1, a, there), approve(h2, b, back)); e1 != nil || e2 != nil {
				t.Fatalf("opposite directions %v %v", e1, e2)
			}
			if w.value(w.dst, "dst", a) != "secret:id-value" || w.value(w.src, "src", b) != "secret:kept-value" {
				t.Fatal("opposite directions lost a value")
			}
			c := fmt.Sprintf("C%d", i)
			h := w.create(w.src, "src", w.dst, "dst", p.at, "ID>"+c)
			e1, e2 := both(approve(h, c, there), func() error { return p.st.DeclineCopyRequest(p.ctx, h, w.user, p.at) })
			if (e1 == nil) == (e2 == nil) || (e1 != nil && !errors.Is(e1, store.ErrRequestUsed)) || (e2 != nil && !errors.Is(e2, store.ErrRequestUsed)) {
				t.Fatalf("approve and decline %v %v", e1, e2)
			}
			if copied := w.value(w.dst, "dst", c) != "absent"; copied != (e1 == nil) {
				t.Fatal("declined and copied")
			}
			// Two requests for one target key: the second finds it taken.
			d := fmt.Sprintf("D%d", i)
			if _, err := p.st.PutEnvSet(p.ctx, w.src, "src2", nil, w.user, p.at, false); err != nil {
				t.Fatal(err)
			}
			w.put(w.src, "src2", "ID", "second-value", true, p.at)
			h1 = w.create(w.src, "src", w.dst, "dst", p.at, "ID>"+d)
			h2 = w.create(w.src, "src2", w.dst, "dst", p.at, "ID>"+d)
			e1, e2 = both(approve(h1, d, there), approve(h2, d, w.sealer(w.src, "src2", w.dst, "dst")))
			if (e1 == nil) == (e2 == nil) || !errors.Is(errors.Join(e1, e2), store.ErrConflict) {
				t.Fatalf("one target key %v %v", e1, e2)
			}
			// A set delete racing an approval.
			if _, err := p.st.PutEnvSet(p.ctx, w.dst, "race", nil, w.user, p.at, false); err != nil {
				t.Fatal(err)
			}
			h = w.create(w.src, "src", w.dst, "race", p.at, "ID")
			e1, e2 = both(approve(h, "ID", w.sealer(w.src, "src", w.dst, "race")), func() error { return p.st.DeleteEnvSet(p.ctx, w.dst, "race") })
			if e2 != nil || (e1 != nil && !errors.Is(e1, store.ErrNotFound)) {
				t.Fatalf("approve and set delete %v %v", e1, e2)
			}
		}
	})
}

// TestCopyRequestsAsAPIRole runs create, replace, approve, decline and prune
// through a deploybot_api login, the way the server connects, so a missing
// grant fails here. An approval also reads and writes app.env_values.
func TestCopyRequestsAsAPIRole(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, _ := openCopyTestDB(t, ctx)
	apiURL := os.Getenv("DEPLOYBOT_TEST_API_DATABASE_URL")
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
		t.Fatalf("api login is %s %v", role, err)
	}
	at := time.Now().UTC().Truncate(time.Second)
	w := newCopyWorld(t, d, ctx, at)
	w.st = api
	old := w.create(w.src, "src", w.dst, "dst", at.Add(-store.CopyRequestTTL-store.RequestKeep-time.Hour), "ID")
	first := w.create(w.src, "src", w.dst, "dst", at, "ID") // prunes old
	second := w.create(w.src, "src", w.dst, "dst", at, "ID", "HOST", "KEY>PHS")
	if _, err := api.GetCopyRequest(ctx, old); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("old not pruned: %v", err)
	}
	if got, _ := api.GetCopyRequest(ctx, first); got.StateAt(at) != store.RequestExpired {
		t.Fatalf("first not replaced: %s", got.StateAt(at))
	}
	// An insert (ID, HOST) and a placeholder update (PHS).
	if _, err := w.approve(second, at, "ID", "HOST", "PHS"); err != nil {
		t.Fatalf("approve as deploybot_api: %v", err)
	}
	if w.value(w.dst, "dst", "ID") != "secret:id-value" || w.value(w.dst, "dst", "PHS") != "secret:key-value" || w.value(w.dst, "dst", "HOST") != "plain:host-value" {
		t.Fatal("values after approve")
	}
	third := w.create(w.src, "src", w.dst, "dst", at, "ID>ID2")
	if err := api.DeclineCopyRequest(ctx, third, w.user, at); err != nil {
		t.Fatalf("decline as deploybot_api: %v", err)
	}
	if _, err := api.ListOpenRequests(ctx, w.user, at, 60); err != nil {
		t.Fatalf("open list as deploybot_api: %v", err)
	}
}
