package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/api"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/db"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Unprotect is `deploybot-server unprotect <organization-name>/<project-slug>`
// (api-v1 v1.103, docs/spec-protected-projects.md, "Ways back in"): the way to
// turn a project's protection off for an owner who lost every passkey. It
// needs a shell on the server's own host and works while the API is down: it
// opens the database with the API's own settings. It gives nobody a session.
func Unprotect(ctx context.Context, args []string) int {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	open := func(ctx context.Context, url string) (hostStore, error) { return db.Open(ctx, url) }
	return unprotect(ctx, args, os.Getenv, open, os.Stdout, os.Stderr)
}

// hostStore is the database, opened for one command.
type hostStore interface {
	store.Store
	Close()
}

func unprotect(ctx context.Context, args []string, getenv func(string) string, open func(context.Context, string) (hostStore, error), stdout, stderr io.Writer) int {
	fail := func(msg string) int {
		fmt.Fprintln(stderr, msg)
		return 1
	}
	if len(args) != 1 {
		return fail("usage: deploybot-server unprotect <organization-name>/<project-slug>")
	}
	org, slug, ok := strings.Cut(args[0], "/")
	if !ok || org == "" || slug == "" || strings.Contains(slug, "/") {
		return fail("usage: deploybot-server unprotect <organization-name>/<project-slug>")
	}
	getenv, err := openSettings(ctx, getenv, false, kmsClient, slog.Default())
	if err != nil {
		return fail("the server's settings could not be read: " + safeErr(err))
	}
	cfg, err := config.FromEnv(getenv, false)
	if err != nil {
		return fail("the server's settings could not be read: " + safeErr(err))
	}
	pool, err := open(ctx, cfg.DatabaseURL)
	if err != nil {
		return fail(safeErr(err))
	}
	defer pool.Close()
	log := slog.Default()
	// A mail setting that fails must not keep the owner out.
	sender, err := mailSender(cfg)
	if err != nil {
		log.Warn("no email is sent about this", "err", safeErr(err))
	}
	now := func() time.Time { return time.Now().UTC() }
	srv := &api.Server{
		Store: pool, Audit: audit.Writer{Store: pool, Log: log, Now: now}, ConsoleOrigin: cfg.ConsoleOrigin,
		Log: log, Now: now, Mail: sender,
	}
	switch err := srv.UnprotectFromHost(ctx, org, slug); {
	case errors.Is(err, store.ErrNotFound):
		return fail("no such project")
	case err != nil:
		return fail("protection was not changed: " + safeErr(err))
	}
	fmt.Fprintf(stdout, "protection is off for %s/%s\n", org, slug)
	return 0
}
