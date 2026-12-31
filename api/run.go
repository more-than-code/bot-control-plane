package api

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	changelog "github.com/more-than-code/bot-control-plane"
	"github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/agentrelease"
	"github.com/more-than-code/bot-control-plane/api/internal/agentws"
	"github.com/more-than-code/bot-control-plane/api/internal/api"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/auth"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/consoleui"
	"github.com/more-than-code/bot-control-plane/api/internal/db"
	"github.com/more-than-code/bot-control-plane/api/internal/github"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/registry"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/humancheck"
	"github.com/more-than-code/product-kit/server/mail"
	"github.com/more-than-code/product-kit/server/settings"
)

type deps struct {
	open    func(context.Context, string) (*db.DB, error)
	migrate func(ctx context.Context, url, orgMappingFile string) error
	serve   func(addr string, h http.Handler, stop func()) error
}

// ConsoleFiles is the console's build, for the public demo, which shows a
// visitor their own project in it.
func ConsoleFiles() fs.FS { return consoleui.Files() }

// Run is the API server's former main. args are the arguments after the
// program name or subcommand. It returns the process exit code.
func Run(ctx context.Context, args []string) int {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	slog.SetDefault(log)
	err := run(ctx, args, os.Getenv, deps{
		open:    db.Open,
		migrate: migrate,
		serve:   serve,
	})
	if err != nil {
		log.Error("startup failed", "err", safeErr(err))
		return 1
	}
	return 0
}

// migrate reads BOT_API_ORG_MAPPING_FILE (unset, "none" for the default
// rule, or a mapping file), then applies the embedded migrations.
func migrate(ctx context.Context, url, orgMappingFile string) error {
	orgs, err := orgSource(orgMappingFile)
	if err != nil {
		return err
	}
	return db.MigrateWith(ctx, url, orgs)
}

func orgSource(orgMappingFile string) (db.OrgSource, error) {
	switch orgMappingFile {
	case "":
		return db.OrgSource{}, nil
	case "none":
		return db.OrgSource{Chosen: true}, nil
	}
	m, err := db.LoadOrgMapping(orgMappingFile)
	if err != nil {
		return db.OrgSource{}, err
	}
	return db.OrgSource{Chosen: true, Mapping: m}, nil
}

