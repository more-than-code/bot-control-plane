package backup

import (
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
)

// test proves that a backup can be restored: it loads it into a Postgres of
// its own and compares every table's rows with the manifest.
func (j job) test(ctx context.Context) (Result, error) {
	a, err := j.download(ctx)
	if err != nil {
		return Result{}, err
	}
	defer a.close()
	major := a.m.Server / 10000
	if !slices.Contains(majors, major) {
		return Result{}, failure{reason: ReasonVersion}
	}

	j.step("start")
	t := j.tools(a.m.Server)
	pg, err := startThrowaway(ctx, t, major)
	if err != nil {
		return Result{}, err
	}
	defer pg.stop()
	if err := pg.prepare(ctx, a.m); err != nil {
		return Result{}, err
	}

	j.step("load")
	db, err := openTarget(ctx, target{url: pg.url(pg.loader, pg.loader)})
	if err != nil {
		return Result{}, err
	}
	defer db.close()
	if err := a.load(ctx, db.conn.PgConn(), t); err != nil {
		return Result{}, err
	}
	j.step("compare")
	if err := db.harden(ctx); err != nil {
		return Result{}, err
	}
	if err := db.compare(ctx, a.m); err != nil {
		return Result{}, err
	}
	res := Result{Server: a.m.Server}
	res.count(a.m.Tables)
	return res, nil
}

// throwaway is a Postgres that only this program can reach: it listens on a
// socket in a private directory. The backup is loaded as a user without any
// right on the server, because loading runs the project's own code (the
// functions of its indexes and checks), and a superuser could start programs
// and read this one's key.
type throwaway struct {
	dir           string
	admin, loader string // user names; loader is also the database's name
	password      string
	cmd           *exec.Cmd
	exited        chan struct{}
}

// throwawaySettings keep it small. Nothing it writes has to survive.
var throwawaySettings = []string{
	"listen_addresses=", "max_connections=8", "shared_buffers=16MB", "work_mem=4MB", "maintenance_work_mem=16MB",
	"fsync=off", "synchronous_commit=off", "full_page_writes=off", "wal_level=minimal", "max_wal_senders=0", "max_wal_size=128MB",
	"autovacuum=off", "jit=off", "max_worker_processes=0", "max_parallel_workers=0", "logging_collector=off",
}

func startThrowaway(ctx context.Context, t tools, major int) (*throwaway, error) {
	bad := failure{reason: ReasonServer}
	dir, err := os.MkdirTemp("", "pg-") // 0700
	if err != nil {
		return nil, failure{reason: ReasonDisk}
	}
	// Names no backup can hold a role or a grant for.
	tag := strings.ToLower(rand.Text())
	p := &throwaway{dir: dir, admin: "admin_" + tag, loader: "loader_" + tag, password: rand.Text(), exited: make(chan struct{})}
	secret, data := filepath.Join(dir, "password"), filepath.Join(dir, "data")
	if err := os.WriteFile(secret, []byte(p.password), 0o600); err != nil {
		p.remove()
		return nil, failure{reason: ReasonDisk}
	}
	initdb := exec.CommandContext(ctx, t.dir+"/initdb", "-D", data, "-U", p.admin, "-A", "scram-sha-256", "--pwfile="+secret,
		"-N", "-E", "UTF8", "--locale=C.UTF-8")
	initdb.Env = t.env()
	if err := initdb.Run(); err != nil {
		p.remove()
		return nil, bad
	}
	args := []string{"-D", data, "-k", dir}
	settings := throwawaySettings
	if major >= 18 {
		settings = append(slices.Clone(settings), "io_method=sync")
	}
	for _, s := range settings {
		args = append(args, "-c", s)
	}
	p.cmd = exec.CommandContext(ctx, t.dir+"/postgres", args...)
	p.cmd.Env = t.env()
	p.cmd.Cancel = func() error { return p.cmd.Process.Signal(syscall.SIGQUIT) }
	p.cmd.WaitDelay = 5 * time.Second
	if err := p.cmd.Start(); err != nil {
		p.remove()
		return nil, bad
	}
	go func() { _ = p.cmd.Wait(); close(p.exited) }()
	for {
		conn, err := pgx.Connect(ctx, p.url(p.admin, "postgres"))
		if err == nil {
			_ = conn.Close(ctx)
			return p, nil
		}
		select {
		case <-p.exited:
			p.remove()
			return nil, bad
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (p *throwaway) url(user, db string) string {
	return "postgres://" + user + ":" + p.password + "@/" + db + "?sslmode=disable&host=" + url.QueryEscape(p.dir)
}

// prepare makes what a backup does not hold: the database, its roles, the
// schemas and the extensions.
func (p *throwaway) prepare(ctx context.Context, m Manifest) error {
	admin, err := pgx.Connect(ctx, p.url(p.admin, "postgres"))
	if err != nil {
		return failure{reason: ReasonServer}
	}
	defer admin.Close(context.WithoutCancel(ctx))
	// BYPASSRLS: the counts must see every row, as the backup's did.
	setup := []string{
		`CREATE ROLE ` + p.loader + ` LOGIN BYPASSRLS PASSWORD '` + p.password + `'`,
		`CREATE DATABASE ` + p.loader + ` OWNER ` + p.loader,
	}
	for _, r := range m.Roles {
		if strings.HasPrefix(r, "pg_") {
			continue // built in
		}
		// The loader is a member, as default privileges can be set only for
		// one's own roles.
		setup = append(setup, `CREATE ROLE `+quoteName(r), `GRANT `+quoteName(r)+` TO `+p.loader)
	}
	for _, sql := range setup {
		if _, err := admin.Exec(ctx, sql); err != nil {
			return dbFailure(err)
		}
	}
	db, err := pgx.Connect(ctx, p.url(p.admin, p.loader))
	if err != nil {
		return failure{reason: ReasonServer}
	}
	defer db.Close(context.WithoutCancel(ctx))
	for _, s := range m.Schemas {
		if s == "public" {
			continue // a new database has it
		}
		if _, err := db.Exec(ctx, `CREATE SCHEMA `+quoteName(s)+` AUTHORIZATION `+p.loader); err != nil {
			return dbFailure(err)
		}
	}
	return createExtensions(ctx, db, m)
}

func (p *throwaway) stop() {
	_ = p.cmd.Process.Signal(syscall.SIGQUIT)
	select {
	case <-p.exited:
	case <-time.After(10 * time.Second):
		_ = p.cmd.Process.Kill()
		<-p.exited
	}
	p.remove()
}

func (p *throwaway) remove() { _ = os.RemoveAll(p.dir) }
