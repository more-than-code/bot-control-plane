package mcp

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	changelog "github.com/more-than-code/bot-control-plane"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
	"github.com/more-than-code/bot-control-plane/mcp/internal/auth"
	"github.com/more-than-code/bot-control-plane/mcp/internal/tools"
)

// writeTimeout is the server-wide bound. /health, unauthenticated requests,
// and every tool except a long confirm stay on it. A confirm that is about
// to perform an image deploy or rollback, or whose budget is unknown, extends
// only that response to the budget plus writeTimeout, and never past
// mcpWriteTimeout. There is no in-flight cap: no number was approved.
const writeTimeout = 70 * time.Second

const mcpWriteTimeout = apiclient.MaxCallTimeout + 70*time.Second

// Run is the MCP server's former main. It takes no arguments and ignores
// ctx, as main did; args and ctx keep one signature with api.Run. It returns
// the process exit code.
func Run(_ context.Context, _ []string) int {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)
	cfg, err := configFrom(os.Getenv)
	if err != nil {
		logger.Error("config", "err", err)
		return 1
	}
	api, err := apiclient.New(cfg.APIURL, cfg.AllowInsecureHTTP)
	if err != nil {
		logger.Error("config", "err", err)
		return 1
	}
	if cfg.ConsoleOrigin == "" {
		logger.Warn("BOT_MCP_CONSOLE_ORIGIN is not set: tool results carry no console links")
	}
	api.SetConsoleOrigin(cfg.ConsoleOrigin)
	handler, err := newHandler(cfg, api, logger)
	if err != nil {
		logger.Error("config", "err", err)
		return 1
	}
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		// WriteTimeout stays short. A long confirm extends its own response.
		WriteTimeout: writeTimeout,
		IdleTimeout:  120 * time.Second,
		ErrorLog:     slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
	logger.Info("listening", "addr", cfg.Listen)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		logger.Error("server", "err", err)
		return 1
	}
	return 0
}

// newHandler serves health, protected-resource metadata, and the MCP endpoint.
// /mcp checks Host, then exchanges the caller token, before any MCP handling.
// The MCP handler is stateless: the SDK accepts protocol 2026-07-28 only in
// that mode, and this server keeps no session of its own.
func newHandler(cfg config, api *apiclient.Client, logger *slog.Logger) (http.Handler, error) {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	exchanger, err := auth.NewExchanger(cfg.APIURL, cfg.ClientSecret, logger)
	if err != nil {
		return nil, err
	}
	server := mcp.NewServer(&mcp.Implementation{
		Name: "bot-mcp-server",
		// The version is the newest CHANGELOG.md release (spec-update-awareness §2.3).
		Version: changelog.Version(),
	}, &mcp.ServerOptions{
		Logger:       logger,
		Capabilities: &mcp.ServerCapabilities{},
		Instructions: tools.Instructions(),
	})
	tools.Register(server, api)
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return server
	}, &mcp.StreamableHTTPOptions{
		Stateless:                    true,
		JSONResponse:                 true,
		Logger:                       logger,
		PropagateRequestCancellation: true,
		// hostCheck allows the public Host on this loopback listener.
		// The SDK check would reject it, so it is off.
		DisableLocalhostProtection: true,
	})

	checked, err := hostCheck(cfg.PublicOrigin, logger, exchanger.RequireDelegated(cfg.PublicOrigin, withWriteBudget(mcpHandler)))
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.Handle("GET /.well-known/oauth-protected-resource", auth.ProtectedResource(cfg.PublicOrigin, cfg.APIURL))
	mux.Handle("/mcp", withAccessLog(logger, checked))
	return mux, nil
}

// withWriteBudget lets a long confirm extend this response's write deadline.
// The deadline stays at the server WriteTimeout until that confirm asks.
func withWriteBudget(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fn := func(budget time.Duration) error {
			if budget <= 0 {
				return nil
			}
			limit := budget + writeTimeout
			if limit > mcpWriteTimeout {
				limit = mcpWriteTimeout
			}
			return http.NewResponseController(w).SetWriteDeadline(time.Now().Add(limit))
		}
		ctx := tools.WithWriteBudget(r.Context(), fn)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