func run(ctx context.Context, args []string, getenv func(string) string, d deps) error {
	migrateOnly := false
	for _, arg := range args {
		if arg != "--migrate" {
			return errors.New("unknown argument")
		}
		migrateOnly = true
	}
	fileEnv := getenv
	getenv, err := openSettings(ctx, fileEnv, migrateOnly, kmsClient, slog.Default())
	if err != nil {
		return err
	}
	cfg, err := config.FromEnv(getenv, migrateOnly)
	if err != nil {
		return err
	}
	if migrateOnly {
		return d.migrate(ctx, cfg.MigrateDatabaseURL, cfg.OrgMappingFile)
	}
	// Kept before the steps below read secret files into cfg: the Server
	// settings page shows what the host set.
	hostCfg := cfg
	if old := config.RetiredFilesSet(getenv); len(old) > 0 {
		slog.Warn("settings of the report pictures are no longer used; the pictures are kept in Cloudflare R2 now", "names", strings.Join(old, ", "),
			"use", strings.Join([]string{config.FilesAccountName, config.FilesBucketName, config.FilesAccessKeyIDName, config.FilesSecretAccessKeyName}, ", "))
	}
	var mcpSecret string
	if cfg.MCPResource != "" {
		mcpSecret, err = config.LoadMCPClientSecret(cfg.MCPClientSecret, cfg.MCPClientSecretFile)
		if err != nil {
			return err
		}
	}
	secrets, err := secretsKeeper(ctx, cfg, slog.Default())
	if err != nil {
		return err
	}
	gh, err := githubClient(cfg)
	if err != nil {
		return err
	}
	// api-v1 v1.62: the newest verified bot-agent release and its webhook.
	// A set secret is checked even with the check off, so a bad one is
	// found before it is turned on.
	hookSecret, err := config.LoadAgentReleaseWebhookSecret(cfg.AgentReleaseWebhookSecret, cfg.AgentReleaseWebhookSecretFile)
	if err != nil {
		return err
	}
	sender, err := mailSender(cfg)
	if err != nil {
		return err
	}
	mailer, err := accountMail(cfg, sender)
	if err != nil {
		return err
	}
	if cfg.GitHubSignInConfigured() {
		// auth reads the secret from cfg, whichever form it came in.
		if cfg.GitHubSignInSecret, err = config.LoadGitHubSignInSecret(cfg.GitHubSignInSecret, cfg.GitHubSignInSecretFile); err != nil {
			return err
		}
	}
	pool, err := d.open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	// Before any request is answered (api-v1 v1.126).
	if err := adoptAccounts(ctx, pool, cfg.AccountsAdoptionApproved, time.Now().UTC(), slog.Default()); err != nil {
		return err
	}
	// The variables of the limits are checked before anything saved is read.
	if _, err := serverLimits(hostCfg, getenv, pool, secrets, nil); err != nil {
		return err
	}
	// api-v1 v1.144: the confirmed recovery key, before anything saved is opened.
	var locks *api.Locks
	if secrets.HasKMS() {
		key, err := sealKey(cfg)
		if err != nil {
			return err
		}
		open := func(ctx context.Context) (err error) {
			locks, err = api.OpenLocks(ctx, api.LocksOptions{Store: pool, Secrets: secrets, Recipient: cfg.RecoveryRecipient, SealKey: key,
				Log: slog.Default(), Now: func() time.Time { return time.Now().UTC() }})
			return err
		}
		if err := checkKeys(ctx, open, kmsWait, slog.Default()); err != nil {
			return err
		}
		if old := oldLocks(fileEnv, secrets); len(old) > 0 {
			slog.Warn("settings of the host's file are not locked for the recovery key in use; run lock-settings again", "names", strings.Join(old, ", "))
		}
	}
	// api-v1 v1.118: the settings saved in the console, where the host sets none.
	fromConsole, savedSettings, err := api.UseSavedSettings(ctx, pool, secrets, hostCfg, func(c config.Config) error { return runsWith(c, getenv, pool, secrets) }, slog.Default())
	if err != nil {
		return err
	}
	cfg = cfg.WithSaved(fromConsole)
	// api-v1 v1.142: the limits, saved ones first.
	// The parts below are made with the values of the first Load, before anything
	// can be saved; srv then hears of each change.
	var srv *api.Server
	owned, err := serverLimits(cfg, getenv, pool, secrets, func(v settings.Values) {
		if srv != nil {
			srv.LimitsChanged(v)
		}
	})
	if err != nil {
		return err
	}
	// Without the saved ones the server could allow more than its owner did.
	if err := owned.Load(ctx); err != nil {
		return err
	}
	if cfg.AgentReleaseWebhookSecret != "" {
		hookSecret = cfg.AgentReleaseWebhookSecret
	}
	if mailer != nil && mailer.HumanCheck == nil && cfg.EmailConfigured() {
		if mailer.HumanCheck, err = humanCheck(cfg); err != nil {
			return err
		}
	}
	var releases *api.AgentReleases
	if !cfg.AgentReleaseCheckOff {
		releases = api.NewAgentReleases(agentrelease.New().Check, hookSecret)
	}
	now := func() time.Time { return time.Now().UTC() }
	log := slog.Default()
	aud := audit.Writer{Store: pool, Log: log, Now: now}
	hub := agentws.New(pool, aud, log, now)
	authn := auth.New(pool, cfg, now)
	if mailer != nil {
		mailer.Caps = func() account.Caps {
			v := owned.Values()
			return account.Caps{Hour: limits.Count(v, limits.MailHour), Day: limits.Count(v, limits.MailDay)}
		}
		accounts, err := account.New(account.Options{Store: pool, Audit: aud, Log: log, Now: now, Mail: mailer})
		if err != nil {
			return err
		}
		authn.SetAccounts(accounts)
		if accounts.EmailOn() {
			log.Info("email sign-in ready", "google", authn.ProviderOn("google"))
		}
	}
	if authn.ProviderOn("github") {
		log.Info("github sign-in ready")
	} else if cfg.GitHubSignInID != "" || cfg.GitHubSignInSecret != "" || cfg.GitHubSignInSecretFile != "" {
		log.Warn("github sign-in is off (it needs BOT_API_GITHUB_SIGNIN_CLIENT_ID, BOT_API_CONSOLE_ORIGIN and BOT_API_GITHUB_SIGNIN_CLIENT_SECRET_FILE/BOT_API_GITHUB_SIGNIN_CLIENT_SECRET)")
	}
	if mcpSecret != "" {
		if err := authn.SetMCPClientSecret(ctx, mcpSecret); err != nil {
			return err
		}
		log.Info("mcp oauth client ready")
	}
	srv = &api.Server{
		HostSessions:  hostSessionLimits(cfg),
		RelayLimits:   api.RelayLimits{HourConnections: cfg.RelayConnections, MinuteMessages: cfg.RelayMessages, MinuteMegabytes: cfg.RelayMegabytes},
		Store:         pool,
		Auth:          authn,
		Hub:           hub,
		Audit:         aud,
		AgentWSURL:    cfg.AgentWSURL,
		MCPURL:        cfg.MCPResource,
		ConsoleOrigin: cfg.ConsoleOrigin,
		TrustedProxy:  cfg.TrustedProxy,
		Log:           log,
		Now:           now,
		Secrets:       secrets,
		Registry:      registry.NewService(registry.Options{AllowPrivate: cfg.RegistryAllowPrivate}),
		// api-v1 v1.34: the agent update hint on host reads.
		LatestAgentVersion: cfg.LatestAgentVersion,
		AgentReleases:      releases,
		EdgeTLSIssuer:      cfg.EdgeTLSIssuer,
		ProblemsOff:        cfg.ProblemsOff,
		Mail:               sender,
		Limits:             owned,
		ServerHostID:       cfg.ServerHost,
		RelayAudience:      strings.TrimRight(cfg.PublicOrigin, "/") + api.RelaySocketPath,
		GitHubRefreshOff:   cfg.GitHubRefreshOff,
		ConsoleEmbed:       cfg.ConsoleEmbed,
		ConsoleFiles:       consoleui.Files(),
		CheckSupportKey:    api.SupportKeyCheck(cfg.AssistantModel),
		CheckReportFiles:   api.ReportFilesCheck(pool, log, now),
		EnrollApproval:     enrollConfig(cfg).VerificationURI != "",
		Settings:           hostCfg.WithSaved(fromConsole).Settings(),
		Saved:              savedSettings,
		Locks:              locks,
	}
	if srv.Feedback, err = feedbackSender(cfg, func() api.ReportLimits { return api.ReportLimitsOf(owned.Values()) }, locks, secrets, pool, log, now); err != nil {
		return err
	}
	if srv.Feedback != nil {
		log.Info("reports ready")
	}
	if srv.ReportCopies, err = reportCopies(cfg, secrets, pool, log, now); err != nil {
		return err
	}
	if srv.ReportCopies != nil {
		log.Info("report pictures are kept", "person_mb", cfg.PictureSpacePerson, "total_mb", cfg.PictureSpaceAll)
	}
	if srv.Assistant, err = supportAgent(cfg, api.AssistantLimitsOf(owned.Values()), pool, log, now); err != nil {
		return err
	}
	if srv.Assistant != nil {
		log.Info("assistant ready", "model", cfg.AssistantModel, "day_budget_micro_usd", limits.USD(owned.Values(), limits.AssistantDay), "trial", !cfg.AssistantTrialOff)
	}
	if own, err := pgx.ParseConfig(cfg.DatabaseURL); err == nil {
		srv.OwnDatabase.Host, srv.OwnDatabase.Name = own.Host, own.Database
	}
	if sender != nil && !cfg.ProblemsOff {
		log.Info("host problem emails ready", "email_sign_in", mailer != nil)
	}
	if gh != nil {
		srv.GitHub = gh
		srv.GitHubStates = github.NewStates()
		srv.GitHubFailures = github.NewFailures()
		log.Info("connect github ready")
	} else if cfg.GitHubClientID != "" || cfg.GitHubClientSecretFile != "" || cfg.GitHubClientSecret != "" {
		log.Warn("connect github is off (it needs BOT_API_GITHUB_CLIENT_ID, BOT_API_CONSOLE_ORIGIN and BOT_API_GITHUB_CLIENT_SECRET_FILE/BOT_API_GITHUB_CLIENT_SECRET)")
	}
	if cfg.EdgeTLSIssuer == config.EdgeIssuerInternal {
		log.Warn("host edges use Caddy's internal CA, not ACME (BOT_API_EDGE_TLS_ISSUER=internal, dev and test hosts only)")
	}
	if cfg.RegistryAllowPrivate {
		log.Warn("registry lookups may reach private addresses and other ports (BOT_API_REGISTRY_ALLOW_PRIVATE=1, dev only)")
	}
	if cfg.ConsoleEmbed {
		log.Info("console is served by the API", "console_origin", cfg.ConsoleOrigin)
	}
	root := http.NewServeMux()
	root.Handle("GET /agent/v1/ws", hub)
	root.Handle("GET "+api.RelaySocketPath, srv.RelaySocket())
	root.Handle("/", srv.Handler())
	log.Info("listening", "addr", cfg.Listen, "public_origin", cfg.PublicOrigin)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go housekeep(ctx, pool, srv, now)
	// api-v1 v1.35: hello and services reports re-apply host edges, and
	// verified domains are re-checked daily.
	hub.SetEdgeHook(srv.EdgeHook)
	// api-v1 v1.48: hello and agent_upgrade_result settle agent upgrades;
	// rows left open past 15 minutes become unknown.
	hub.SetUpgradeHook(srv.UpgradeHook)
	// api-v1 v1.50: a deploy result no waiter took settles its row from Postgres.
	hub.SetLateHook(srv.LateResultHook)
	hub.SetTailHook(srv.AutoTailHook)
	hub.SetLogLimitHooks(agentws.LogLimitHooks{Limits: srv.HostLogLimits, Checked: srv.LogCheckHook})
	// api-v1 v1.70: enrol by approval, approved on the console's /enroll page.
	hub.SetEnroll(enrollConfig(cfg))
	if enrollConfig(cfg).VerificationURI == "" {
		log.Info("enrol by approval is off: BOT_API_ENROLL_APPROVAL=off or BOT_API_CONSOLE_ORIGIN is not set")
	}
	go srv.RunAgentUpgrades(ctx)
	if releases == nil {
		log.Info("agent release check is off (BOT_API_AGENT_RELEASE_CHECK=off)")
	} else {
		if len(releases.WebhookSecret) == 0 {
			log.Info("agent release webhook is off (no BOT_API_AGENT_RELEASE_WEBHOOK_SECRET)")
		}
		go srv.RunAgentReleaseCheck(ctx)
	}
	// api-v1 v1.50: in-flight deploy rows past their deadline become timeout.
	go srv.RunImageOpSweep(ctx)
	go srv.RunDatabaseSweep(ctx)
	go srv.RunHostSessions(ctx)
	go srv.RunDomainChecks(ctx)
	go srv.RunAdoptionMails(ctx)
	go srv.RunVisitorSummaries(ctx)
	go srv.RunLocks(ctx)
	if srv.ReportCopies != nil {
		go srv.ReportCopies.Run(ctx)
	}
	startBackground(ctx, cfg, log, func() { hub.SetDeployHook(srv.DeployHook) }, srv.RunProblems, srv.RunGitHubRefresh)
	if cfg.ServerHost == uuid.Nil && !cfg.ProblemsOff {
		log.Info("metrics retention check is off: BOT_API_SERVER_HOST is not set")
	}
	// Last before serving, so a start that fails earlier stamps no time.
	recordReleaseServed(ctx, pool, changelog.Version(), now(), log)
	return d.serve(cfg.Listen, root, hub.CloseAll)
}

