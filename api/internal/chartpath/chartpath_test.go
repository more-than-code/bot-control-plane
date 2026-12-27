//go:build chartpath

// Package chartpath checks a host's charts the whole way: readings sent over
// the agent socket at a real host's rate, stored in Postgres, read back by the
// console's own code and drawn on the host page (console/tests/chart-path.e2e.ts).
// Every chart must show data in every time range.
//
// It is the `charts` check of the path map: it runs only when a change touches
// a file on that way, so it has its own build tag and `go test ./...` leaves it
// out. Run it with `bash scripts/gates.sh charts`.
package chartpath

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/agentws"
	"github.com/more-than-code/bot-control-plane/api/internal/api"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/auth"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/db"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/internal/testuser"
)

const (
	// interval is how often an agent samples.
	interval = 10 * time.Second
	// maxSamples is the most samples the server takes in one frame.
	maxSamples = 5000
	week       = 7 * 24 * time.Hour
)

// host is one enrolled machine and the readings it has.
type host struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	// Full: the readings cover the longest range, so its charts have no gaps.
	Full bool `json:"full"`

	disk   string
	since  time.Duration
	credID uuid.UUID
	cred   string
}

func TestHostChartsShowDataInEveryRange(t *testing.T) {
	ctx := context.Background()
	admin, st := open(t)

	// The hub counts frames per second; a week of readings arrives in
	// seconds, so its clock moves on with every frame.
	var ahead atomic.Int64
	hubNow := func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := agentws.New(st, audit.Writer{Store: st, Log: log, Now: hubNow}, log, hubNow)
	socket := httptest.NewServer(hub)
	defer socket.Close()
	defer hub.CloseAll()
	srv := &api.Server{
		Store: st, Auth: auth.New(st, config.Config{}, time.Now), Hub: hub,
		Audit: audit.Writer{Store: st, Log: log, Now: time.Now}, Log: log, Now: time.Now,
	}
	web := httptest.NewServer(srv.Handler())
	defer web.Close()

	tag := uuid.NewString()[:8]
	owner, err := testuser.Google(ctx, st, testuser.Person{Subject: "charts-" + tag, Email: "charts-" + tag + "@example.com", Name: "Charts", At: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	hosts := []*host{
		{Name: "week-" + tag, Full: true, disk: "sda", since: week + time.Hour},
		// An OpenVZ container that joined an hour ago (DD 4ggu).
		{Name: "openvz-" + tag, disk: "ploop28171", since: time.Hour},
	}
	now := time.Now().UTC()
	for _, h := range hosts {
		enroll(t, st, owner.ID, h)
		t.Cleanup(func() { forget(t, admin, h.ID) })
		conn := connect(t, socket.URL, h)
		if !h.Full {
			// The server refuses a batch with a disk name it does not know;
			// the readings after it must still arrive.
			bad := []string{sample("diskio", now, `"name":"ploop28171p1"`, `"read_bytes":1,"write_bytes":1`)}
			write(t, conn, frame(uuid.New(), bad))
		}
		send(t, conn, h, now, func() { ahead.Add(int64(time.Second)) })
	}

	plain, hash, err := secret.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateSession(ctx, owner.ID, hash, "console", time.Now().Add(time.Hour), time.Now()); err != nil {
		t.Fatal(err)
	}
	list, err := json.Marshal(hosts)
	if err != nil {
		t.Fatal(err)
	}
	page := exec.Command("node", "--import", "./tests/register.mjs", "--test", "--test-reporter=spec", "tests/chart-path.e2e.ts")
	page.Dir = "../../../console"
	page.Env = append(os.Environ(), "CHART_API="+web.URL, "CHART_TOKEN="+plain, "CHART_HOSTS="+string(list))
	out, err := page.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Errorf("the host page's charts: %v", err)
	}
}

// open migrates the test database and returns a connection that may delete
// from it and the store as the API has it at run time.
func open(t *testing.T) (*pgx.Conn, *db.DB) {
	t.Helper()
	url, apiURL := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL"), os.Getenv("DEPLOYBOT_TEST_API_DATABASE_URL")
	if url == "" || apiURL == "" {
		t.Fatal("DEPLOYBOT_TEST_DATABASE_URL and DEPLOYBOT_TEST_API_DATABASE_URL are not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	admin, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	var name string
	if err := admin.QueryRow(ctx, `SELECT current_database()`).Scan(&name); err != nil || (name != "deploybot_test" && !strings.HasPrefix(name, "deploybot_test_")) {
		t.Fatal("refusing a database that is not deploybot_test or deploybot_test_*")
	}
	if err := db.Migrate(ctx, url); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	st, err := db.Open(ctx, apiURL)
	if err != nil {
		t.Fatal("api login connect failed")
	}
	t.Cleanup(st.Close)
	return admin, st
}

func enroll(t *testing.T, st store.Store, owner uuid.UUID, h *host) {
	t.Helper()
	ctx, now := context.Background(), time.Now()
	orgs, err := st.ListUserOrgs(ctx, owner)
	if err != nil || len(orgs) != 1 {
		t.Fatalf("%d orgs, %v", len(orgs), err)
	}
	_, join, err := secret.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateJoinToken(ctx, orgs[0].ID, join, nil, nil, owner, now.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}
	cred, hash, err := secret.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	h.cred, h.credID = cred, uuid.New()
	got, err := st.ConsumeJoinToken(ctx, join, store.EnrollInput{Name: h.Name, NodeType: "workstation", OS: "linux", Arch: "amd64", AlwaysOn: true, AgentVersion: "0.2.27"}, h.credID, hash, now)
	if err != nil {
		t.Fatal(err)
	}
	h.ID = got.ID
}

// forget deletes the host's readings: a week of them would slow the other
// tests that use this database.
func forget(t *testing.T, admin *pgx.Conn, id uuid.UUID) {
	for _, table := range []string{"host_cpu", "host_mem", "host_disk", "host_diskio", "host_net", "host_system", "host_temp", "ingest_batches"} {
		if _, err := admin.Exec(context.Background(), `DELETE FROM metrics.`+table+` WHERE host_id = $1`, id); err != nil {
			t.Errorf("delete the readings in %s: %v", table, err)
		}
	}
}

func connect(t *testing.T, url string, h *host) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(url, "http"), &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + h.cred}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.CloseNow() })
	write(t, c, fmt.Sprintf(`{"v":1,"type":"hello","host_id":%q,"credential_id":%q,"agent_version":"0.2.27","os":"linux","arch":"amd64","services":[]}`, h.ID, h.credID))
	if err := waitFor(c, "hello_ok", ""); err != nil {
		t.Fatal(err)
	}
	return c
}

