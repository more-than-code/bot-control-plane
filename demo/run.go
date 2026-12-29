// Package demo is the public demo (docs/spec-public-demo.md): a small app where
// a visitor without an account gets one of twelve seats for 10 minutes and
// deploys our own sample app with Deploybot. It is a client of the hosted MCP
// server, like any AI agent, and holds no database address and no other
// Deploybot secret. Settings and routes: demo/README.md.
package demo

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/more-than-code/product-kit/server/guardrail"
)

// accountEvery is how often the demo looks whether its account is signed in.
const accountEvery = 15 * time.Second

// Run is `deploybot-server demo`. It takes no arguments and returns the exit
// code. consoleFiles is the console's build.
func Run(ctx context.Context, args []string, consoleFiles fs.FS) int {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if len(args) != 0 {
		log.Error("demo takes no arguments")
		return 2
	}
	cfg, err := configFrom(os.Getenv)
	if err != nil {
		log.Error("config", "err", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := serve(ctx, cfg, consoleFiles, log); err != nil {
		log.Error("server", "err", err)
		return 1
	}
	return 0
}

func serve(ctx context.Context, cfg config, consoleFiles fs.FS, log *slog.Logger) error {
	g, err := openGrant(cfg, log)
	if err != nil {
		return err
	}
	bot := newDeploybot(cfg, g)
	p := newPool(cfg, bot, liveTiming, log)
	human := newTurnstile(cfg).human
	kept, err := newHandover(cfg, log)
	if err != nil {
		return err
	}
	budget, err := guardrail.NewBudget(cfg.ChatDay)
	if err != nil {
		return err
	}
	kept.use(budget, cfg.ChatDay)
	chat, asks, err := newChats(cfg, human, budget, kept.chats(), log)
	if err != nil {
		return err
	}
	server := newMachine(bot, liveMachineTiming, p.visited, log)
	var view *console
	if cfg.Console {
		p.project = bot.projectID
		view = newConsole(cfg, p, g, consoleFiles, server, newReadings(bot, readingsFor))
	}
	joined := make(chan struct{}, 1)
	srv, err := newServer(cfg, p, g, human, func() {
		select {
		case joined <- struct{}{}:
		default:
		}
	}, chat, asks, view, server, log)
	if err != nil {
		return err
	}
	if !g.signedIn() {
		log.Warn("the demo account is not signed in; open /demo/connect on the demo's address")
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	working := make(chan struct{})
	go func() {
		defer close(working)
		work(ctx, g, bot, p, server, joined, log)
	}()
	go kept.watch(ctx)

	web := &http.Server{
		Addr: cfg.Listen, Handler: srv.handler(),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 120 * time.Second,
		ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelError),
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		end, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = web.Shutdown(end)
	}()
	log.Info("listening", "addr", cfg.Listen, "open", cfg.Open, "chat", chat.On(), "ask", asks.On(), "console", view != nil)
	err = web.ListenAndServe()
	stop()
	<-stopped
	<-working
	kept.close()
	if !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// work runs the seats, reads the demo's server and watches the account until
// ctx ends. It returns only when all have stopped: a token renewal that is under way has spent the old
// refresh token, and the grant is lost if the new one is not saved.
func work(ctx context.Context, g *grant, bot *deploybot, p *pool, m *machine, joined <-chan struct{}, log *slog.Logger) {
	var wg sync.WaitGroup
	wg.Go(func() { p.run(ctx) })
	wg.Go(func() { m.run(ctx) })
	wg.Go(func() { watchAccount(ctx, g, bot, p, joined, log) })
	wg.Wait()
}

// watchAccount opens the pool while the demo account is signed in and is the
// right one, and shuts it when the grant is gone.
func watchAccount(ctx context.Context, g *grant, bot *deploybot, p *pool, joined <-chan struct{}, log *slog.Logger) {
	ready := 0 // the sign-in that passed the check
	for {
		now := g.signIn()
		if ready != 0 && now != ready {
			p.setReady(false)
			bot.forgetAccount()
			ready = 0
		}
		if now != 0 && ready == 0 {
			check, cancel := context.WithTimeout(ctx, readTimeout)
			err := bot.checkAccount(check)
			cancel()
			switch {
			case err == nil:
				ready = now
				p.setReady(true)
				log.Info("the demo account is signed in; resetting every seat")
			case errors.Is(err, errAccount):
				log.Error("the account that signed in is not the demo account; signing it out", "err", err)
				out, cancel := context.WithTimeout(ctx, readTimeout)
				g.revoke(out)
				cancel()
				bot.forgetAccount()
			case ctx.Err() == nil && !errors.Is(err, errNoGrant):
				log.Warn("the demo account could not be checked yet", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-joined:
		case <-time.After(accountEvery):
		}
	}
}