// enrollConfig is the hub's enrol-by-approval config (api-v1 v1.70): the
// approval page is BOT_API_CONSOLE_ORIGIN/enroll, so without that origin, or
// with BOT_API_ENROLL_APPROVAL=off, enroll_request is answered unsupported.
func enrollConfig(cfg config.Config) agentws.EnrollConfig {
	out := agentws.EnrollConfig{Off: cfg.EnrollApprovalOff, TTL: cfg.EnrollRequestTTL, TrustedProxy: cfg.TrustedProxy}
	if !cfg.EnrollApprovalOff && cfg.ConsoleOrigin != "" {
		out.VerificationURI = strings.TrimRight(cfg.ConsoleOrigin, "/") + "/enroll"
	}
	return out
}

// adoptAccounts moves the people of a server older than api-v1 v1.126 to
// accounts and organization membership, once (docs/spec-personal-spaces.md).
// When there is anyone to move and the operator has not said yes, the server
// does not start and nothing has changed.
func adoptAccounts(ctx context.Context, st store.AdoptionStore, approved bool, at time.Time, log *slog.Logger) error {
	a, err := st.AdoptAccounts(ctx, approved, at)
	counts := []any{"people_joined", a.Joined, "links_revoked", a.Links, "accounts_marked", a.Marked, "accounts_made", a.Opened}
	if errors.Is(err, store.ErrAdoptionNeedsYes) {
		log.Error("this version moves people into their projects' organizations at its first start; nothing has changed yet: run api/migrations/hand/0078_personal_spaces_list.sql to see whom, then set BOT_API_ACCOUNTS_ADOPTION=approved", counts...)
		return errors.New("BOT_API_ACCOUNTS_ADOPTION=approved is needed for the first start of this version")
	}
	if err != nil {
		return err
	}
	if a.Ran {
		log.Info("people and accounts moved to api-v1 v1.126", counts...)
	}
	return nil
}

