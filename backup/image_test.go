//go:build image

package backup

import (
	"encoding/json"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// TestImage runs the built image named by BACKUP_IMAGE the way a host does:
// with its own Postgres programs and within the memory a run gets. It backs
// up a Postgres 17 and 18, checks that nobody wrote since, tests each backup,
// restores it over changed data, and restores the one of 17 into 18. Last, it
// runs SQL in both, with rows close to the biggest a run takes.
// scripts/check-backup-image.sh starts it.
func TestImage(t *testing.T) {
	image := os.Getenv("BACKUP_IMAGE")
	if image == "" {
		t.Fatal("set BACKUP_IMAGE")
	}
	ports := map[string]string{"17": "54917", "18": "54918"}
	const schema = `CREATE EXTENSION IF NOT EXISTS citext; CREATE TABLE t AS SELECT i, repeat(md5(i::text), 30) AS v FROM generate_series(1, 200000) i;
		ALTER TABLE t ADD PRIMARY KEY (i); CREATE INDEX ON t (md5(v)); CREATE TABLE names (name citext)`
	url := func(major string) string {
		return "postgres://postgres@127.0.0.1:" + ports[major] + "/postgres?sslmode=disable"
	}
	exe := func(t *testing.T, major, sql string) {
		t.Helper()
		conn, err := pgx.Connect(t.Context(), url(major))
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(t.Context())
		if _, err := conn.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	for major, port := range ports {
		name := "backup-image-check-" + major
		bin := "/usr/lib/postgresql/" + major + "/bin"
		out, err := exec.Command("docker", "run", "-d", "--rm", "--name", name, "--network", "host", "--entrypoint", "sh", image, "-c",
			`"$0/initdb" -D /tmp/data -U postgres -A trust -N >/dev/null && exec "$0/postgres" -D /tmp/data -p "$1" -c listen_addresses=127.0.0.1 -c unix_socket_directories=/tmp`,
			bin, port).CombinedOutput()
		if err != nil {
			t.Fatalf("start %s: %s", major, out)
		}
		t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run() })
		for try := 0; ; try++ {
			conn, err := pgx.Connect(t.Context(), url(major))
			if err == nil {
				conn.Close(t.Context())
				break
			}
			if try == 60 {
				t.Fatalf("Postgres %s did not start: %v", major, err)
			}
			time.Sleep(500 * time.Millisecond)
		}
		exe(t, major, schema)
	}

	w := newWorld(t, url("17"), "public")
	ca := filepath.Join(t.TempDir(), "ca.pem")
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: w.store.Certificate().Raw})
	if err := os.WriteFile(ca, cert, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(ca), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(t *testing.T, memory string) Result {
		t.Helper()
		args := []string{"run", "--rm", "--network", "host", "--memory", memory, "--memory-swap", memory, "-v", ca + ":/ca.pem:ro", "-e", "SSL_CERT_FILE=/ca.pem"}
		for k, v := range w.env {
			args = append(args, "-e", k+"="+v)
		}
		began := time.Now()
		out, _ := exec.Command("docker", append(args, image)...).CombinedOutput()
		res, err := ParseResult(strings.Split(strings.TrimSpace(string(out)), "\n"))
		if err != nil || !res.OK {
			t.Fatalf("%s: %s", w.env[EnvMode], out)
		}
		t.Logf("%s within %s: %s", w.env[EnvMode], memory, time.Since(began).Round(time.Millisecond))
		return res
	}
	names, _ := json.Marshal([]string{"public"})
	first := w.env
	for _, major := range []string{"17", "18"} {
		w.env = map[string]string{}
		for k, v := range first {
			w.env[k] = v
		}
		w.env[EnvDatabaseURL], w.env[EnvSchemas], w.env[EnvTimeoutSec] = url(major), string(names), "600"
		w.env[EnvMarks] = MarksTake
		backup := run(t, "96m")
		w.env = map[string]string{EnvMode: ModeCheck, EnvDatabaseURL: url(major), EnvSchemas: string(names), EnvTimeoutSec: "600", EnvMarks: backup.Marks, EnvRecipients: w.env[EnvRecipients]}
		run(t, "96m")
		w.reading(ModeTest, "d", backup, w.project)
		run(t, "160m")
		exe(t, major, `DELETE FROM t WHERE i > 5`)
		into := []string{major}
		if major == "17" {
			into = append(into, "18")
		}
		for _, target := range into {
			w.reading(ModeRestore, "d", backup, w.project)
			w.env[EnvDatabaseURL] = url(target)
			if res := run(t, "160m"); res.Rows != 200000 {
				t.Fatalf("%+v", res)
			}
		}
	}

	for _, major := range []string{"17", "18"} {
		q := Query{Kind: QueryTry, SQL: "select version(); delete from t; select repeat('x', 8000000) from generate_series(1, 60); select * from t"}
		api := newFakeAPI(t, q)
		w.env = map[string]string{EnvMode: ModeQuery, EnvDatabaseURL: url(major), EnvTimeoutSec: "90", EnvAPILink: api.URL + "/v1/sql-jobs/current", EnvAPIToken: testToken}
		run(t, "64m")
		a, err := ParseAnswer(api.raw, q)
		if err != nil || a.Reason != "" || !a.Privileged || a.Unguarded || len(a.Statements) != 4 || *a.Statements[1].Affected != 200000 || !strings.Contains(*a.Statements[0].Rows[0][0], "PostgreSQL "+major) {
			t.Fatalf("%v, %+v", err, a)
		}
		q = Query{Kind: QueryRead, SQL: "select count(*) from t"}
		api = newFakeAPI(t, q)
		w.env[EnvAPILink] = api.URL + "/v1/sql-jobs/current"
		run(t, "64m")
		if a, err = ParseAnswer(api.raw, q); err != nil || text(a.Statements[0].Rows) != "200000,;" {
			t.Fatalf("%v, %+v", err, a)
		}
	}
}
