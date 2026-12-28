package db

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

// The view-only token for one project (oauth-v1 v1.7, migration 0079).

const (
	projectViewMigration     = "0079_project_view_sessions.sql"
	projectViewMigrationDown = "0079_project_view_sessions.down.sql"
)

func TestProjectViewMigrationText(t *testing.T) {
	if !numberedSQL(projectViewMigration) || numberedSQL(projectViewMigrationDown) {
		t.Fatal("0079 numbering")
	}
	body, err := migrations.FS.ReadFile(projectViewMigration)
	if err != nil {
		t.Fatal(err)
	}
	if stmts := splitSQL(string(body)); len(stmts) != 5 {
		t.Fatalf("0079 splits into %d statements, want 5", len(stmts))
	}
}

// viewSubject is a client's live MCP session of a new user with a project.
func viewSubject(t *testing.T, d *DB, ctx context.Context, at time.Time) (subject []byte, clientID string, project store.Project, grant uuid.UUID) {
	t.Helper()
	tag := strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	u := catalogUser(t, d, ctx, "view-"+tag, at)
	project = catalogProject(t, d, ctx, u.ID, "View", "view"+tag, at)
	clientID = "client-" + tag
	if err := d.PutOAuthClient(ctx, store.OAuthClient{ID: clientID, Name: "Demo", RedirectURIs: []string{}, GrantTypes: []string{}, ResponseTypes: []string{"code"},
		AuthMethod: "none", Kind: store.ClientPublic, CreatedAt: at}); err != nil {
		t.Fatal(err)
	}
	grant = uuid.New()
	if _, err := d.pool.Exec(ctx, `INSERT INTO app.oauth_grants (id, user_id, client_id, resource, kind, created_at) VALUES ($1::uuid, $2::uuid, $3, 'mcp', 'oauth', $4)`,
		grant.String(), u.ID.String(), clientID, at); err != nil {
		t.Fatal(err)
	}
	_, subject, _ = secret.NewToken()
	if _, err := d.CreateBoundSession(ctx, store.BoundSession{UserID: u.ID, TokenHash: subject, Kind: store.KindMCPAccess, Audience: "mcp",
		ExpiresAt: at.Add(time.Hour), At: at, GrantID: &grant, ClientID: clientID}); err != nil {
		t.Fatal(err)
	}
	return subject, clientID, project, grant
}

func TestProjectViewSessions(t *testing.T) {
	ctx, d, api := reportStores(t)
	at := time.Now().UTC().Truncate(time.Microsecond)
	subject, clientID, project, grant := viewSubject(t, d, ctx, at)
	issue := func(change func(*store.IssueProjectView)) (string, store.Session, error) {
		plain, _, _ := secret.NewToken()
		in := store.IssueProjectView{SubjectHash: subject, TokenHash: secret.ProjectViewHash(plain), ClientID: clientID, ProjectID: project.ID,
			Audience: "api", SubjectAudience: "mcp", ExpiresAt: at.Add(5 * time.Minute), At: at}
		if change != nil {
			change(&in)
		}
		// The API's own role runs the code.
		sess, err := api.IssueProjectView(ctx, in)
		return plain, sess, err
	}
	plain, sess, err := issue(nil)
	if err != nil || sess.Kind != store.KindProjectView || sess.ProjectID == nil || *sess.ProjectID != project.ID || sess.ClientID != clientID {
		t.Fatalf("issue %+v %v", sess, err)
	}
	got, _, err := api.GetSession(ctx, secret.ProjectViewHash(plain), at)
	if err != nil || got.ID != sess.ID || got.ProjectID == nil || *got.ProjectID != project.ID {
		t.Fatalf("read %+v %v", got, err)
	}
	for _, bare := range []string{plain, "project_view:" + plain} {
		if _, _, err := api.GetSession(ctx, secret.Hash(bare), at); !errors.Is(err, store.ErrUnauthorized) {
			t.Fatalf("the bare hash: %v", err)
		}
	}
	for name, change := range map[string]func(*store.IssueProjectView){
		"another client": func(in *store.IssueProjectView) { in.ClientID = "someone-else" },
		"other audience": func(in *store.IssueProjectView) { in.SubjectAudience = "api" },
		"a view token":   func(in *store.IssueProjectView) { in.SubjectHash = secret.ProjectViewHash(plain) },
		"expired":        func(in *store.IssueProjectView) { in.At = at.Add(2 * time.Hour) },
	} {
		if _, _, err := issue(change); !errors.Is(err, store.ErrUnauthorized) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, err := issue(func(in *store.IssueProjectView) { in.ClientID = "" }); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("no client: %v", err)
	}
	// The kind and the project belong together.
	for name, in := range map[string]store.BoundSession{
		"view without a project": {Kind: store.KindProjectView},
		"another kind with one":  {Kind: store.KindDelegated, ProjectID: &project.ID},
	} {
		_, in.TokenHash, _ = secret.NewToken()
		in.UserID, in.At, in.ExpiresAt = sess.UserID, at, at.Add(time.Minute)
		if _, err := d.CreateBoundSession(ctx, in); err == nil {
			t.Errorf("%s was stored", name)
		}
	}
	if err := d.RevokeUserGrant(ctx, sess.UserID, grant, at); err != nil {
		t.Fatal(err)
	}
	if _, _, err := api.GetSession(ctx, secret.ProjectViewHash(plain), at); !errors.Is(err, store.ErrUnauthorized) {
		t.Fatalf("after the grant ended: %v", err)
	}
	if _, _, err := issue(nil); !errors.Is(err, store.ErrUnauthorized) {
		t.Fatalf("exchange after the grant ended: %v", err)
	}
}

// TestProjectViewMigration runs 0079 up, down and up again on a test database.
func TestProjectViewMigration(t *testing.T) {
	ctx, d, _ := reportStores(t)
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	t.Cleanup(func() {
		if err := Migrate(context.Background(), url); err != nil {
			t.Errorf("restore 0079: %v", err)
		}
	})
	at := time.Now().UTC().Truncate(time.Microsecond)
	subject, clientID, project, _ := viewSubject(t, d, ctx, at)
	_, hash, _ := secret.NewToken()
	in := store.IssueProjectView{SubjectHash: subject, TokenHash: hash, ClientID: clientID, ProjectID: project.ID, Audience: "api", SubjectAudience: "mcp", ExpiresAt: at.Add(5 * time.Minute), At: at}
	if _, err := d.IssueProjectView(ctx, in); err != nil {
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
	body, err := migrations.FS.ReadFile(projectViewMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0079 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+projectViewMigration+`'`); err != nil {
		t.Fatal(err)
	}
	var columns, views, subjects int
	if err := conn.QueryRow(ctx, `
SELECT (SELECT count(*)::int FROM information_schema.columns WHERE table_schema = 'app' AND table_name = 'sessions' AND column_name = 'project_id'),
       (SELECT count(*)::int FROM app.sessions WHERE kind = 'project_view'),
       (SELECT count(*)::int FROM app.sessions WHERE token_hash = $1)
`, subject).Scan(&columns, &views, &subjects); err != nil || columns != 0 || views != 0 || subjects != 1 {
		t.Fatalf("after down: %d %d %d %v", columns, views, subjects, err)
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("up again: %v", err)
	}
	if _, err := d.IssueProjectView(ctx, in); err != nil {
		t.Fatalf("after up again: %v", err)
	}
}