// send sends a reading of every measurement at each interval from since ago
// until now, in frames as large as the server takes, each after the one before
// it is acked.
func send(t *testing.T, c *websocket.Conn, h *host, now time.Time, sent func()) {
	t.Helper()
	var batch []string
	flush := func() bool {
		id := uuid.New()
		write(t, c, frame(id, batch))
		if err := waitFor(c, "metrics_ack", id.String()); err != nil {
			t.Errorf("readings of %s: %v", h.Name, err)
			return false
		}
		sent()
		batch = batch[:0]
		return true
	}
	// An agent's timer runs a little late, never the same twice.
	start := now.Add(-h.since).Truncate(interval).Add(4 * time.Second)
	for i := 0; ; i++ {
		at := start.Add(time.Duration(i)*interval + time.Duration(i*37%200)*time.Millisecond)
		if at.After(now) {
			break
		}
		readings := h.readings(i, at)
		if len(batch)+len(readings) > maxSamples && !flush() {
			return
		}
		batch = append(batch, readings...)
	}
	flush()
}

// readings is what the agent's collector sends for one sample.
func (h *host) readings(i int, at time.Time) []string {
	wave := math.Sin(float64(i) / 300)
	used := 40 + 10*wave
	return []string{
		sample("cpu", at, `"cpu":"cpu-total"`, fmt.Sprintf(`"usage_user":%.2f,"usage_system":2.5,"usage_idle":%.2f,"usage_iowait":0.5`, 20+5*wave, 77-5*wave)),
		sample("mem", at, ``, fmt.Sprintf(`"total":8000000000,"available":4000000000,"used":4000000000,"used_percent":%.2f`, used)),
		sample("disk", at, `"path":"/","fstype":"ext4"`, fmt.Sprintf(`"total":100000000000,"used":40000000000,"free":60000000000,"used_percent":%.2f`, used)),
		sample("diskio", at, `"name":"`+h.disk+`"`, fmt.Sprintf(`"read_bytes":%d,"write_bytes":%d`, i*40960, i*81920)),
		sample("net", at, `"interface":"eth0"`, fmt.Sprintf(`"bytes_recv":%d,"bytes_sent":%d`, i*20000, i*10000)),
		sample("system", at, ``, fmt.Sprintf(`"load1":%.2f,"load5":0.4,"load15":0.3,"uptime":%d,"n_cpus":4`, 0.5+0.2*wave, i*10)),
		sample("temp", at, `"sensor":"cpu"`, fmt.Sprintf(`"celsius":%.1f`, 50+5*wave)),
	}
}

func sample(m string, at time.Time, tags, fields string) string {
	return fmt.Sprintf(`{"m":%q,"t":%q,"tags":{%s},"f":{%s}}`, m, at.Format(time.RFC3339Nano), tags, fields)
}

func frame(id uuid.UUID, samples []string) string {
	return fmt.Sprintf(`{"v":1,"type":"metrics","batch_id":%q,"samples":[%s]}`, id, strings.Join(samples, ","))
}

func write(t *testing.T, c *websocket.Conn, text string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, []byte(text)); err != nil {
		t.Fatal(err)
	}
}

// waitFor reads frames until one of this type (and batch) arrives.
func waitFor(c *websocket.Conn, kind, batch string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for {
		_, raw, err := c.Read(ctx)
		if err != nil {
			return fmt.Errorf("no %s from the server: %w", kind, err)
		}
		var f struct {
			Type    string `json:"type"`
			BatchID string `json:"batch_id"`
		}
		if json.Unmarshal(raw, &f) == nil && f.Type == kind && f.BatchID == batch {
			return nil
		}
	}
}