// startBackground starts the problem detectors (startProblems) and the
// Connect GitHub login upkeep (api-v1 v1.43, spec §10.1). The upkeep is its
// own loop, so it runs with BOT_API_PROBLEMS=off too; with
// BOT_API_GITHUB_REFRESH=off it is still started and returns at once.
func startBackground(ctx context.Context, cfg config.Config, log *slog.Logger, setDeployHook func(), sweep, upkeep func(context.Context)) {
	startProblems(ctx, cfg.ProblemsOff, log, setDeployHook, sweep)
	if cfg.GitHubRefreshOff {
		log.Warn("connect github refresh is off (BOT_API_GITHUB_REFRESH=off)")
	}
	go upkeep(ctx)
}

// startProblems wires the problem detectors (api-v1 v1.41): the hub's
// deploy hook and the minute sweep. BOT_API_PROBLEMS=off starts neither.
func startProblems(ctx context.Context, off bool, log *slog.Logger, setDeployHook func(), sweep func(context.Context)) {
	if off {
		log.Warn("problem detectors are off (BOT_API_PROBLEMS=off)")
		return
	}
	setDeployHook()
	go sweep(ctx)
}

// githubClient is the Connect GitHub client (api-v1 v1.29 item 1), or nil
// when the client id, the secret file or the console origin is not set. A
// set secret file that fails the file checks stops the server, as for the
// secrets key.
func githubClient(cfg config.Config) (*github.Client, error) {
	if !cfg.GitHubConfigured() {
		return nil, nil
	}
	secret, err := config.LoadGitHubClientSecret(cfg.GitHubClientSecret, cfg.GitHubClientSecretFile)
	if err != nil {
		return nil, err
	}
	if cfg.ConsoleOrigin == "" {
		return nil, nil
	}
	return github.New(github.Config{ClientID: cfg.GitHubClientID, ClientSecret: secret, Now: func() time.Time { return time.Now().UTC() }}), nil
}

