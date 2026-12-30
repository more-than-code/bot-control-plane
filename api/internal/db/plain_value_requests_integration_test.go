package db

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

// Plain value requests (api-v1 v1.128, migration 0080, DD eny8).

const (
	plainRequestMigration     = "0080_plain_value_requests.sql"
	plainRequestMigrationDown = "0080_plain_value_requests.down.sql"
)

func TestPlainValueRequestMigrationText(t *testing.T) {
	if !numberedSQL(plainRequestMigration) || numberedSQL(plainRequestMigrationDown) {
		t.Fatal("0080 numbering")
	}
	body, err := migrations.FS.ReadFile(plainRequestMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	if stmts := splitSQL(string(body)); len(stmts) != 2 {
		t.Fatalf("0080 splits into %d statements, want 2", len(stmts))
	}
	down, err := migrations.FS.ReadFile(plainRequestMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	text := string(down)
	if !strings.Contains(text, "DELETE FROM app.schema_migrations WHERE name = '"+plainRequestMigration+"'") ||
		!strings.Contains(text, "\nBEGIN;") || !strings.HasSuffix(strings.TrimSpace(text), "COMMIT;") {
		t.Fatal("down script")
	}
}

func plainRequest(user, project uuid.UUID, at time.Time) store.ValueRequest {
	return store.ValueRequest{
		RequestMeta: store.RequestMeta{UserID: user, ProjectID: project, CreatedAt: at, ExpiresAt: at.Add(store.RequestTTL)},
		Key:         "CLIENT_ID", Plain: true,
	}
}

// TestPlainValueRequestMigration runs 0080 up, down and up again. The down
// script deletes plain requests and keeps the others.
func TestPlainValueRequestMigration(t *testing.T) {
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
			t.Errorf("restore 0080: %v", err)
		}
	})
	columns := func() (n int, nullable bool) {
		t.Helper()
		if err := d.pool.QueryRow(ctx, `
SELECT count(*) FILTER (WHERE column_name IN ('plain', 'entry_id')), bool_or(column_name = 'set_name' AND is_nullable = 'YES')
FROM information_schema.columns WHERE table_schema = 'app' AND table_name = 'env_value_requests'`).Scan(&n, &nullable); err != nil {
			t.Fatal(err)
		}
		return n, nullable
	}
	if n, nullable := columns(); n != 2 || !nullable {
		t.Fatalf("up: %d %v", n, nullable)
	}

	at := time.Now().UTC().Truncate(time.Second)
	tag := uuid.NewString()[:8]
	owner := catalogUser(t, d, ctx, "vrplain-"+tag, at)
	home := catalogProject(t, d, ctx, owner.ID, "VRPlain", "vrplain"+tag, at)
	if _, err := d.PutEnvSet(ctx, home.ID, "svc", nil, owner.ID, at, false); err != nil {
		t.Fatal(err)
	}
	entry, err := d.CreateCatalogEntry(ctx, home.ID, dbImageWrite(t, "web", `{"kind":"service","image":"nginx"}`, owner.ID, at))
	if err != nil {
		t.Fatal(err)
	}
	hashes := map[string][]byte{}
	for name, change := range map[string]func(*store.ValueRequest){
		"secret": func(r *store.ValueRequest) { r.Set, r.Plain = "svc", false },
		"set":    func(r *store.ValueRequest) { r.Set, r.Key = "svc", "OTHER" },
		"entry":  func(r *store.ValueRequest) { r.EntryID = entry.ID },
	} {
		req := plainRequest(owner.ID, home.ID, at)
		change(&req)
		_, hashes[name], _ = secret.NewToken()
		if err := d.CreateValueRequest(ctx, hashes[name], req); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// The CHECKs hold below the store.
	for name, sql := range map[string]string{
		"no place":           `UPDATE app.env_value_requests SET entry_id = NULL WHERE id_hash = $1`,
		"two places":         `UPDATE app.env_value_requests SET set_name = 'svc' WHERE id_hash = $1`,
		"a secret for entry": `UPDATE app.env_value_requests SET plain = false WHERE id_hash = $1`,
		"plain generated":    `UPDATE app.env_value_requests SET generate_kind = 'hex' WHERE id_hash = $1`,
	} {
		if _, err := d.pool.Exec(ctx, sql, hashes["entry"]); !checkViolation(err) {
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
	dropValueRequestItems(t, ctx, conn) // 0089 changes a check of 0080
	dropPlainValueRequests(t, ctx, conn)
	if n, nullable := columns(); n != 0 || nullable {
		t.Fatalf("down: %d %v", n, nullable)
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("up again: %v", err)
	}
	if n, nullable := columns(); n != 2 || !nullable {
		t.Fatalf("up again: %d %v", n, nullable)
	}
	if got, err := d.GetValueRequest(ctx, hashes["secret"]); err != nil || got.Plain || got.Set != "svc" {
		t.Fatalf("secret request %+v %v", got, err)
	}
	for _, name := range []string{"set", "entry"} {
		if _, err := d.GetValueRequest(ctx, hashes[name]); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("%s after down: %v", name, err)
		}
	}
}

// dropPlainValueRequests runs the 0080 down script on conn (already
// deploybot_owner) and forgets 0080, so Migrate applies it again. Tests that
// take down 0047 or 0018 with 0080 applied call it first, after
// dropValueRequestItems.
func dropPlainValueRequests(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	body, err := migrations.FS.ReadFile(plainRequestMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0080 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+plainRequestMigration+`'`); err != nil {
		t.Fatal(err)
	}
}

// withEnv is a write of entry with one env value more.
func withEnv(t *testing.T, entry store.CatalogEntry, key, value string, actor uuid.UUID, at time.Time) store.CatalogWrite {
	t.Helper()
	img, err := catalog.ParseStored(entry.ImageRaw)
	if err != nil {
		t.Fatal(err)
	}
	img, err = catalog.WithEnv(img, key, value)
	if err != nil {
		t.Fatal(err)
	}
	return store.CatalogWrite{Name: entry.Name, Kind: "image", ImageRaw: []byte(catalog.SpecJSON(img)),
		SpecHash: catalog.ImageHash(img, nil), CommandDisplay: img.Image, Actor: actor, At: at}
}

// TestParityPlainValueRequests is api-v1 v1.128 in both stores.
func TestParityPlainValueRequests(t *testing.T) {
	runParity(t, func(p parity) {
		t := p.t
		owner, other := p.user("vpo"), p.user("vpx")
		proj := p.project(p.org(owner.ID), owner.ID, "vp")
		elsewhere := p.project(p.org(owner.ID), owner.ID, "vpe")
		if _, err := p.st.PutEnvSet(p.ctx, proj.ID, "svc", []store.EnvSecret{{Key: "HAS", Plain: "old"}, {Key: "PH", Plain: "x"}}, owner.ID, p.at, false); err != nil {
			t.Fatal(err)
		}
		markNeedsValue(t, p.st, proj.ID, "svc", "PH")
		if _, err := p.st.PutEnvSet(p.ctx, proj.ID, "sec", []store.EnvSecret{{Key: "S", Nonce: make([]byte, 12), Ciphertext: make([]byte, 17), KeyVersion: 1}, {Key: "SPH", Nonce: make([]byte, 12), Ciphertext: make([]byte, 17), KeyVersion: 1}}, owner.ID, p.at, true); err != nil {
			t.Fatal(err)
		}
		markNeedsValue(t, p.st, proj.ID, "sec", "SPH")
		entry, err := p.st.CreateCatalogEntry(p.ctx, proj.ID, dbImageWrite(t, "web", `{"kind":"service","image":"nginx","env":{"MODE":"prod"}}`, owner.ID, p.at))
		if err != nil {
			t.Fatal(err)
		}
		create := func(change func(*store.ValueRequest)) ([]byte, error) {
			t.Helper()
			req := plainRequest(owner.ID, proj.ID, p.at)
			change(&req)
			_, hash, _ := secret.NewToken()
			return hash, p.st.CreateValueRequest(p.ctx, hash, req)
		}
		must := func(change func(*store.ValueRequest)) []byte {
			t.Helper()
			hash, err := create(change)
			if err != nil {
				t.Fatal(err)
			}
			return hash
		}
		inSet := func(set, key string) func(*store.ValueRequest) {
			return func(r *store.ValueRequest) { r.Set, r.Key = set, key }
		}
		inEntry := func(key string) func(*store.ValueRequest) {
			return func(r *store.ValueRequest) { r.EntryID, r.Key = entry.ID, key }
		}
		state := func(hash []byte) string {
			t.Helper()
			got, err := p.st.GetValueRequest(p.ctx, hash)
			if err != nil {
				t.Fatal(err)
			}
			return got.StateAt(p.at)
		}

		// What a create refuses.
		for name, c := range map[string]struct {
			change func(*store.ValueRequest)
			want   error
		}{
			"secret key":            {inSet("sec", "S"), store.ErrKeySecret},
			"secret placeholder":    {inSet("sec", "SPH"), store.ErrKeySecret},
			"no place":              {func(*store.ValueRequest) {}, store.ErrInvalid},
			"two places":            {func(r *store.ValueRequest) { r.Set, r.EntryID = "svc", entry.ID }, store.ErrInvalid},
			"a secret for an entry": {func(r *store.ValueRequest) { r.EntryID, r.Plain = entry.ID, false }, store.ErrInvalid},
			"generate":              {func(r *store.ValueRequest) { r.Set, r.Generate = "svc", &catalog.Generate{Kind: catalog.GenHex} }, store.ErrInvalid},
			"unknown entry":         {func(r *store.ValueRequest) { r.EntryID = uuid.New() }, store.ErrNotFound},
			"another project":       {func(r *store.ValueRequest) { r.EntryID, r.ProjectID = entry.ID, elsewhere.ID }, store.ErrNotFound},
		} {
			if _, err := create(c.change); !errors.Is(err, c.want) {
				t.Errorf("%s: %v, want %v", name, err, c.want)
			}
		}

		// In a set: a new key, a placeholder and a value that is there.
		no := false
		for key, replaced := range map[string]bool{"NEW": false, "PH": false, "HAS": true} {
			h := must(inSet("svc", key))
			if _, err := p.st.FillValueRequest(p.ctx, h, owner.ID, p.at, store.EnvKeyPut{Key: key, Nonce: make([]byte, 12), Ciphertext: make([]byte, 17), KeyVersion: 1}); !errors.Is(err, store.ErrInvalid) {
				t.Fatalf("a secret fill of a plain request: %v", err)
			}
			if _, _, err := p.st.FillEntryValueRequest(p.ctx, h, owner.ID, entry.SpecHash, withEnv(t, entry, key, "v", owner.ID, p.at)); !errors.Is(err, store.ErrInvalid) {
				t.Fatalf("an entry fill of a set request: %v", err)
			}
			k, err := p.st.FillValueRequest(p.ctx, h, owner.ID, p.at, store.EnvKeyPut{Key: key, Plain: "v-" + key, Secret: &no})
			if err != nil || k.IsSecret || k.Replaced != replaced || state(h) != store.RequestFilled {
				t.Fatalf("%s: %+v %v", key, k, err)
			}
		}
		set, err := p.st.GetEnvSet(p.ctx, proj.ID, "svc")
		if err != nil || len(set.Keys) != 3 {
			t.Fatalf("set %+v %v", set, err)
		}
		for _, k := range set.Keys {
			if k.IsSecret || k.NeedsValue || k.Value == nil || *k.Value != "v-"+k.Key {
				t.Errorf("key %+v", k)
			}
		}
		// A plain fill of a secret request, and a key that became secret.
		h := must(func(r *store.ValueRequest) { r.Set, r.Key, r.Plain = "sec", "S", false })
		if _, err := p.st.FillValueRequest(p.ctx, h, owner.ID, p.at, store.EnvKeyPut{Key: "S", Plain: "v", Secret: &no}); !errors.Is(err, store.ErrInvalid) {
			t.Fatalf("a plain fill of a secret request: %v", err)
		}
		h = must(inSet("sec", "LATER"))
		if _, _, err := p.st.PutEnvKey(p.ctx, proj.ID, "sec", store.EnvKeyPut{Key: "LATER", Nonce: make([]byte, 12), Ciphertext: make([]byte, 17), KeyVersion: 1}, owner.ID, p.at); err != nil {
			t.Fatal(err)
		}
		if _, err := p.st.FillValueRequest(p.ctx, h, owner.ID, p.at, store.EnvKeyPut{Key: "LATER", Plain: "v", Secret: &no}); !errors.Is(err, store.ErrKeySecret) || state(h) != store.RequestPending {
			t.Fatalf("became secret: %v", err)
		}

		// An entry that uses the set: its secret keys and placeholders are
		// refused at create and at fill, its plain keys are not.
		if _, _, err := p.st.PutEnvKey(p.ctx, proj.ID, "sec", store.EnvKeyPut{Key: "OPEN", Plain: "v", Secret: &no}, owner.ID, p.at); err != nil {
			t.Fatal(err)
		}
		img, err := catalog.BuildImage("uses", []byte(`{"kind":"service","image":"nginx","env_sets":["svc","sec"]}`), catalog.SetKeys{"svc": nil, "sec": nil}, nil)
		if err != nil {
			t.Fatal(err)
		}
		uses, err := p.st.CreateCatalogEntry(p.ctx, proj.ID, store.CatalogWrite{Name: "uses", Kind: "image", ImageRaw: []byte(catalog.SpecJSON(img)),
			SpecHash: catalog.ImageHash(img, nil), CommandDisplay: img.Image, Actor: owner.ID, At: p.at})
		if err != nil {
			t.Fatal(err)
		}
		inUses := func(key string) func(*store.ValueRequest) {
			return func(r *store.ValueRequest) { r.EntryID, r.Key = uses.ID, key }
		}
		for _, key := range []string{"S", "SPH"} {
			if _, err := create(inUses(key)); !errors.Is(err, store.ErrKeySecret) {
				t.Fatalf("%s, secret in a set of the entry: %v", key, err)
			}
			must(inEntry(key)) // an entry that does not use the set
		}
		h = must(inUses("TURNED"))
		if _, _, err := p.st.PutEnvKey(p.ctx, proj.ID, "sec", store.EnvKeyPut{Key: "TURNED", Nonce: make([]byte, 12), Ciphertext: make([]byte, 17), KeyVersion: 1}, owner.ID, p.at); err != nil {
			t.Fatal(err)
		}
		// The write rehashed the entry; a save reads it as it is now.
		if uses, err = p.st.GetCatalogEntry(p.ctx, proj.ID, "uses"); err != nil {
			t.Fatal(err)
		}
		if _, _, err := p.st.FillEntryValueRequest(p.ctx, h, owner.ID, uses.SpecHash, withEnv(t, uses, "TURNED", "v", owner.ID, p.at)); !errors.Is(err, store.ErrKeySecret) || state(h) != store.RequestPending {
			t.Fatalf("became secret in a set of the entry: %v", err)
		}
		if got, err := p.st.GetCatalogEntry(p.ctx, proj.ID, "uses"); err != nil || got.SpecHash != uses.SpecHash {
			t.Fatalf("a refused fill changed the entry: %v", err)
		}
		h = must(inUses("OPEN"))
		if _, _, err := p.st.FillEntryValueRequest(p.ctx, h, owner.ID, uses.SpecHash, withEnv(t, uses, "OPEN", "own", owner.ID, p.at)); err != nil || state(h) != store.RequestFilled {
			t.Fatalf("a plain key of the set: %v", err)
		}

		// In an entry. A second ask for the same key replaces the first; one
		// for another place does not.
		first := must(inEntry("CLIENT_ID"))
		sameKey := must(inSet("svc", "CLIENT_ID"))
		h = must(inEntry("CLIENT_ID"))
		if state(first) != store.RequestExpired || state(sameKey) != store.RequestPending {
			t.Fatalf("replace: %s %s", state(first), state(sameKey))
		}
		if got, err := p.st.GetValueRequest(p.ctx, h); err != nil || !got.Plain || got.EntryID != entry.ID || got.Entry != "web" || got.Set != "" {
			t.Fatalf("get %+v %v", got, err)
		}
		open, err := p.st.ListOpenRequests(p.ctx, owner.ID, p.at, 50)
		if err != nil {
			t.Fatal(err)
		}
		subjects := map[string]bool{}
		for _, r := range open {
			subjects[r.Subject] = true
		}
		if !subjects["web.CLIENT_ID"] || !subjects["svc.CLIENT_ID"] {
			t.Fatalf("open %v", subjects)
		}
		write := withEnv(t, entry, "CLIENT_ID", "abc", owner.ID, p.at)
		if _, err := p.st.FillValueRequest(p.ctx, h, owner.ID, p.at, store.EnvKeyPut{Key: "CLIENT_ID", Plain: "v", Secret: &no}); !errors.Is(err, store.ErrInvalid) {
			t.Fatalf("a set fill of an entry request: %v", err)
		}
		if _, _, err := p.st.FillEntryValueRequest(p.ctx, h, other.ID, entry.SpecHash, write); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("other user: %v", err)
		}
		late := write
		late.At = p.at.Add(store.RequestTTL)
		if _, _, err := p.st.FillEntryValueRequest(p.ctx, h, owner.ID, entry.SpecHash, late); !errors.Is(err, store.ErrRequestExpired) {
			t.Fatalf("expired: %v", err)
		}
		if _, _, err := p.st.FillEntryValueRequest(p.ctx, h, owner.ID, "another", write); !errors.Is(err, store.ErrConflict) || state(h) != store.RequestPending {
			t.Fatalf("changed entry: %v", err)
		}
		if e, err := p.st.GetCatalogEntry(p.ctx, proj.ID, "web"); err != nil || e.SpecHash != entry.SpecHash {
			t.Fatalf("a refused fill wrote: %v", err)
		}
		// Two saves of one link write once.
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i := range errs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _, errs[i] = p.st.FillEntryValueRequest(p.ctx, h, owner.ID, entry.SpecHash, write)
			}()
		}
		wg.Wait()
		if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs...), store.ErrRequestUsed) {
			t.Fatalf("two saves: %v", errs)
		}
		saved, err := p.st.GetCatalogEntry(p.ctx, proj.ID, "web")
		if err != nil || saved.SpecHash != write.SpecHash || !store.SameJSON(saved.ImageRaw, write.ImageRaw) {
			t.Fatalf("saved %s %v", saved.ImageRaw, err)
		}

		// A save racing the entry's deletion: either wins, no deadlock, and
		// the request goes with the entry.
		for range 5 {
			e, err := p.st.CreateCatalogEntry(p.ctx, proj.ID, dbImageWrite(t, "race", `{"kind":"service","image":"nginx"}`, owner.ID, p.at))
			if err != nil {
				t.Fatal(err)
			}
			rh := must(func(r *store.ValueRequest) { r.EntryID = e.ID })
			w := withEnv(t, e, "CLIENT_ID", "abc", owner.ID, p.at)
			var fillErr, delErr error
			wg.Add(2)
			go func() {
				defer wg.Done()
				_, _, fillErr = p.st.FillEntryValueRequest(p.ctx, rh, owner.ID, e.SpecHash, w)
			}()
			go func() {
				defer wg.Done()
				_, delErr = p.st.DeleteCatalogEntry(p.ctx, proj.ID, "race")
			}()
			wg.Wait()
			if delErr != nil || (fillErr != nil && !errors.Is(fillErr, store.ErrNotFound)) {
				t.Fatalf("race fill %v delete %v", fillErr, delErr)
			}
			if _, err := p.st.GetValueRequest(p.ctx, rh); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("request after its entry: %v", err)
			}
		}
	})
}
