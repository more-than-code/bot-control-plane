// Package db is the Postgres implementation of store.Store.
// Queries are parameterized. Token columns hold SHA-256 digests only.
package db

import (
	"context"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/pgdb"
)

// DB is a pgx pool bound to store.Store.
type DB struct {
	pool   *pgxpool.Pool
	charts chan struct{} // holds one entry per running chart query, see chartReads
}

var _ store.Store = (*DB)(nil)

// Open connects and pings. It does not run migrations. The pool has the kit's
// limits, which pool_* settings in databaseURL override. A pool that may open
// more connections than its role or the server allows logs one warning.
func Open(ctx context.Context, databaseURL string) (*DB, error) {
	cfg, err := pgdb.PoolConfig(databaseURL, pgdb.PoolOptions{})
	if err != nil {
		return nil, errors.New("database config rejected")
	}
	cfg.ConnConfig.RuntimeParams["timezone"] = "UTC"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, errors.New("database connection failed")
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, errors.New("database connection failed")
	}
	if warning, err := pgdb.Check(ctx, pool); err != nil {
		slog.Default().Warn("database connection limits not checked", "err", scrub(err))
	} else if warning != "" {
		slog.Default().Warn(warning)
	}
	return &DB{pool: pool, charts: make(chan struct{}, chartReads)}, nil
}

// Close releases the pool.
func (d *DB) Close() { d.pool.Close() }

func isUnique(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

func isFK(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23503"
}

func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return store.ErrNotFound
	}
	if isUnique(err) {
		return store.ErrConflict
	}
	if isFK(err) {
		return store.ErrNotFound
	}
	return fmt.Errorf("database: %w", scrub(err))
}

func scrub(err error) error {
	if err == nil {
		return nil
	}
	if strings.Contains(err.Error(), "://") {
		return errors.New("database error")
	}
	return err
}

type queryer interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func exec(ctx context.Context, q queryer, sql string, args ...any) error {
	_, err := q.Exec(ctx, sql, args...)
	return err
}

func optTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return *t
}

func optString(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

// optID is a nullable uuid parameter: nil, or the text form.
func optID(id *uuid.UUID) any {
	if id == nil {
		return nil
	}
	return id.String()
}