// mailSender sends the server's mail, or is nil when it has no mail settings.
func mailSender(cfg config.Config) (mail.Sender, error) {
	if !cfg.MailConfigured() {
		return nil, nil
	}
	key, err := config.LoadResendAPIKey(cfg.ResendAPIKey, cfg.ResendAPIKeyFile)
	if err != nil {
		return nil, err
	}
	sender, err := mail.NewResend(mail.Config{APIKey: key, From: cfg.MailFrom, ReplyTo: cfg.MailReplyTo})
	if err != nil {
		return nil, err
	}
	return sender, nil
}

// accountMail is what the account mails are sent with, or nil when the server
// sends no mail. Without the account salt it has none: email sign-in is off
// (api-v1 v1.84) and only the notices about sign-in methods go out (v1.97).
func accountMail(cfg config.Config, sender mail.Sender) (*account.Mail, error) {
	if !cfg.MailConfigured() {
		return nil, nil
	}
	if !cfg.EmailConfigured() {
		return &account.Mail{Sender: sender, Origin: cfg.ConsoleOrigin}, nil
	}
	salt, err := config.LoadAccountSalt(cfg.AccountSalt, cfg.AccountSaltFile)
	if err != nil {
		return nil, err
	}
	check, err := humanCheck(cfg)
	if err != nil {
		return nil, err
	}
	return &account.Mail{Sender: sender, Origin: cfg.ConsoleOrigin, Salt: salt, HumanCheck: check}, nil
}

