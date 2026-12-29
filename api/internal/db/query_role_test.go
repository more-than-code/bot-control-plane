package db

import (
	"context"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// queryRoleColumns reads the lists of api/migrations/deploybot_query.sql.example:
// the columns that role may read and the ones left out, by "schema.table".
func queryRoleColumns(t *testing.T) (granted, leftOut map[string][]string) {
	t.Helper()
	raw, err := os.ReadFile("../../migrations/deploybot_query.sql.example")
	if err != nil {
		t.Fatal(err)
	}
	granted, leftOut = map[string][]string{}, map[string][]string{}
	list := func(s string) []string {
		return regexp.MustCompile(`[a-z][a-z0-9_]*`).FindAllString(s, -1)
	}
	for _, m := range regexp.MustCompile(`GRANT SELECT \(([^)]*)\) ON ([a-z_.]+) TO`).FindAllStringSubmatch(string(raw), -1) {
		granted[m[2]] = append(granted[m[2]], list(m[1])...)
	}
	for _, m := range regexp.MustCompile(`(?m)^-- left out of ([a-z_.]+): (?:every column: )?(.*(?:\n--     .*)*)`).FindAllStringSubmatch(string(raw), -1) {
		leftOut[m[1]] = append(leftOut[m[1]], list(m[2])...)
	}
	return granted, leftOut
}

// The login through which an agent may read Deploybot's own database gets
// columns one by one (docs/spec-sql-runs.md). A new column belongs in one of
// the two lists: this test fails until somebody decides.
func TestQueryRoleClassifiesEveryColumn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, _ := openCopyTestDB(t, ctx)
	rows, err := d.pool.Query(ctx, `SELECT n.nspname || '.' || c.relname, a.attname::text FROM pg_attribute a
		JOIN pg_class c ON c.oid = a.attrelid JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname IN ('app', 'metrics') AND c.relkind IN ('r', 'p', 'v', 'm') AND a.attnum > 0 AND NOT a.attisdropped`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	inDB := map[string]bool{}
	for rows.Next() {
		var table, column string
		if err := rows.Scan(&table, &column); err != nil {
			t.Fatal(err)
		}
		inDB[table+"."+column] = true
	}
	if err := rows.Err(); err != nil || len(inDB) < 500 {
		t.Fatalf("read %d columns: %v", len(inDB), err)
	}
	granted, leftOut := queryRoleColumns(t)
	seen := map[string]int{}
	for _, list := range []map[string][]string{granted, leftOut} {
		for table, columns := range list {
			for _, c := range columns {
				seen[table+"."+c]++
			}
		}
	}
	for name := range inDB {
		if seen[name] != 1 {
			t.Errorf("%s is in %d lists of deploybot_query.sql.example, want one: grant it only when it can hold no secret, address or name of a person, or text somebody wrote", name, seen[name])
		}
	}
	for name := range seen {
		if !inDB[name] {
			t.Errorf("deploybot_query.sql.example names %s, which does not exist", name)
		}
	}
}

func TestQueryRoleReadsNoSecretColumn(t *testing.T) {
	granted, _ := queryRoleColumns(t)
	if len(granted) < 50 {
		t.Fatalf("%d tables granted", len(granted))
	}
	secret := regexp.MustCompile(`hash|nonce|cipher|sealed|token|password|secret|email$|address|remote|^(sql|body|parts|detail|details|log_tail|spec|cmdline|content|value|statements)$`)
	// Whether something is a secret, and the name of a sign-in method.
	fine := map[string]bool{"app.env_values.is_secret": true, "app.project_files.is_secret": true, "app.host_file_versions.secret": true, "app.oauth_clients.token_endpoint_auth_method": true}
	for table, columns := range granted {
		for _, c := range columns {
			name := table + "." + c
			if secret.MatchString(c) && !fine[name] && !(table == "app.ai_usage" && strings.HasSuffix(c, "_tokens")) {
				t.Errorf("%s is granted", name)
			}
		}
	}
}
