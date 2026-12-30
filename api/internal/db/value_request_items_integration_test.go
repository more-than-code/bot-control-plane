package db

import (
	"bytes"
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

// Requests for several values (api-v1 v1.147, migration 0089, DD 1r1b).

const (
	valueItemsMigration     = "0089_value_request_items.sql"
	valueItemsMigrationDown = "0089_value_request_items.down.sql"
)

func TestValueRequestItemsMigrationText(t *testing.T) {
	if !numberedSQL(valueItemsMigration) || numberedSQL(valueItemsMigrationDown) {
		t.Fatal("0089 numbering")
	}
	body, err := migrations.FS.ReadFile(valueItemsMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	if stmts := splitSQL(string(body)); len(stmts) != 1 {
		t.Fatalf("0089 splits into %d statements, want 1", len(stmts))
	}
	down, err := migrations.FS.ReadFile(valueItemsMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	text := string(down)
	if !strings.Contains(text, "DELETE FROM app.schema_migrations WHERE name = '"+valueItemsMigration+"'") ||
		!strings.Contains(text, "\nBEGIN;") || !strings.HasSuffix(strings.TrimSpace(text), "COMMIT;") {
		t.Fatal("down script")
	}
}

// dropValueRequestItems runs the 0089 down script on conn (already
// deploybot_owner) and forgets 0089, so Migrate applies it again. Tests that
// take down 0080 or 0018 with 0089 applied call it first.
func dropValueRequestItems(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	body, err := migrations.FS.ReadFile(valueItemsMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0089 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+valueItemsMigration+`'`); err != nil {
		t.Fatal(err)
	}
}

func itemsRequest(user, project uuid.UUID, at time.Time, items ...store.ValueItem) store.ValueRequest {
	return store.ValueRequest{
		RequestMeta: store.RequestMeta{UserID: user, ProjectID: project, CreatedAt: at, ExpiresAt: at.Add(store.RequestTTL)},
		Items:       items,
	}
}

func plainPut(key, value string) store.EnvKeyPut {
	no := false
	return store.EnvKeyPut{Key: key, Plain: value, Secret: &no}
}

func secretPut(key string) store.EnvKeyPut {
	return store.EnvKeyPut{Key: key, Nonce: make([]byte, 12), Ciphertext: make([]byte, 17), KeyVersion: 1}
}

// TestValueRequestItemsMigration runs 0089 up, down and up again. The down
// script deletes requests for several values and keeps the others.
func TestValueRequestItemsMigration(t *testing.T) {
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, err := Open(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer d.Close()
	if !onTestDatabase(ctx, d) {
		t.Fatal("refusing a database that is not deploybot_test or deploybot_test_*")
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() {
		if err := Migrate(context.Background(), url); err != nil {
			t.Errorf("restore 0089: %v", err)
		}
	})
	columns := func() (items, nullable bool) {
		t.Helper()
		if err := d.pool.QueryRow(ctx, `
SELECT bool_or(column_name = 'items'), bool_or(column_name = 'key' AND is_nullable = 'YES')
FROM information_schema.columns WHERE table_schema = 'app' AND table_name = 'env_value_requests'`).Scan(&items, &nullable); err != nil {
			t.Fatal(err)
		}
		return items, nullable
	}
	if items, nullable := columns(); !items || !nullable {
		t.Fatalf("up: %v %v", items, nullable)
	}

	at := time.Now().UTC().Truncate(time.Second)
	tag := uuid.NewString()[:8]
	owner := catalogUser(t, d, ctx, "vritems-"+tag, at)
	home := catalogProject(t, d, ctx, owner.ID, "VRItems", "vritems"+tag, at)
	if _, err := d.PutEnvSet(ctx, home.ID, "svc", nil, owner.ID, at, false); err != nil {
		t.Fatal(err)
	}
	entry, err := d.CreateCatalogEntry(ctx, home.ID, dbImageWrite(t, "web", `{"kind":"service","image":"nginx"}`, owner.ID, at))
	if err != nil {
		t.Fatal(err)
	}
	one := itemsRequest(owner.ID, home.ID, at)
	one.Set, one.Key = "svc", "ALONE"
	onePlain := plainRequest(owner.ID, home.ID, at)
	onePlain.EntryID = entry.ID
	pair := itemsRequest(owner.ID, home.ID, at, store.ValueItem{Key: "ID", Plain: true}, store.ValueItem{Key: "SECRET"})
	pair.Set = "svc"
	two := itemsRequest(owner.ID, home.ID, at, store.ValueItem{Key: "A", Plain: true}, store.ValueItem{Key: "B", Plain: true})
	two.EntryID = entry.ID
	hashes := map[string][]byte{}
	for name, req := range map[string]store.ValueRequest{"one": one, "one plain": onePlain, "pair": pair, "two": two} {
		_, hashes[name], _ = secret.NewToken()
		if err := d.CreateValueRequest(ctx, hashes[name], req); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// The CHECKs hold below the store.
	for name, c := range map[string]struct{ hash, sql string }{
		"key and items":      {"pair", `UPDATE app.env_value_requests SET key = 'K' WHERE id_hash = $1`},
		"no key, no items":   {"pair", `UPDATE app.env_value_requests SET items = NULL WHERE id_hash = $1`},
		"items not a list":   {"pair", `UPDATE app.env_value_requests SET items = '{}' WHERE id_hash = $1`},
		"items json null":    {"pair", `UPDATE app.env_value_requests SET items = 'null' WHERE id_hash = $1`},
		"a secret for entry": {"one plain", `UPDATE app.env_value_requests SET plain = false WHERE id_hash = $1`},
	} {
		if _, err := d.pool.Exec(ctx, c.sql, hashes[c.hash]); !checkViolation(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	assertTablePrivs(t, d, ctx, "env_value_requests", true, true, false, true, []string{"done_at", "expires_at", "state"})

	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	dropValueRequestItems(t, ctx, conn)
	if items, nullable := columns(); items || nullable {
		t.Fatalf("down: %v %v", items, nullable)
	}
	// The older rule is back.
	if _, err := d.pool.Exec(ctx, `UPDATE app.env_value_requests SET plain = false WHERE id_hash = $1`, hashes["one plain"]); !checkViolation(err) {
		t.Fatalf("0080 rule after down: %v", err)
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("up again: %v", err)
	}
	if items, nullable := columns(); !items || !nullable {
		t.Fatalf("up again: %v %v", items, nullable)
	}
	if got, err := d.GetValueRequest(ctx, hashes["one"]); err != nil || got.Key != "ALONE" || got.Items != nil {
		t.Fatalf("one key %+v %v", got, err)
	}
	if got, err := d.GetValueRequest(ctx, hashes["one plain"]); err != nil || !got.Plain {
		t.Fatalf("one plain key %+v %v", got, err)
	}
	for _, name := range []string{"pair", "two"} {
		if _, err := d.GetValueRequest(ctx, hashes[name]); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("%s after down: %v", name, err)
		}
	}
}

// TestParityValueRequestItems is api-v1 v1.147 in both stores.
func TestParityValueRequestItems(t *testing.T) {
	box, err := seal.New(bytes.Repeat([]byte{8}, 32))
	if err != nil {
		t.Fatal(err)
	}
	runParity(t, func(p parity) {
		t := p.t
		owner, other := p.user("vio"), p.user("vix")
		proj := p.project(p.org(owner.ID), owner.ID, "vi")
		if _, err := p.st.PutEnvSet(p.ctx, proj.ID, "svc", []store.EnvSecret{{Key: "HAS", Plain: "old"}}, owner.ID, p.at, false); err != nil {
			t.Fatal(err)
		}
		if _, _, err := p.st.PutEnvKey(p.ctx, proj.ID, "svc", secretPut("SEC"), owner.ID, p.at); err != nil {
			t.Fatal(err)
		}
		private := &store.PrivateEnv{Keys: []string{"PRIV"}, Add: []store.EnvKeyCreate{sealedKey(t, box, proj.ID, "@web", "PRIV", "", false)}}
		if _, err := p.st.CreateCatalogEntry(p.ctx, proj.ID, imageWrite(t, "web", map[string]string{"PRIV": "@web.PRIV"}, private, owner.ID, p.at)); err != nil {
			t.Fatal(err)
		}
		entry := func() store.CatalogEntry {
			t.Helper()
			e, err := p.st.GetCatalogEntry(p.ctx, proj.ID, "web")
			if err != nil {
				t.Fatal(err)
			}
			return e
		}
		create := func(change func(*store.ValueRequest), items ...store.ValueItem) ([]byte, error) {
			t.Helper()
			req := itemsRequest(owner.ID, proj.ID, p.at, items...)
			change(&req)
			_, hash, _ := secret.NewToken()
			return hash, p.st.CreateValueRequest(p.ctx, hash, req)
		}
		inSet := func(r *store.ValueRequest) { r.Set = "svc" }
		inEntry := func(r *store.ValueRequest) { r.EntryID = entry().ID }
		must := func(change func(*store.ValueRequest), items ...store.ValueItem) []byte {
			t.Helper()
			hash, err := create(change, items...)
			if err != nil {
				t.Fatal(err)
			}
			return hash
		}
		state := func(hash []byte) string {
			t.Helper()
			got, err := p.st.GetValueRequest(p.ctx, hash)
			if err != nil {
				t.Fatal(err)
			}
			return got.StateAt(p.at)
		}
		keys := func(set string) map[string]store.EnvKey {
			t.Helper()
			got, err := p.st.GetEnvSet(p.ctx, proj.ID, set)
			if err != nil {
				t.Fatal(err)
			}
			out := map[string]store.EnvKey{}
			for _, k := range got.Keys {
				out[k.Key] = k
			}
			return out
		}
		plain := func(key string) store.ValueItem { return store.ValueItem{Key: key, Plain: true} }
		hidden := func(key string) store.ValueItem { return store.ValueItem{Key: key} }

		// What a create refuses. The bad key is the second one, and named.
		hex := &catalog.Generate{Kind: catalog.GenHex}
		for name, c := range map[string]struct {
			change func(*store.ValueRequest)
			items  []store.ValueItem
			want   error
			key    string
		}{
			"one item":            {inSet, []store.ValueItem{hidden("A")}, store.ErrInvalid, ""},
			"a key beside items":  {func(r *store.ValueRequest) { r.Set, r.Key = "svc", "K" }, []store.ValueItem{hidden("A"), hidden("B")}, store.ErrInvalid, ""},
			"twice":               {inSet, []store.ValueItem{hidden("A"), plain("A")}, store.ErrInvalid, ""},
			"plain and generate":  {inSet, []store.ValueItem{hidden("A"), {Key: "B", Plain: true, Generate: hex}}, store.ErrInvalid, ""},
			"bad key":             {inSet, []store.ValueItem{hidden("A"), hidden("PATH")}, store.ErrInvalid, ""},
			"no place":            {func(*store.ValueRequest) {}, []store.ValueItem{hidden("A"), hidden("B")}, store.ErrInvalid, ""},
			"entry, all secret":   {inEntry, []store.ValueItem{hidden("PRIV"), hidden("B")}, store.ErrInvalid, ""},
			"plain to secret":     {inSet, []store.ValueItem{hidden("A"), plain("SEC")}, store.ErrKeySecret, "SEC"},
			"secret over plain":   {inSet, []store.ValueItem{plain("A"), hidden("HAS")}, store.ErrKeyExists, "HAS"},
			"no such private key": {inEntry, []store.ValueItem{plain("A"), hidden("NOPE")}, store.ErrNotFound, "NOPE"},
		} {
			_, err := create(c.change, c.items...)
			var ke *store.ValueKeyError
			if !errors.Is(err, c.want) || errors.As(err, &ke) != (c.key != "") || ke != nil && ke.Key != c.key {
				t.Errorf("%s: %v, want %v for %q", name, err, c.want, c.key)
			}
		}

		// What was asked reads back, in order.
		h := must(inSet, plain("ID"), hidden("SEC"), store.ValueItem{Key: "HOOK", Generate: hex})
		got, err := p.st.GetValueRequest(p.ctx, h)
		if err != nil || got.Key != "" || got.Plain || got.Set != "svc" || len(got.Items) != 3 ||
			got.Items[0] != plain("ID") || got.Items[1] != hidden("SEC") || got.Items[2].Generate == nil || got.Items[2].Generate.Kind != catalog.GenHex {
			t.Fatalf("get %+v %v", got, err)
		}
		open, err := p.st.ListOpenRequests(p.ctx, owner.ID, p.at, 50)
		if err != nil || len(open) != 1 || open[0].Subject != "svc: ID, SEC, HOOK" {
			t.Fatalf("open %+v %v", open, err)
		}

		// The one-key writes and a fill of another shape are refused.
		gen := secretPut("HOOK")
		gen.Generated = true
		fill := store.ValuesFill{Values: []store.EnvKeyPut{plainPut("ID", "id-1"), secretPut("SEC"), gen}}
		if _, err := p.st.FillValueRequest(p.ctx, h, owner.ID, p.at, secretPut("SEC")); !errors.Is(err, store.ErrInvalid) {
			t.Fatalf("one-key fill: %v", err)
		}
		for name, vals := range map[string][]store.EnvKeyPut{
			"missing":     fill.Values[:2],
			"wrong order": {fill.Values[1], fill.Values[0], gen},
			"wrong kind":  {secretPut("ID"), secretPut("SEC"), gen},
		} {
			if _, err := p.st.FillValuesRequest(p.ctx, h, owner.ID, p.at, store.ValuesFill{Values: vals}); !errors.Is(err, store.ErrInvalid) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if _, err := p.st.FillValuesRequest(p.ctx, h, other.ID, p.at, fill); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("other user: %v", err)
		}
		if _, err := p.st.FillValuesRequest(p.ctx, h, owner.ID, p.at.Add(store.RequestTTL), fill); !errors.Is(err, store.ErrRequestExpired) {
			t.Fatalf("expired: %v", err)
		}
		if len(keys("svc")) != 2 || state(h) != store.RequestPending {
			t.Fatalf("a refused fill wrote: %v", keys("svc"))
		}
		// All of them, once, also when two saves race.
		var wg sync.WaitGroup
		errs := make([]error, 2)
		outs := make([]store.ValuesFilled, 2)
		for i := range errs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				outs[i], errs[i] = p.st.FillValuesRequest(p.ctx, h, owner.ID, p.at, fill)
			}()
		}
		wg.Wait()
		if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs...), store.ErrRequestUsed) {
			t.Fatalf("two saves: %v", errs)
		}
		out := outs[0]
		if errs[0] != nil {
			out = outs[1]
		}
		if len(out.Keys) != 3 || out.Keys[0].IsSecret || out.Keys[0].Replaced || !out.Keys[1].Replaced || !out.Keys[2].RevealPending || state(h) != store.RequestFilled {
			t.Fatalf("filled %+v", out)
		}
		set := keys("svc")
		if set["ID"].Value == nil || *set["ID"].Value != "id-1" || !set["SEC"].IsSecret || !set["HOOK"].RevealPending {
			t.Fatalf("set %+v", set)
		}

		// One key that changed since refuses all of them.
		h = must(inSet, hidden("NEW_SECRET"), plain("NEW_ID"))
		if _, _, err := p.st.PutEnvKey(p.ctx, proj.ID, "svc", secretPut("NEW_ID"), owner.ID, p.at); err != nil {
			t.Fatal(err)
		}
		var ke *store.ValueKeyError
		if _, err := p.st.FillValuesRequest(p.ctx, h, owner.ID, p.at, store.ValuesFill{Values: []store.EnvKeyPut{secretPut("NEW_SECRET"), plainPut("NEW_ID", "x")}}); !errors.Is(err, store.ErrKeySecret) || !errors.As(err, &ke) || ke.Key != "NEW_ID" {
			t.Fatalf("became secret: %v", err)
		}
		if _, wrote := keys("svc")["NEW_SECRET"]; wrote || state(h) != store.RequestPending {
			t.Fatal("half of a refused fill was written")
		}

		// A request ends the open ones for the same place that share a key.
		pair := must(inSet, plain("P1"), hidden("P2"))
		apart := must(inSet, plain("P3"), hidden("P4"))
		single := must(func(r *store.ValueRequest) { r.Set, r.Key = "svc", "P5" })
		must(inSet, hidden("P2"), hidden("P5"))
		if state(pair) != store.RequestExpired || state(single) != store.RequestExpired || state(apart) != store.RequestPending {
			t.Fatalf("replace: %s %s %s", state(pair), state(single), state(apart))
		}
		must(func(r *store.ValueRequest) { r.Set, r.Key = "svc", "P4" })
		if state(apart) != store.RequestExpired {
			t.Fatal("one key did not end the request it is part of")
		}

		// An entry: the plain value goes to its own env, the secret one to
		// its private set, which is the same place.
		inPrivate := must(func(r *store.ValueRequest) { r.Set, r.Key = "@web", "PRIV" })
		h = must(inEntry, plain("APP_ID"), hidden("PRIV"))
		if state(inPrivate) != store.RequestExpired {
			t.Fatal("the private set is another place")
		}
		again := must(func(r *store.ValueRequest) { r.Set, r.Key = "@web", "PRIV" })
		if state(h) != store.RequestExpired {
			t.Fatal("the entry is another place")
		}
		h = must(inEntry, plain("APP_ID"), hidden("PRIV"))
		if state(again) != store.RequestExpired {
			t.Fatal("replace in the private set")
		}
		open, err = p.st.ListOpenRequests(p.ctx, owner.ID, p.at, 50)
		if err != nil || !slices.ContainsFunc(open, func(r store.OpenRequest) bool { return r.Subject == "web: APP_ID, PRIV" }) {
			t.Fatalf("open %+v %v", open, err)
		}
		before := entry()
		write := withEnv(t, before, "APP_ID", "app-1", owner.ID, p.at)
		both := store.ValuesFill{Values: []store.EnvKeyPut{plainPut("APP_ID", "app-1"), secretPut("PRIV")}, Entry: &write, Base: "another"}
		if _, err := p.st.FillValuesRequest(p.ctx, h, owner.ID, p.at, both); !errors.Is(err, store.ErrConflict) || !keys("@web")["PRIV"].NeedsValue {
			t.Fatalf("changed entry: %v", err)
		}
		if _, err := p.st.FillValuesRequest(p.ctx, h, owner.ID, p.at, store.ValuesFill{Values: both.Values}); !errors.Is(err, store.ErrInvalid) {
			t.Fatalf("no entry: %v", err)
		}
		both.Base = before.SpecHash
		out, err = p.st.FillValuesRequest(p.ctx, h, owner.ID, p.at, both)
		if err != nil || out.OldSpecHash != before.SpecHash || out.Entry.Name != "web" || state(h) != store.RequestFilled {
			t.Fatalf("fill %+v %v", out, err)
		}
		if img, err := catalog.ParseStored(entry().ImageRaw); err != nil || img.Env["APP_ID"] != "app-1" || keys("@web")["PRIV"].NeedsValue {
			t.Fatalf("saved %+v %v", keys("@web"), err)
		}

		// The private key is gone by then: nothing is saved.
		h = must(inEntry, plain("LATER"), hidden("PRIV"))
		if _, _, err := p.st.ReplaceCatalogEntry(p.ctx, proj.ID, "web", imageWrite(t, "web", map[string]string{}, &store.PrivateEnv{}, owner.ID, p.at)); err != nil {
			t.Fatal(err)
		}
		before = entry()
		write = withEnv(t, before, "LATER", "x", owner.ID, p.at)
		if _, err := p.st.FillValuesRequest(p.ctx, h, owner.ID, p.at, store.ValuesFill{Values: []store.EnvKeyPut{plainPut("LATER", "x"), secretPut("PRIV")}, Entry: &write, Base: before.SpecHash}); !errors.Is(err, store.ErrConflict) || entry().SpecHash != before.SpecHash {
			t.Fatalf("private key gone: %v", err)
		}

		// A save racing the deletion of its set or entry: either wins, no
		// deadlock, and never a request filled without its values.
		for range 5 {
			if _, err := p.st.PutEnvSet(p.ctx, proj.ID, "race", nil, owner.ID, p.at, false); err != nil {
				t.Fatal(err)
			}
			priv := &store.PrivateEnv{Keys: []string{"PRIV"}, Add: []store.EnvKeyCreate{sealedKey(t, box, proj.ID, "@race", "PRIV", "", false)}}
			e, err := p.st.CreateCatalogEntry(p.ctx, proj.ID, imageWrite(t, "race", map[string]string{"PRIV": "@race.PRIV"}, priv, owner.ID, p.at))
			if err != nil {
				t.Fatal(err)
			}
			forSet := must(func(r *store.ValueRequest) { r.Set = "race" }, plain("A"), hidden("B"))
			forEntry := must(func(r *store.ValueRequest) { r.EntryID = e.ID }, plain("A"), hidden("PRIV"))
			w := withEnv(t, e, "A", "x", owner.ID, p.at)
			errs := make([]error, 4)
			for i, run := range []func() error{
				func() error {
					_, err := p.st.FillValuesRequest(p.ctx, forSet, owner.ID, p.at, store.ValuesFill{Values: []store.EnvKeyPut{plainPut("A", "x"), secretPut("B")}})
					return err
				},
				func() error { return p.st.DeleteEnvSet(p.ctx, proj.ID, "race") },
				func() error {
					_, err := p.st.FillValuesRequest(p.ctx, forEntry, owner.ID, p.at, store.ValuesFill{Values: []store.EnvKeyPut{plainPut("A", "x"), secretPut("PRIV")}, Entry: &w, Base: e.SpecHash})
					return err
				},
				func() error { _, err := p.st.DeleteCatalogEntry(p.ctx, proj.ID, "race"); return err },
			} {
				wg.Add(1)
				go func() { defer wg.Done(); errs[i] = run() }()
			}
			wg.Wait()
			if errs[1] != nil || errs[3] != nil {
				t.Fatalf("delete: %v", errs)
			}
			for _, i := range []int{0, 2} {
				if errs[i] != nil && !errors.Is(errs[i], store.ErrNotFound) && !errors.Is(errs[i], store.ErrConflict) {
					t.Fatalf("fill: %v", errs)
				}
			}
			for _, h := range [][]byte{forSet, forEntry} {
				if _, err := p.st.GetValueRequest(p.ctx, h); !errors.Is(err, store.ErrNotFound) {
					t.Fatalf("the request outlived its place: %v", err)
				}
			}
		}
	})
}