// humanCheck is the check for a person on a busy day (api-v1 v1.107), or nil
// without the Turnstile keys. A token counts only for the console's host.
func humanCheck(cfg config.Config) (*account.HumanCheck, error) {
	if !cfg.HumanCheckConfigured() {
		return nil, nil
	}
	// FromEnv refuses this for the host's keys; keys saved in the console reach it here.
	if !cfg.EmailConfigured() {
		return nil, errors.New("the check for a person needs email sign-in")
	}
	key, err := config.LoadTurnstileSecretKey(cfg.TurnstileSecretKey, cfg.TurnstileSecretKeyFile)
	if err != nil {
		return nil, err
	}
	console, err := url.Parse(cfg.ConsoleOrigin)
	if err != nil {
		return nil, errors.New("BOT_API_CONSOLE_ORIGIN is not an address")
	}
	checker, err := humancheck.NewTurnstile(key, console.Hostname())
	if err != nil {
		return nil, err
	}
	return &account.HumanCheck{SiteKey: cfg.TurnstileSiteKey, Checker: checker}, nil
}

// runsWith says whether the server can start with c, the host's settings with
// one saved group added (api-v1 v1.118).
func runsWith(c config.Config, getenv func(string) string, pool *db.DB, secrets *seal.Keeper) error {
	if _, err := humanCheck(c); err != nil {
		return err
	}
	if _, err := reportCopies(c, secrets, pool, slog.Default(), nil); err != nil {
		return err
	}
	// With an assistant, one of its answers has to fit in the limits.
	l, err := serverLimits(c, getenv, pool, nil, nil)
	if err != nil {
		return err
	}
	_, err = supportAgent(c, api.AssistantLimitsOf(l.Values()), pool, slog.Default(), nil)
	return err
}

