package db

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"
)

// TestOpenPoolLimits checks the pool Open builds: the kit's limits, the
// pool_* settings in the URL over them, the session settings, and the one
// warning when the pool may open more connections than Postgres allows.
func TestOpenPoolLimits(t *testing.T) {
	base := os.Getenv("DEPLOYBOT_TEST_API_DATABASE_URL")
	if base == "" {
		t.Skip()
	}
	ctx := context.Background()
	open := func(t *testing.T, settings string) (*DB, string) {
		t.Helper()
		url := base
		if settings != "" {
			sep := "?"
			if strings.Contains(url, "?") {
				sep = "&"
			}
			url += sep + settings
		}
		var logs bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
		defer slog.SetDefault(prev)
		d, err := Open(ctx, url)
		if err != nil {
			t.Fatal("connect failed")
		}
		t.Cleanup(d.Close)
		return d, logs.String()
	}

	d, logs := open(t, "")
	cfg := d.pool.Config()
	if cfg.MaxConns != 4 || cfg.MaxConnIdleTime != 30*time.Second || cfg.MaxConnLifetime != 5*time.Minute {
		t.Errorf("limits: max %d, idle %s, lifetime %s", cfg.MaxConns, cfg.MaxConnIdleTime, cfg.MaxConnLifetime)
	}
	if logs != "" {
		t.Errorf("a pool that fits logged %q", logs)
	}
	var zone, jit string
	if err := d.pool.QueryRow(ctx, `SELECT current_setting('timezone'), current_setting('jit')`).Scan(&zone, &jit); err != nil {
		t.Fatal(err)
	}
	if zone != "UTC" || jit != "off" {
		t.Errorf("timezone %q, jit %q", zone, jit)
	}

	d, logs = open(t, "pool_max_conns=100000")
	if got := d.pool.Config().MaxConns; got != 100000 {
		t.Errorf("pool_max_conns in the URL: max %d", got)
	}
	if strings.Count(logs, "level=WARN") != 1 || !strings.Contains(logs, "the database pool may open 100000 connections") || strings.Contains(logs, "://") {
		t.Errorf("a pool over the limit logged %q", logs)
	}
}
