package db

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/internal/testuser"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

// The language of the emails to a person (api-v1 v1.106, migration 0066).

const (
	languageMigration = "0066_user_language.sql"
	languageDown      = "0066_user_language.down.sql"
)

func TestLanguageMigrationText(t *testing.T) {
	if !numberedSQL(languageMigration) || numberedSQL(languageDown) {
		t.Fatal("0066 numbering")
	}
	body, err := migrations.FS.ReadFile(languageMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	if stmts := splitSQL(string(body)); len(stmts) != 1 {
		t.Fatalf("0066 splits into %d statements, want 1", len(stmts))
	}
	for _, language := range store.Languages {
		if !strings.Contains(string(body), "'"+language+"'") {
			t.Fatalf("the check leaves out %s", language)
		}
	}
	down, err := migrations.FS.ReadFile(languageDown)
	if err != nil || !strings.Contains(string(down), "DELETE FROM app.schema_migrations WHERE name = '"+languageMigration+"'") {
		t.Fatalf("down script %v", err)
	}
}

// TestLanguageMigration runs 0066 up, down, and up again on a test database.
func TestLanguageMigration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, url := openCopyTestDB(t, ctx)
	column := func() (n int) {
		t.Helper()
		if err := d.pool.QueryRow(ctx, `
SELECT count(*)::int FROM information_schema.columns
WHERE table_schema = 'app' AND table_name = 'users' AND column_name = 'language'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	restore := func(ctx context.Context) error {
		if _, err := d.pool.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = $1`, languageMigration); err != nil {
			return err
		}
		return Migrate(ctx, url)
	}
	if column() != 1 {
		t.Fatal("0066 not applied")
	}
	u, err := testuser.Google(ctx, d, testuser.Person{Subject: uuid.NewString(), Email: uuid.NewString() + "@example.com", Name: "x", At: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SetUserLanguage(ctx, u.ID, "xx"); err == nil {
		t.Fatal("the check took an unknown language")
	}
	if err := d.SetUserLanguage(ctx, u.ID, store.LanguageTraditional); err != nil {
		t.Fatal(err)
	}
	down, err := migrations.FS.ReadFile(languageDown)
	if err != nil {
		t.Fatal(err)
	}
	restored := false
	t.Cleanup(func() {
		if restored {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if err := restore(ctx); err != nil {
			t.Error(err)
		}
	})
	if _, err := d.pool.Exec(ctx, "SET ROLE deploybot_owner;\n"+string(down)+"\nRESET ROLE;"); err != nil {
		t.Fatalf("down: %v", err)
	}
	if column() != 0 {
		t.Fatal("down left the column")
	}
	if err := restore(ctx); err != nil {
		t.Fatalf("up again: %v", err)
	}
	restored = true
	if got, err := d.UserLanguage(ctx, u.ID); err != nil || got != "" {
		t.Fatalf("not known after up again: %q %v", got, err)
	}
}

func TestParityLanguage(t *testing.T) {
	runParity(t, checkLanguage)
}

func checkLanguage(p parity) {
	t := p.t
	u := p.user("la")
	want := func(language string) {
		t.Helper()
		got, err := p.st.UserLanguage(p.ctx, u.ID)
		if err != nil || got != language {
			t.Fatalf("language %q %v, want %q", got, err, language)
		}
	}
	want("")
	org, err := p.st.CreateOrg(p.ctx, u.ID, "Lang", "lang-"+p.tag, "", p.at)
	if err != nil {
		t.Fatal(err)
	}
	for _, language := range store.Languages {
		if err := p.st.SetUserLanguage(p.ctx, u.ID, language); err != nil {
			t.Fatal(err)
		}
		want(language)
		got, err := p.st.ListProblemRecipients(p.ctx, []uuid.UUID{org.ID})
		if err != nil || len(got) != 1 || got[0].Language != language {
			t.Fatalf("recipients %+v %v", got, err)
		}
	}
	if err := p.st.SetUserLanguage(p.ctx, uuid.New(), "en"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown user %v", err)
	}
	if _, err := p.st.UserLanguage(p.ctx, uuid.New()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown user %v", err)
	}
}

// TestLanguageAsAPIRole runs the same store code as deploybot_api: the test
// login owns the tables, so it would not notice a missing grant.
func TestLanguageAsAPIRole(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	openCopyTestDB(t, ctx)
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
	checkLanguage(parity{t: t, st: api, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]})
}