// serverLimits are the limits the owner may change on the Server settings page
// (api-v1 v1.142), with the variables read and nothing saved yet.
func serverLimits(c config.Config, getenv func(string) string, pool *db.DB, secrets *seal.Keeper, onChange func(settings.Values)) (*settings.Settings, error) {
	var perCall int64
	if c.AssistantConfigured() {
		var err error
		if perCall, err = api.AssistantAnswerCost(c.AssistantModel, time.Now()); err != nil {
			return nil, err
		}
	}
	return limits.New(limits.Options{Getenv: getenv, PerCall: perCall, Store: pool, Secrets: secrets, OnChange: onChange, Log: slog.Default()})
}

// sealKey is BOT_SEAL_KEY, or "" for a server that has only its KMS key.
func sealKey(cfg config.Config) (string, error) {
	if cfg.SealKey == "" && cfg.SealKeyFile == "" && cfg.KMSConfigured() {
		return "", nil
	}
	return config.LoadSealKey(cfg.SealKey, cfg.SealKeyFile)
}

// reportCopies keeps small copies of the pictures in reports (api-v1 v1.136),
// or is nil without reports or without the storage's settings.
func reportCopies(cfg config.Config, secrets *seal.Keeper, pool *db.DB, log *slog.Logger, now func() time.Time) (*api.ReportCopies, error) {
	if !cfg.FilesConfigured() || cfg.FeedbackURL == "" {
		return nil, nil
	}
	secret, err := config.LoadFilesSecretAccessKey(cfg.FilesSecretAccessKey, cfg.FilesSecretAccessKeyFile)
	if err != nil {
		return nil, err
	}
	files, err := api.ReportFiles(cfg.FilesAccount, cfg.FilesBucket, cfg.FilesAccessKeyID, secret)
	if err != nil {
		return nil, err
	}
	key, err := sealKey(cfg)
	if err != nil {
		return nil, err
	}
	return api.NewReportCopies(api.ReportCopiesOptions{Files: files, SealKey: key, Secrets: secrets, Log: log, Now: now,
		Limits: store.ReportPictureLimits{Person: int64(cfg.PictureSpacePerson) << 20, All: int64(cfg.PictureSpaceAll) << 20}}, pool)
}

// hostSessionLimits is what the sessions over an SSH relay may use.
func hostSessionLimits(cfg config.Config) api.HostSessionLimits {
	return api.HostSessionLimits{Minutes: cfg.RelaySessionMinutes, RequestTTL: time.Duration(cfg.RelayRequestMinutes) * time.Minute,
		PersonHour: cfg.RelayPersonRequests, Commands: cfg.RelaySessionCommands, CommandsKeep: time.Duration(cfg.RelayLogDays) * 24 * time.Hour,
		Held: time.Duration(cfg.RelayHeldHours) * time.Hour, Away: time.Duration(cfg.RelayAwayMinutes) * time.Minute}
}

// feedbackSender sends the reports about Deploybot (api-v1 v1.115), or is nil
// without BOT_FEEDBACK_URL.
func feedbackSender(cfg config.Config, l func() api.ReportLimits, locks *api.Locks, secrets *seal.Keeper, pool *db.DB, log *slog.Logger, now func() time.Time) (*api.Feedback, error) {
	if cfg.FeedbackURL == "" {
		return nil, nil
	}
	key, err := sealKey(cfg)
	if err != nil {
		return nil, err
	}
	return api.NewFeedback(api.FeedbackOptions{URL: cfg.FeedbackURL, SealKey: key, Secrets: secrets, DraftKey: locks.DraftKey, ConsoleOrigin: cfg.ConsoleOrigin, Limits: l, Log: log, Now: now},
		pool.FeedbackReports(), pool.FeedbackConnection())
}

