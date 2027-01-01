package db

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

const (
	peopleMigration     = "0078_personal_spaces.sql"
	peopleMigrationDown = "0078_personal_spaces.down.sql"
)

// dropPeopleSchema runs the 0078 down script on conn (already deploybot_owner)
// and forgets 0078, so Migrate applies it again. Tests that take an older
// migration down, whose tables 0078 changes, call it first. A database
// without 0078 is left as it is.
func dropPeopleSchema(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	var n int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema = 'app' AND table_name = 'org_adoption'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		return
	}
	body, err := migrations.FS.ReadFile(peopleMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0078 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+peopleMigration+`'`); err != nil {
		t.Fatal(err)
	}
}

// TestProjectMemberQueries: whoever reads app.project_members decides with
// roleCounts whose row counts (docs/spec-personal-spaces.md D1). A function
// that does not is listed here with its reason.
func TestProjectMemberQueries(t *testing.T) {
	excepted := map[string]string{
		"person":            "reads the row and its mark, and the kit's rule decides",
		"endRoles":          "deletes rows, whether they count or not",
		"insertRole":        "writes the row after endRoles",
		"UpdateMemberRole":  "writes after the kit's rule",
		"TransferOwnership": "writes after counts()",
		"AcceptInvite":      "writes after the kit's rule, and reads with roleCounts",
		"insertProject":     "writes the first owner, who is in the organization",
		"adoptJoin":         "finds the rows that do not count",
		"adoptMark":         "asks for anybody else at all",
		"HasOutsideRole":    "asks for the mark on any row, whether it counts or not",
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		set := token.NewFileSet()
		parsed, err := parser.ParseFile(set, file, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		check := func(name string, node ast.Node) {
			body := string(src[set.Position(node.Pos()).Offset:set.Position(node.End()).Offset])
			n := strings.Count(body, "app.project_members")
			if n == 0 {
				return
			}
			if _, ok := excepted[name]; ok {
				seen[name] = true
				return
			}
			if strings.Count(body, "roleCounts") < n {
				t.Errorf("%s: %s reads app.project_members %d times and asks roleCounts %d times", file, name, n, strings.Count(body, "roleCounts"))
			}
		}
		for _, decl := range parsed.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				check(d.Name.Name, d)
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if v, ok := spec.(*ast.ValueSpec); ok {
						check(v.Names[0].Name, v)
					}
				}
			}
		}
	}
	for name := range excepted {
		if !seen[name] {
			t.Errorf("%s is excepted and names the table no more", name)
		}
	}
}

// TestPersonalSpacesAsAPIRole: what deploybot_api may not write. That it can
// do the rest is proven by TestKitProjectContract, TestKitConvertContract and
// TestAdoptionListAgrees, which run as that role.
func TestPersonalSpacesAsAPIRole(t *testing.T) {
	ctx, d, api := reportStores(t)
	at := time.Now().UTC()
	u := dbUser(t, d, ctx, "role-"+newTag(), at)
	p := catalogProject(t, d, ctx, u.ID, "Role", "role-"+newTag(), at)
	for _, sql := range []string{
		`UPDATE app.project_members SET outside = true WHERE project_id = $1`,
		`UPDATE app.project_members SET project_id = project_id WHERE project_id = $1`,
		`UPDATE app.project_members SET user_id = user_id WHERE project_id = $1`,
		`INSERT INTO app.project_members (project_id, user_id, role, added_by, created_at, outside) SELECT $1, user_id, role, added_by, created_at, true FROM app.project_members LIMIT 1`,
		`DELETE FROM app.org_adoption WHERE org_id = $1`,
		`UPDATE app.org_adoption SET kind = kind WHERE org_id = $1`,
	} {
		var pg *pgconn.PgError
		if _, err := api.pool.Exec(ctx, sql, p.ID); !errors.As(err, &pg) || pg.Code != "42501" {
			t.Errorf("%s: %v, want permission denied", sql, err)
		}
	}
}