// supportAgent answers the console's Help chat (api-v1 v1.116), or is nil
// without BOT_ASSISTANT_API_KEY.
func supportAgent(cfg config.Config, l api.AssistantLimits, pool *db.DB, log *slog.Logger, now func() time.Time) (*api.Assistant, error) {
	if !cfg.AssistantConfigured() {
		return nil, nil
	}
	// FromEnv refuses this for the host's key; a key saved in the console reaches it here.
	if !cfg.ConsoleEmbed {
		return nil, errors.New("the assistant needs the console in this server")
	}
	key, err := config.LoadAssistantAPIKey(cfg.AssistantAPIKey, cfg.AssistantAPIKeyFile)
	if err != nil {
		return nil, err
	}
	return api.NewAssistant(api.AssistantOptions{APIKey: key, Model: cfg.AssistantModel, Limits: l, OpenToAll: cfg.AssistantTrialOff, Actions: cfg.AssistantActions, Log: log, Now: now}, pool)
}

func housekeep(ctx context.Context, pool *db.DB, srv *api.Server, now func() time.Time) {
	authn := srv.Auth
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	// api-v1 v1.153: at the start too, since a server may restart before the hour.
	srv.SweepLogTails(ctx)
	var minutes int
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			authn.Sweep(now())
			// api-v1 v1.81: due passkey removals and expired passkey ceremonies.
			srv.SweepPasskeys(ctx)
			// api-v1 v1.84: sign-ups never confirmed and old mailed links.
			if err := authn.Accounts().Sweep(ctx); err != nil {
				slog.Error("account sweep failed")
			}
			minutes++
			if minutes%60 != 0 {
				continue
			}
			if err := authn.PurgeDevices(ctx); err != nil {
				slog.Error("device purge failed")
			}
			if err := authn.PurgeOAuthClients(ctx); err != nil {
				slog.Error("oauth client purge failed")
			}
			if err := pool.DeleteOldHostApprovals(ctx, now().Add(-24*time.Hour)); err != nil {
				slog.Error("host approval request purge failed")
			}
			if err := pool.DeleteOldEnrollRequests(ctx, now().Add(-24*time.Hour)); err != nil {
				slog.Error("enrol request purge failed")
			}
			if err := pool.DeleteOldBatches(ctx, now().Add(-48*time.Hour)); err != nil {
				slog.Error("batch purge failed")
			}
			// api-v1 v1.116: the support agent's chats are kept for 30 days, also
			// after it is turned off.
			srv.SweepAssistant(ctx)
			srv.SweepHostCommands(ctx)
			srv.SweepLogTails(ctx)
			// api-v1 v1.133: visitors' chats are kept for 30 days, also after the
			// key is removed.
			srv.SweepVisitorChats(ctx)
		}
	}
}

func serve(addr string, h http.Handler, stop func()) error {
	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- httpSrv.ListenAndServe() }()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-sig:
		if stop != nil {
			stop()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return httpSrv.Shutdown(ctx)
	}
}

func safeErr(err error) string {
	msg := err.Error()
	if strings.Contains(msg, "://") {
		return "redacted"
	}
	return msg
}

// recordReleaseServed records that this server now serves version (the
// newest embedded CHANGELOG entry), so the bell can date the release by
// when it went live here (api-v1 v1.57). An existing record keeps its
// time. It never stops the start: a failure (an older schema, a missing
// grant) logs one line and the bell dates releases by CHANGELOG instead.
func recordReleaseServed(ctx context.Context, st interface {
	RecordReleaseServed(context.Context, string, time.Time) error
}, version string, at time.Time, log *slog.Logger) {
	if !store.ValidReleaseVersion(version) {
		return
	}
	if err := st.RecordReleaseServed(ctx, version, at); err != nil {
		log.Warn("could not record when this release was first served; the bell dates it by CHANGELOG", "version", version, "err", safeErr(err))
	}
}
