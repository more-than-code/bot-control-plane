// Package api is the phase-1 REST surface.
package api

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	changelog "github.com/more-than-code/bot-control-plane"
	"github.com/more-than-code/bot-control-plane/api/internal/agentversion"
	"github.com/more-than-code/bot-control-plane/api/internal/agentws"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/auth"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/github"
	"github.com/more-than-code/bot-control-plane/api/internal/objstore"
	"github.com/more-than-code/bot-control-plane/api/internal/regions"
	"github.com/more-than-code/bot-control-plane/api/internal/registry"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/httpx"
	"github.com/more-than-code/product-kit/server/humancheck"
	"github.com/more-than-code/product-kit/server/mail"
	"github.com/more-than-code/product-kit/server/project"
	"github.com/more-than-code/product-kit/server/ratelimit"
	"github.com/more-than-code/product-kit/server/safefetch"
	"github.com/more-than-code/product-kit/server/settings"
)

var errBadCursor = errors.New("bad cursor")

// Server serves /v1 and /health. The agent socket is mounted separately so
// this middleware never wraps a hijacked connection.
type Server struct {
	Store         store.Store
	Auth          *auth.Service
	Hub           *agentws.Hub
	Audit         audit.Writer
	AgentWSURL    string
	MCPURL        string // the address MCP clients connect to; empty without an MCP server
	ConsoleOrigin string
	TrustedProxy  string
	Log           *slog.Logger
	Now           func() time.Time
	// Secrets is nil when BOT_SECRETS_KEY_FILE is unset. Env-set writes,
	// registry writes, and deploys that need a secret then return unavailable.
	Secrets *seal.Keeper
	// Registry serves the v1.16 tag and digest lookups. Nil makes them unavailable.
	Registry *registry.Service
	// GitHub and GitHubStates are Connect GitHub (api-v1 v1.29 items 1–4).
	// Nil makes start and callback unavailable.
	GitHub       *github.Client
	GitHubStates *github.States
	// GitHubFailures is the last failed connect per connect request, in
	// memory (api-v1 v1.39 item 2). Nil records and shows none.
	GitHubFailures *github.Failures
	// LatestAgentVersion is BOT_API_LATEST_AGENT_VERSION (X.Y.Z, checked at
	// start), or empty. Since api-v1 v1.62 it is the floor under the
	// verified GitHub release; read latestAgentVersion, not this field.
	LatestAgentVersion string
	// AgentReleases is the verified newest bot-agent release and its
	// webhook (api-v1 v1.62); nil when BOT_API_AGENT_RELEASE_CHECK=off.
	AgentReleases *AgentReleases
	// Resolver looks up domain TXT records (api-v1 v1.35 item 1). Nil uses
	// net.DefaultResolver.
	Resolver TXTResolver
	// EdgeTLSIssuer is BOT_API_EDGE_TLS_ISSUER: "" (ACME) or "internal"
	// (Caddy's internal CA; dev and test hosts only).
	EdgeTLSIssuer string
	// edge serializes and tracks background edge syncs (api-v1 v1.35).
	edge edgeSync
	// imageBudget, when non-zero, replaces the image task timeout.
	// Production leaves it at 0. Tests set it so a timeout does not wait
	// out the real deploy budget.
	imageBudget int
	// imageMargin replaces the 30 s result margin while imageBudget is set.
	// Tests only.
	imageMargin int
	// releases, when set, replaces the embedded CHANGELOG.md as the source
	// of release notifications (api-v1 v1.37). Tests only.
	releases func() []changelog.Entry
	// ProblemsOff is BOT_API_PROBLEMS=off (api-v1 v1.41 item 6): no
	// detector runs and the problem routes answer empty lists.
	ProblemsOff bool
	// ServerHostID is BOT_API_SERVER_HOST (api-v1 v1.58): the host that
	// serves this Deploybot. The owners and admins of its org get the
	// metrics_retention problem. uuid.Nil turns that check off.
	ServerHostID uuid.UUID
	// OwnDatabase is where this API keeps its own data. A move or restore of
	// it is refused before any service is stopped.
	OwnDatabase struct{ Host, Name string }
	// Settings is what this process read at its start, for the Server
	// settings page (api-v1 v1.102): no secret value and no file path.
	Settings []config.Setting
	// Saved is what this process did at its start with the settings saved in
	// the console (api-v1 v1.118). Nil means there were none.
	Saved *SavedSettings
	// Locks is the server's AWS key and recovery key (api-v1 v1.144); nil
	// without BOT_KMS_KEY.
	Locks *Locks
	// NewRobotCheck makes what asks Cloudflare about a pair of keys before it is
	// saved; nil is the kit's humancheck.NewTurnstile. Tests set it.
	NewRobotCheck func(secret string, hosts ...string) (humancheck.Checker, error)
	// CheckSupportKey asks Anthropic whether a key can use the support agent's
	// model, before the key is saved. It sends no message.
	CheckSupportKey func(ctx context.Context, key string) error
	// CheckReportFiles tries the storage of the report pictures with settings
	// that are to be saved (api-v1 v1.136): ReportFilesCheck.
	CheckReportFiles func(ctx context.Context, values map[string]string) error
	// sweep is the problems sweep clock (start grace, hourly work).
	sweep problemSweep
	// GitHubRefreshOff is BOT_API_GITHUB_REFRESH=off (api-v1 v1.43 item 4):
	// no Connect GitHub token is refreshed; stored material is kept.
	GitHubRefreshOff bool
	// refresh is the single flight of GitHub token refreshes per login.
	refresh refreshLocks
	// refreshSealFail, when set, fails the seal of a refreshed pair. Tests only.
	refreshSealFail func() error
	// hostFiles is the host config file applies in flight (api-v1 v1.44).
	hostFiles hostFileRuns
	// hostFileWaitTest, when non-zero, replaces the 430 s apply wait. Tests only.
	hostFileWaitTest time.Duration
	// agentUpgradeWaitTest, when non-zero, replaces the 130 s agent upgrade
	// task wait. Tests only.
	agentUpgradeWaitTest time.Duration
	// dockerUsageWaitTest, when non-zero, replaces the 50 s Docker usage
	// wait (tests).
	dockerUsageWaitTest time.Duration
	// dockerUsageRuns holds the host ids with a Docker usage check in
	// flight (api-v1 v1.59: one per host at a time).
	dockerUsageRuns sync.Map
	// hostCheckRuns holds the host ids with a host check in flight (api-v1
	// v1.87: one per host at a time).
	hostCheckRuns sync.Map
	// imageCleanupRuns holds the host ids with an image cleanup in flight
	// (api-v1 v1.89: one per host at a time).
	imageCleanupRuns sync.Map
	// registryLimits counts registry lookups per user (registry.LookupRule).
	registryLimits lazyLimiter
	// handleLimits counts the unique org names asked for per user
	// (handle.CheckRule, api-v1 v1.85).
	handleLimits lazyLimiter
	// copyJobLimits counts the calls of the containers of copies per address
	// (copyJobRule, api-v1 v1.141).
	copyJobLimits lazyLimiter
	// domainLimits counts the domain adds and verifies of delegated sessions
	// per user (domainAgentRule, api-v1 v1.94).
	domainLimits lazyLimiter
	// createLimits counts the organizations and projects delegated sessions
	// create per user (orgAgentRule, projectAgentRule, api-v1 v1.99).
	createLimits lazyLimiter
	// hostPolicies is the console policy applies waiting for a hello
	// (api-v1 v1.51), by host.
	hostPolicies hostPolicyRuns
	// setupRuns is the setup request approvals in flight (api-v1 v1.76).
	setupRuns setupRuns
	// removalRuns is the removal request approvals and declines in flight
	// (api-v1 v1.101).
	removalRuns setupRuns
	// hostPolicyWaitTest, when non-zero, replaces the 70 s policy task
	// wait. Tests only.
	hostPolicyWaitTest time.Duration
	// Feedback sends the reports about Deploybot (api-v1 v1.115); nil without
	// BOT_FEEDBACK_URL.
	Feedback *Feedback
	// ReportCopies keeps small copies of the pictures sent (api-v1 v1.136);
	// nil without the settings of their storage.
	ReportCopies *ReportCopies
	// Assistant is the support agent (api-v1 v1.116), nil without its key.
	Assistant *Assistant
	// visitorLimits counts the visitors' chats handed over (api-v1 v1.133).
	visitorLimits lazyLimiter
	// visitorSpent is the demo server's last report (api-v1 v1.138).
	visitorSpent atomic.Pointer[visitorSpending]
	// visitorSummaryWait is until when a failed weekly summary is not tried again.
	visitorSummaryWait time.Time
	// sitePage reads deploybot.dev's landing page; nil is the real one. Tests only.
	sitePage func(context.Context) string
	// ConsoleEmbed is BOT_API_CONSOLE_EMBED=on (api-v1 v1.65): on the
	// ConsoleOrigin host the API serves ConsoleFiles, the /auth browser
	// routes and /v1 with the bot_session cookie (console.go).
	ConsoleEmbed bool
	// ConsoleFiles is the embedded console build (consoleui.Files()).
	ConsoleFiles fs.FS
	// EnrollApproval turns on the enrol request routes (api-v1 v1.70);
	// off, they answer not_found.
	EnrollApproval bool
	enrollMiss     enrollMisses
	// passkeyState is the passkey service (api-v1 v1.81), made on first
	// use from ConsoleOrigin; passkeyLimits and revealLimits count passkey
	// begins and reveal-again per user.
	passkeyState  passkeyState
	passkeyLimits lazyLimiter
	revealLimits  lazyLimiter
	// Objects talks to the backup storages (api-v1 v1.91); made on first use
	// from objectOptions, which only tests set.
	Objects       *objstore.Client
	objectOptions safefetch.Options
	objectsOnce   sync.Once
	// Mail sends the emails about host problems (api-v1 v1.95); nil sends none.
	Mail mail.Sender
	// Limits are the limits the owner may change on the Server settings page
	// (api-v1 v1.142); nil is the defaults, and nothing can be changed.
	Limits          *settings.Settings
	problemEmailRun problemEmailRun
	// protectionMails is the emails about protected projects and passkeys
	// (api-v1 v1.103).
	protectionMails protectionMails
	// unlockLimits counts the unlock requests per person (unlockRequestRule).
	unlockLimits lazyLimiter
	// sqlLimits counts the SQL requests per person (sqlRequestRule).
	sqlLimits lazyLimiter
	// hostSessionLimits counts the host session requests per person.
	hostSessionLimits lazyLimiter
	// RelayAudience is what an SSH relay's token must be made for: the address
	// of RelaySocket on this server (api-v1 v1.135). Empty refuses every relay.
	RelayAudience string
	// RelayKeys checks Google's signature; nil is Google's own keys.
	RelayKeys     oidc.KeySet
	relayKeysOnce sync.Once
	relays        relayHub
	// HostSessions is what the sessions over a relay may use.
	HostSessions HostSessionLimits
	// RelayLimits is what one relay may send.
	RelayLimits RelayLimits
	// databaseRuns is the backup sweep's state in this process.
	databaseRuns databaseRuns
	// storageTries counts storage checks per user.
	storageTries lazyLimiter
	// reportFormLimits counts requests with pictures per person (ReportLimits.formRule).
	reportFormLimits lazyLimiter
	// profileLimits counts the saved profile changes per person (profileRule).
	profileLimits lazyLimiter
	// revealMu makes a take of several reveal units one step (takeReveals).
	revealMu sync.Mutex
}

// delegatedPolicy says what an api_delegated session may do on a route.
// The zero value, delegatedDeny, refuses a mutating call (POST, PUT, PATCH,
// DELETE) in the route wrapper, so a write that sets nothing is refused.
// delegatedDeny does not cover reads: a read is refused only by
// delegatedDenyRead, and every read route declares delegatedAllow or
// delegatedDenyRead explicitly (TestDelegatedRouteGuard fails otherwise).
type delegatedPolicy int

const (
	delegatedDeny delegatedPolicy = iota
	delegatedAllow
	delegatedHandler
	// delegatedDenyRead also refuses a read: the org and access reads that
	// api-v1 v1.24 item 10 keeps console-only.
	delegatedDenyRead
)

type route struct {
	pattern   string
	public    bool
	fn        func(*Server, http.ResponseWriter, *http.Request)
	delegated delegatedPolicy
}

func contractRoutes() []route {
	return []route{
		{"GET /health", true, (*Server).handleHealth, delegatedAllow},
		// api-v1 v1.62: GitHub's signed release events; HMAC, no session.
		{"POST /hooks/github/agent-release", true, (*Server).handleAgentReleaseWebhook, delegatedAllow},
		{"GET /.well-known/oauth-authorization-server", true, (*Server).handleOAuthMetadata, delegatedAllow},
		{"POST /oauth/register", true, (*Server).handleOAuthRegister, delegatedAllow},
		{"GET /oauth/authorize", true, (*Server).handleOAuthAuthorize, delegatedAllow},
		{"POST /oauth/token", true, (*Server).handleOAuthToken, delegatedAllow},
		{"POST /oauth/revoke", true, (*Server).handleOAuthRevoke, delegatedAllow},
		// Gone since api-v1 v1.97: the console signs in on its own origin.
		{"GET /v1/auth/google/start", true, (*Server).handleGoogleGone, delegatedAllow},
		{"POST /v1/auth/google/callback", true, (*Server).handleGoogleGone, delegatedAllow},
		{"POST /v1/auth/signout", false, (*Server).handleSignOut, delegatedAllow},
		{"GET /v1/me", false, (*Server).handleMe, delegatedAllow},
		// api-v1 v1.98: everyone with an account, for the server's owner, console only.
		{"GET /v1/users", false, (*Server).handleUserList, delegatedDenyRead},
		{"GET /v1/users/{id}/activity", false, (*Server).handleUserActivity, delegatedDenyRead},
		// api-v1 v1.102: the server's own settings, for the same owner behind a fresh passkey check.
		{"POST /v1/server-settings/challenge", false, (*Server).handleServerSettingsChallenge, delegatedDeny},
		{"POST /v1/server-settings/read", false, (*Server).handleServerSettingsRead, delegatedDeny},
		{"POST /v1/server-settings/save", false, (*Server).handleServerSettingsSave, delegatedDeny},
		{"POST /v1/server-settings/clear", false, (*Server).handleServerSettingsClear, delegatedDeny},
		{"POST /v1/server-settings/recovery-key", false, (*Server).handleRecoveryKeyConfirm, delegatedDeny},
		// api-v1 v1.115: reports about Deploybot itself. An agent may send one; the rest is console only.
		// api-v1 v1.116: the support agent, the console's only.
		{"POST /v1/assistant/chats/{id}/turns", false, (*Server).handleAssistantTurn, delegatedDeny},
		{"POST /v1/assistant/turns/{id}/stop", false, (*Server).handleAssistantStop, delegatedDeny},
		{"GET /v1/assistant/chats", false, (*Server).handleAssistantChats, delegatedDenyRead},
		{"GET /v1/assistant/chats/{id}", false, (*Server).handleAssistantChat, delegatedDenyRead},
		{"DELETE /v1/assistant/chats/{id}", false, (*Server).handleAssistantChatDelete, delegatedDeny},
		{"POST /v1/assistant/actions/{id}/confirm", false, (*Server).handleAssistantActionConfirm, delegatedDeny},
		{"POST /v1/assistant/actions/{id}/cancel", false, (*Server).handleAssistantActionCancel, delegatedDeny},
		{"POST /v1/reports", false, (*Server).handleReportSend, delegatedAllow},
		{"GET /v1/reports", false, (*Server).handleReportList, delegatedDenyRead},
		{"POST /v1/reports/{id}/additions", false, (*Server).handleReportAdd, delegatedDeny},
		{"GET /v1/reports/{id}/pictures/{picture_id}", false, (*Server).handleReportPicture, delegatedDenyRead},
		{"DELETE /v1/reports/{id}", false, (*Server).handleReportDelete, delegatedDeny},
		// The server's owner only: the connection the reports go through.
		{"GET /v1/feedback-connection", false, (*Server).handleFeedbackConnection, delegatedDenyRead},
		{"POST /v1/feedback-connection/connect", false, (*Server).handleFeedbackConnect, delegatedDeny},
		{"GET " + feedbackCallbackPath, false, (*Server).handleFeedbackCallback, delegatedDenyRead},
		{"DELETE /v1/feedback-connection", false, (*Server).handleFeedbackDisconnect, delegatedDeny},
		{"GET /v1/feedback-connection/reports/{code}", false, (*Server).handleReportLookup, delegatedDenyRead},
		// api-v1 v1.133: what visitors ask. The first two take only the demo
		// server's key, so the policy for an agent's session never applies; the
		// rest is the server's owner's.
		{"POST /v1/visitor-chats", true, (*Server).handleVisitorChatSave, delegatedAllow},
		{"GET /v1/visitor-chats/open", true, (*Server).handleVisitorChatsOpen, delegatedAllow},
		{"POST /v1/visitor-chats/spending", true, (*Server).handleVisitorSpending, delegatedAllow},
		{"POST /v1/visitor-chats/search", false, (*Server).handleVisitorChatSearch, delegatedDeny},
		{"DELETE /v1/visitor-chats/{id}", false, (*Server).handleVisitorChatDelete, delegatedDeny},
		{"DELETE /v1/visitor-chats", false, (*Server).handleVisitorChatsDelete, delegatedDeny},
		{"GET /v1/visitor-chats/summaries", false, (*Server).handleVisitorSummaries, delegatedDenyRead},
		{"GET /v1/visitor-chats/key", false, (*Server).handleVisitorKeyGet, delegatedDenyRead},
		{"POST /v1/visitor-chats/key", false, (*Server).handleVisitorKeyMake, delegatedDeny},
		{"DELETE /v1/visitor-chats/key", false, (*Server).handleVisitorKeyRemove, delegatedDeny},
		{"GET /v1/oauth/requests/{id}", false, (*Server).handleOAuthRequestGet, delegatedAllow},
		{"POST /v1/oauth/requests/{id}/approve", false, (*Server).handleOAuthRequestApprove, delegatedHandler},
		{"POST /v1/oauth/requests/{id}/deny", false, (*Server).handleOAuthRequestDeny, delegatedHandler},
		// api-v1 v1.33 item 8: the caller's open requests, console only.
		{"GET /v1/me/requests", false, (*Server).handleMyRequests, delegatedDenyRead},
		// api-v1 v1.148: an agent takes back a link it made; the handler refuses everyone else.
		{"POST /v1/requests/{request_id}/withdraw", false, (*Server).handleRequestWithdraw, delegatedAllow},
		// api-v1 v1.37 items 1 and 2: notifications and read marks, console only.
		{"GET /v1/me/notifications", false, (*Server).handleNotifications, delegatedDenyRead},
		{"POST /v1/me/notifications/read", false, (*Server).handleNotificationsRead, delegatedDeny},
		// api-v1 v1.81: passkeys, the passkey check and sign out everywhere, console only.
		{"PUT /v1/me/problem-emails", false, (*Server).handleProblemEmailsPut, delegatedDeny},
		{"PUT /v1/me/language", false, (*Server).handleLanguagePut, delegatedDeny},
		// api-v1 v1.123: the caller's own name, picture and activity, console only.
		{"PUT /v1/me/profile", false, (*Server).handleProfilePut, delegatedDeny},
		{"PUT /v1/me/avatar", false, (*Server).handleAvatarPut, delegatedDeny},
		{"DELETE /v1/me/avatar", false, (*Server).handleAvatarDelete, delegatedDeny},
		{"GET /v1/me/activity", false, (*Server).handleOwnActivity, delegatedDenyRead},
		{"GET /v1/users/{id}/avatar", false, (*Server).handleAvatarGet, delegatedDenyRead},
		{"GET /v1/me/passkeys", false, (*Server).handlePasskeyList, delegatedDenyRead},
		{"POST /v1/me/passkeys/register/begin", false, (*Server).handlePasskeyRegisterBegin, delegatedDeny},
		{"POST /v1/me/passkeys/register/finish", false, (*Server).handlePasskeyRegisterFinish, delegatedDeny},
		{"POST /v1/me/passkeys/removal", false, (*Server).handlePasskeyRemovalRequest, delegatedDeny},
		{"DELETE /v1/me/passkeys/removal", false, (*Server).handlePasskeyRemovalCancel, delegatedDeny},
		{"DELETE /v1/me/passkeys/{id}", false, (*Server).handlePasskeyDelete, delegatedDeny},
		{"POST /v1/me/passkey-prompt", false, (*Server).handlePasskeyPrompt, delegatedDeny},
		{"POST /v1/me/passkey-check/begin", false, (*Server).handlePasskeyCheckBegin, delegatedDeny},
		{"POST /v1/me/passkey-check/finish", false, (*Server).handlePasskeyCheckFinish, delegatedDeny},
		{"POST /v1/me/sessions/signout-all", false, (*Server).handleSignOutAll, delegatedDeny},
		// api-v1 v1.97: the ways to sign in to the caller's account, console only.
		{"GET /v1/me/sign-in-methods", false, (*Server).handleSignInMethods, delegatedDenyRead},
		{"POST /v1/me/sign-in-methods/{provider}", false, (*Server).handleSignInMethodAdd, delegatedDeny},
		{"DELETE /v1/me/sign-in-methods/{provider}", false, (*Server).handleSignInMethodRemove, delegatedDeny},
		// api-v1 v1.112: a second email with a password, console only.
		{"POST /v1/me/sign-in-methods/email", false, (*Server).handleSecondEmailAdd, delegatedDeny},
		{"POST /v1/me/sign-in-methods/email/inspect", false, (*Server).handleSecondEmailInspect, delegatedDeny},
		{"POST /v1/me/sign-in-methods/email/confirm", false, (*Server).handleSecondEmailConfirm, delegatedDeny},
		{"GET /v1/me/grants", false, (*Server).handleGrantList, delegatedAllow},
		{"DELETE /v1/me/grants/{id}", false, (*Server).handleGrantDelete, delegatedHandler},
		{"POST /v1/auth/device/code", true, (*Server).handleDeviceCode, delegatedAllow},
		{"POST /v1/auth/device/token", true, (*Server).handleDeviceToken, delegatedAllow},
		{"GET /v1/auth/device/{user_code}", false, (*Server).handleDeviceGet, delegatedAllow},
		{"POST /v1/auth/device/{user_code}/approve", false, (*Server).handleDeviceApprove, delegatedHandler},
		{"POST /v1/auth/device/{user_code}/deny", false, (*Server).handleDeviceDeny, delegatedHandler},
		// api-v1 v1.70: approve or deny a host's enrol request, console only.
		{"GET /v1/enroll-requests/{user_code}", false, (*Server).handleEnrollGet, delegatedDenyRead},
		{"POST /v1/enroll-requests/{user_code}/approve", false, (*Server).handleEnrollApprove, delegatedDeny},
		{"POST /v1/enroll-requests/{user_code}/deny", false, (*Server).handleEnrollDeny, delegatedDeny},
		{"POST /v1/orgs", false, (*Server).handleOrgCreate, delegatedHandler},
		{"GET /v1/orgs/{id}", false, (*Server).handleOrgGet, delegatedAllow},
		{"PATCH /v1/orgs/{id}", false, (*Server).handleOrgPatch, delegatedDeny},
		// api-v1 v1.85: the unique name, org owner only.
		{"PUT /v1/orgs/{id}/handle", false, (*Server).handleOrgHandlePut, delegatedDeny},
		{"POST /v1/orgs/{id}/convert", false, (*Server).handleOrgConvert, delegatedDeny},
		{"DELETE /v1/orgs/{id}", false, (*Server).handleOrgDelete, delegatedDeny},
		{"GET /v1/orgs/{id}/members", false, (*Server).handleOrgMemberList, delegatedDenyRead},
		{"POST /v1/orgs/{id}/members", false, (*Server).handleOrgMemberAdd, delegatedDeny},
		{"PATCH /v1/orgs/{id}/members/{user_id}", false, (*Server).handleOrgMemberPatch, delegatedDeny},
		{"DELETE /v1/orgs/{id}/members/{user_id}", false, (*Server).handleOrgMemberDelete, delegatedDeny},
		{"POST /v1/orgs/{id}/transfer-ownership", false, (*Server).handleOrgTransfer, delegatedDeny},
		{"GET /v1/orgs/{id}/projects", false, (*Server).handleOrgProjects, delegatedAllow},
		{"POST /v1/orgs/{id}/projects", false, (*Server).handleOrgProjectCreate, delegatedHandler},
		{"GET /v1/orgs/{id}/hosts", false, (*Server).handleOrgHosts, delegatedAllow},
		{"POST /v1/orgs/{id}/join-tokens", false, (*Server).handleOrgJoinCreate, delegatedDeny},
		{"GET /v1/orgs/{id}/join-tokens", false, (*Server).handleOrgJoinList, delegatedDenyRead},
		{"DELETE /v1/orgs/{id}/join-tokens/{token_id}", false, (*Server).handleOrgJoinRevoke, delegatedDeny},
		{"GET /v1/orgs/{id}/audit", false, (*Server).handleOrgAudit, delegatedDenyRead},
		// api-v1 v1.41 item 4: problems, console or delegated.
		{"GET /v1/orgs/{id}/problems", false, (*Server).handleOrgProblems, delegatedAllow},
		// api-v1 v1.44: host config files, console only.
		{"GET /v1/orgs/{id}/hosts/{host_id}/files", false, (*Server).handleHostFileList, delegatedDenyRead},
		{"GET /v1/orgs/{id}/hosts/{host_id}/files/{name}", false, (*Server).handleHostFileGet, delegatedDenyRead},
		{"GET /v1/orgs/{id}/hosts/{host_id}/files/{name}/versions/{v}", false, (*Server).handleHostFileVersion, delegatedDenyRead},
		{"PUT /v1/orgs/{id}/hosts/{host_id}/files/{name}", false, (*Server).handleHostFilePut, delegatedDeny},
		{"POST /v1/orgs/{id}/hosts/{host_id}/files/{name}/apply", false, (*Server).handleHostFileApply, delegatedDeny},
		// api-v1 v1.51: a host's console-managed policy, console only.
		{"GET /v1/orgs/{id}/hosts/{host_id}/policy", false, (*Server).handleHostPolicyGet, delegatedDenyRead},
		{"POST /v1/orgs/{id}/hosts/{host_id}/policy", false, (*Server).handleHostPolicyApply, delegatedDeny},
		// api-v1 v1.35 item 1: org domains. Assigning and deleting are console
		// only; delegated sessions list since v1.82 (DD 3zrs), and add and
		// verify since v1.94 (DD bwyg).
		{"GET /v1/orgs/{id}/domains", false, (*Server).handleDomainList, delegatedAllow},
		{"POST /v1/orgs/{id}/domains", false, (*Server).handleDomainCreate, delegatedAllow},
		{"POST /v1/orgs/{id}/domains/{domain_id}/verify", false, (*Server).handleDomainVerify, delegatedAllow},
		{"PUT /v1/orgs/{id}/domains/{domain_id}/assignments", false, (*Server).handleDomainAssign, delegatedDeny},
		{"DELETE /v1/orgs/{id}/domains/{domain_id}", false, (*Server).handleDomainDelete, delegatedDeny},
		{"POST /v1/projects", false, (*Server).handleProjectCreate, delegatedDeny},
		{"GET /v1/projects", false, (*Server).handleProjectList, delegatedAllow},
		{"GET /v1/projects/{id}", false, (*Server).handleProjectGet, delegatedAllow},
		{"PATCH /v1/projects/{id}", false, (*Server).handleProjectPatch, delegatedDeny},
		{"DELETE /v1/projects/{id}", false, (*Server).handleProjectDelete, delegatedDeny},
		{"PUT /v1/projects/{id}/visibility", false, (*Server).handleProjectVisibility, delegatedDeny},
		{"PUT /v1/projects/{id}/built-in", false, (*Server).handleProjectBuiltIn, delegatedDeny},
		// api-v1 v1.153: how long the project keeps its logs. An agent reads it
		// and links to the page where a person saves a change.
		{"GET /v1/projects/{id}/log-limit", false, (*Server).handleLogLimitGet, delegatedAllow},
		{"PUT /v1/projects/{id}/log-limit", false, (*Server).handleLogLimitPut, delegatedDeny},
		{"GET /v1/projects/{id}/member-candidates", false, (*Server).handleMemberCandidates, delegatedDenyRead},
		{"GET /v1/projects/{id}/members", false, (*Server).handleMemberList, delegatedAllow},
		// Protected projects (api-v1 v1.103): agents ask, the person unlocks.
		{"POST /v1/projects/{id}/protection/challenge", false, (*Server).handleProtectionChallenge, delegatedDeny},
		{"PUT /v1/projects/{id}/protection", false, (*Server).handleProtectionPut, delegatedDeny},
		{"POST /v1/projects/{id}/unlock-requests", false, (*Server).handleUnlockRequestCreate, delegatedHandler},
		{"DELETE /v1/projects/{id}/unlock", false, (*Server).handleUnlockEnd, delegatedDeny},
		{"GET /v1/unlock-requests/{request_id}", false, (*Server).handleUnlockRequestGet, delegatedAllow},
		{"GET /v1/unlock-requests/{request_id}/page", false, (*Server).handleUnlockRequestPage, delegatedDenyRead},
		{"POST /v1/unlock-requests/{request_id}/challenge", false, (*Server).handleUnlockRequestChallenge, delegatedDeny},
		{"POST /v1/unlock-requests/{request_id}/approve", false, (*Server).handleUnlockRequestApprove, delegatedDeny},
		{"POST /v1/unlock-requests/{request_id}/decline", false, (*Server).handleUnlockRequestDecline, delegatedDeny},
		{"POST /v1/projects/{id}/members", false, (*Server).handleMemberAdd, delegatedDeny},
		{"PATCH /v1/projects/{id}/members/{user_id}", false, (*Server).handleMemberPatch, delegatedDeny},
		{"DELETE /v1/projects/{id}/members/{user_id}", false, (*Server).handleMemberDelete, delegatedDeny},
		{"POST /v1/projects/{id}/transfer-ownership", false, (*Server).handleTransfer, delegatedDeny},
		{"POST /v1/projects/{id}/join-tokens", false, (*Server).handleJoinCreate, delegatedDeny},
		{"GET /v1/projects/{id}/join-tokens", false, (*Server).handleJoinList, delegatedDenyRead},
		{"DELETE /v1/projects/{id}/join-tokens/{token_id}", false, (*Server).handleJoinRevoke, delegatedDeny},
		{"POST /v1/projects/{id}/invites", false, (*Server).handleInviteCreate, delegatedDeny},
		{"GET /v1/projects/{id}/invites", false, (*Server).handleInviteList, delegatedAllow},
		{"DELETE /v1/projects/{id}/invites/{invite_id}", false, (*Server).handleInviteRevoke, delegatedDeny},
		{"POST /v1/invites/lookup", false, (*Server).handleInviteLookup, delegatedHandler},
		{"POST /v1/invites/accept", false, (*Server).handleInviteAccept, delegatedHandler},
		{"POST /v1/projects/{id}/catalog/parse", false, (*Server).handleCatalogParse, delegatedAllow},
		{"GET /v1/projects/{id}/catalog", false, (*Server).handleCatalogList, delegatedAllow},
		{"POST /v1/projects/{id}/catalog", false, (*Server).handleCatalogCreate, delegatedHandler},
		{"GET /v1/projects/{id}/catalog/{name}", false, (*Server).handleCatalogGet, delegatedAllow},
		{"PUT /v1/projects/{id}/catalog/{name}", false, (*Server).handleCatalogPut, delegatedHandler},
		{"DELETE /v1/projects/{id}/catalog/{name}", false, (*Server).handleCatalogDelete, delegatedHandler},
		{"POST /v1/projects/{id}/catalog/{name}/clone", false, (*Server).handleCatalogClone, delegatedHandler},
		{"GET /v1/projects/{id}/catalog/{name}/permissions", false, (*Server).handleCatalogPermGet, delegatedAllow},
		{"PUT /v1/projects/{id}/catalog/{name}/permissions", false, (*Server).handleCatalogPermPut, delegatedHandler},
		{"POST /v1/projects/{id}/catalog/{name}/run", false, (*Server).handleCatalogRun, delegatedHandler},
		{"POST /v1/projects/{id}/catalog/{name}/stop", false, (*Server).handleCatalogStop, delegatedHandler},
		{"POST /v1/projects/{id}/catalog/{name}/restart", false, (*Server).handleCatalogRestart, delegatedHandler},
		{"POST /v1/projects/{id}/catalog/{name}/logs", false, (*Server).handleCatalogLogs, delegatedAllow},
		{"POST /v1/projects/{id}/catalog/{name}/status", false, (*Server).handleCatalogStatus, delegatedAllow},
		{"POST /v1/projects/{id}/catalog/{name}/deploy", false, (*Server).handleCatalogDeploy, delegatedHandler},
		{"POST /v1/projects/{id}/catalog/{name}/rollback", false, (*Server).handleCatalogRollback, delegatedHandler},
		{"POST /v1/projects/{id}/catalog/{name}/remove", false, (*Server).handleCatalogRemove, delegatedHandler},
		{"POST /v1/projects/{id}/hosts/{host_id}/services/{entry}/remove", false, (*Server).handleServiceRemove, delegatedHandler},
		{"GET /v1/projects/{id}/catalog/{name}/deploys", false, (*Server).handleCatalogDeploys, delegatedAllow},
		{"GET /v1/projects/{id}/catalog/{name}/deploys/{deploy_id}", false, (*Server).handleCatalogDeployRead, delegatedAllow},
		// api-v1 v1.35 item 3: routes; the replace is a plan for both session kinds.
		{"GET /v1/projects/{id}/routes", false, (*Server).handleProjectRoutes, delegatedAllow},
		{"GET /v1/projects/{id}/catalog/{name}/routes", false, (*Server).handleEntryRoutes, delegatedAllow},
		{"PUT /v1/projects/{id}/catalog/{name}/routes", false, (*Server).handleEntryRoutesPut, delegatedHandler},
		{"GET /v1/projects/{id}/env-sets", false, (*Server).handleEnvSetList, delegatedAllow},
		{"POST /v1/projects/{id}/env-sets", false, (*Server).handleEnvSetCreate, delegatedHandler},
		{"GET /v1/projects/{id}/env-sets/{set}", false, (*Server).handleEnvSetGet, delegatedAllow},
		{"PUT /v1/projects/{id}/env-sets/{set}", false, (*Server).handleEnvSetPut, delegatedHandler},
		// api-v1 v1.33 items 1 and 2: update is a plan for console and delegated; a delegated delete is a plan.
		{"PATCH /v1/projects/{id}/env-sets/{set}", false, (*Server).handleEnvSetPatch, delegatedHandler},
		{"DELETE /v1/projects/{id}/env-sets/{set}", false, (*Server).handleEnvSetDelete, delegatedHandler},
		{"PUT /v1/projects/{id}/env-sets/{set}/keys/{key}", false, (*Server).handleEnvKeyPut, delegatedDeny},
		{"DELETE /v1/projects/{id}/env-sets/{set}/keys/{key}", false, (*Server).handleEnvKeyDelete, delegatedDeny},
		{"POST /v1/projects/{id}/env-sets/{set}/secret", false, (*Server).handleEnvKeysSecret, delegatedDeny},
		{"POST /v1/projects/{id}/env-sets/{set}/keys/{key}/reveal", false, (*Server).handleEnvKeyReveal, delegatedDeny},
		// api-v1 v1.54: a new generated value for an existing secret key, console only.
		{"POST /v1/projects/{id}/env-sets/{set}/keys/{key}/regenerate", false, (*Server).handleEnvKeyRegenerate, delegatedDeny},
		// api-v1 v1.28 value requests: create decides in its handler; the fill page, fill and decline are console only.
		{"POST /v1/projects/{id}/env-sets/{set}/value-requests", false, (*Server).handleValueRequestCreate, delegatedHandler},
		// api-v1 v1.33 item 6: a value request for a key of the entry's private set.
		{"POST /v1/projects/{id}/catalog/{name}/value-requests", false, (*Server).handleEntryValueRequestCreate, delegatedHandler},
		// api-v1 v1.33 item 6 (review A): show-once reveal of a generated private key, console only.
		{"POST /v1/projects/{id}/catalog/{name}/private-keys/{key}/reveal", false, (*Server).handlePrivateKeyReveal, delegatedDeny},
		{"POST /v1/projects/{id}/catalog/{name}/private-keys/{key}/regenerate", false, (*Server).handlePrivateKeyRegenerate, delegatedDeny},
		{"GET /v1/value-requests/{request_id}", false, (*Server).handleValueRequestGet, delegatedAllow},
		{"GET /v1/value-requests/{request_id}/fill", false, (*Server).handleValueRequestFillPage, delegatedDenyRead},
		{"POST /v1/value-requests/{request_id}/fill", false, (*Server).handleValueRequestFill, delegatedDeny},
		{"POST /v1/value-requests/{request_id}/decline", false, (*Server).handleValueRequestDecline, delegatedDeny},
		// api-v1 v1.90 copy requests: create decides in its handler (it only
		// stores names); the read is for the agent too; the page, approve and
		// decline are console only.
		{"POST /v1/projects/{id}/env-sets/{set}/copy-requests", false, (*Server).handleCopyRequestCreate, delegatedHandler},
		{"GET /v1/copy-requests/{request_id}", false, (*Server).handleCopyRequestGet, delegatedAllow},
		{"GET /v1/copy-requests/{request_id}/page", false, (*Server).handleCopyRequestPage, delegatedDenyRead},
		{"POST /v1/copy-requests/{request_id}/approve", false, (*Server).handleCopyRequestApprove, delegatedDeny},
		{"POST /v1/copy-requests/{request_id}/decline", false, (*Server).handleCopyRequestDecline, delegatedDeny},
		// api-v1 v1.91 database backups: storage, settings and approvals are
		// the person's; an agent reads, proposes, and may ask for a backup.
		{"GET /v1/orgs/{id}/backup-storage", false, (*Server).handleBackupStorageGet, delegatedAllow},
		{"PUT /v1/orgs/{id}/backup-storage", false, (*Server).handleBackupStoragePut, delegatedDeny},
		{"DELETE /v1/orgs/{id}/backup-storage", false, (*Server).handleBackupStorageDelete, delegatedDeny},
		{"POST /v1/orgs/{id}/backup-storage/recovery-key", false, (*Server).handleRecoveryKey, delegatedDeny},
		{"GET /v1/projects/{id}/databases", false, (*Server).handleDatabaseList, delegatedAllow},
		{"GET /v1/projects/{id}/databases/{name}", false, (*Server).handleDatabaseGet, delegatedAllow},
		{"PUT /v1/projects/{id}/databases/{name}", false, (*Server).handleDatabasePut, delegatedDeny},
		{"DELETE /v1/projects/{id}/databases/{name}", false, (*Server).handleDatabaseDelete, delegatedDeny},
		{"GET /v1/projects/{id}/databases/{name}/runs", false, (*Server).handleDatabaseRuns, delegatedAllow},
		{"POST /v1/projects/{id}/databases/{name}/backup", false, (*Server).handleDatabaseBackup, delegatedAllow},
		// api-v1 v1.92: a restore test changes no data. A restore is a database request.
		{"POST /v1/projects/{id}/databases/{name}/test", false, (*Server).handleDatabaseTest, delegatedAllow},
		{"POST /v1/projects/{id}/database-requests", false, (*Server).handleDatabaseRequestCreate, delegatedAllow},
		{"GET /v1/database-requests/{request_id}", false, (*Server).handleDatabaseRequestGet, delegatedAllow},
		{"GET /v1/database-requests/{request_id}/page", false, (*Server).handleDatabaseRequestPage, delegatedDenyRead},
		{"POST /v1/database-requests/{request_id}/approve", false, (*Server).handleDatabaseRequestApprove, delegatedDeny},
		{"POST /v1/database-requests/{request_id}/decline", false, (*Server).handleDatabaseRequestDecline, delegatedDeny},
		// api-v1 v1.141: copies of a volume between hosts. The jobs route is for
		// a copy's two containers, each with a token of its own.
		{"POST /v1/projects/{id}/volume-copy-requests", false, (*Server).handleVolumeCopyRequestCreate, delegatedAllow},
		{"GET /v1/volume-copy-requests/{request_id}", false, (*Server).handleVolumeCopyRequestGet, delegatedAllow},
		{"GET /v1/volume-copy-requests/{request_id}/page", false, (*Server).handleVolumeCopyRequestPage, delegatedDenyRead},
		{"POST /v1/volume-copy-requests/{request_id}/approve", false, (*Server).handleVolumeCopyRequestApprove, delegatedDeny},
		{"POST /v1/volume-copy-requests/{request_id}/decline", false, (*Server).handleVolumeCopyRequestDecline, delegatedDeny},
		{"POST /v1/volume-copy-jobs/current", true, (*Server).handleVolumeCopyJob, delegatedAllow},
		// api-v1 v1.129 SQL runs: a person runs SQL after a passkey check, an
		// agent reads one database while the person's access is open; its page
		// and answers are console only. The job routes are the container's, with
		// its one-time token.
		{"POST /v1/projects/{id}/databases/{name}/sql", false, (*Server).handleSQLRun, delegatedHandler},
		{"GET /v1/projects/{id}/databases/{name}/sql-runs", false, (*Server).handleSQLRunList, delegatedAllow},
		{"GET /v1/projects/{id}/databases/{name}/tables", false, (*Server).handleSQLTables, delegatedAllow},
		{"GET /v1/sql-runs/{run_id}", false, (*Server).handleSQLRunGet, delegatedAllow},
		{"POST /v1/projects/{id}/sql-requests", false, (*Server).handleSQLRequestCreate, delegatedAllow},
		{"GET /v1/sql-requests/{request_id}", false, (*Server).handleSQLRequestGet, delegatedAllow},
		{"GET /v1/sql-requests/{request_id}/page", false, (*Server).handleSQLRequestPage, delegatedDenyRead},
		{"POST /v1/sql-requests/{request_id}/try", false, (*Server).handleSQLRequestTry, delegatedDeny},
		{"POST /v1/sql-requests/{request_id}/challenge", false, (*Server).handleSQLRequestChallenge, delegatedDeny},
		{"POST /v1/sql-requests/{request_id}/approve", false, (*Server).handleSQLRequestApprove, delegatedDeny},
		{"POST /v1/sql-requests/{request_id}/decline", false, (*Server).handleSQLRequestDecline, delegatedDeny},
		{"POST /v1/sql-requests/{request_id}/end", false, (*Server).handleSQLRequestEnd, delegatedDeny},
		// api-v1 v1.135 SSH relay: an agent asks for a session on a host and runs
		// commands in it; the setup, the approval and the log are the person's.
		{"GET /v1/orgs/{id}/relay", false, (*Server).handleRelayGet, delegatedAllow},
		{"PUT /v1/orgs/{id}/relay", false, (*Server).handleRelayPut, delegatedDeny},
		{"DELETE /v1/orgs/{id}/relay", false, (*Server).handleRelayDelete, delegatedDeny},
		{"POST /v1/orgs/{id}/relay/left-hosts/done", false, (*Server).handleRelayLeftDone, delegatedDeny},
		{"GET /v1/hosts/{id}/ssh-access", false, (*Server).handleSSHAccessGet, delegatedDenyRead},
		{"POST /v1/hosts/{id}/ssh-access/off", false, (*Server).handleSSHAccessOff, delegatedDeny},
		{"POST /v1/hosts/{id}/ssh-access/on/terms", false, (*Server).handleSSHAccessOnTerms, delegatedDeny},
		{"POST /v1/hosts/{id}/ssh-access/on", false, (*Server).handleSSHAccessOn, delegatedDeny},
		{"POST /v1/hosts/{id}/session-requests", false, (*Server).handleHostSessionCreate, delegatedAllow},
		// api-v1 v1.155: a terminal that the person types in; never an agent's.
		{"POST /v1/hosts/{id}/terminals", false, (*Server).handleTerminalCreate, delegatedDeny},
		{"GET /v1/host-sessions/{id}/terminal", false, (*Server).handleTerminal, delegatedDenyRead},
		{"GET /v1/host-sessions/{id}", false, (*Server).handleHostSessionGet, delegatedAllow},
		{"GET /v1/host-sessions/{id}/page", false, (*Server).handleHostSessionPage, delegatedDenyRead},
		{"POST /v1/host-sessions/{id}/terms", false, (*Server).handleHostSessionTerms, delegatedDeny},
		{"POST /v1/host-sessions/{id}/approve", false, (*Server).handleHostSessionApprove, delegatedDeny},
		{"POST /v1/host-sessions/{id}/decline", false, (*Server).handleHostSessionDecline, delegatedDeny},
		{"POST /v1/host-sessions/{id}/end", false, (*Server).handleHostSessionEnd, delegatedAllow},
		{"POST /v1/host-sessions/{id}/commands", false, (*Server).handleHostSessionCommand, delegatedAllow},
		{"POST /v1/hosts/{id}/command-requests", false, (*Server).handleOwnCommandCreate, delegatedAllow},
		{"GET /v1/host-commands/{id}", false, (*Server).handleOwnCommandGet, delegatedAllow},
		{"GET /v1/host-commands/{id}/page", false, (*Server).handleOwnCommandPage, delegatedDenyRead},
		{"POST /v1/host-commands/{id}/terms", false, (*Server).handleOwnCommandTerms, delegatedDeny},
		{"POST /v1/host-commands/{id}/approve", false, (*Server).handleOwnCommandApprove, delegatedDeny},
		{"POST /v1/host-commands/{id}/decline", false, (*Server).handleOwnCommandDecline, delegatedDeny},
		{"POST /v1/host-commands/{id}/send", false, (*Server).handleOwnCommandSend, delegatedDeny},
		{"POST /v1/host-commands/{id}/delete", false, (*Server).handleOwnCommandDelete, delegatedDeny},
		// No session reaches these two: only the one-time token of a run's
		// container, so the policy for an agent's session never applies.
		{"GET /v1/sql-jobs/current", true, (*Server).handleSQLJobGet, delegatedAllow},
		{"PUT /v1/sql-jobs/current", true, (*Server).handleSQLJobPut, delegatedAllow},
		{"GET /v1/projects/{id}/registries", false, (*Server).handleRegistryList, delegatedAllow},
		{"PUT /v1/projects/{id}/registries/{host}", false, (*Server).handleRegistryPut, delegatedHandler},
		{"DELETE /v1/projects/{id}/registries/{host}", false, (*Server).handleRegistryDelete, delegatedHandler},
		// api-v1 v1.29 Connect GitHub: console only.
		{"POST /v1/projects/{id}/registries/github/start", false, (*Server).handleGitHubStart, delegatedDeny},
		{"POST /v1/auth/github/callback", false, (*Server).handleGitHubCallback, delegatedDeny},
		// api-v1 v1.31 connect requests: create decides in its handler; the page and decline are console only.
		{"POST /v1/projects/{id}/registries/github/requests", false, (*Server).handleConnectRequestCreate, delegatedHandler},
		{"GET /v1/registry-connect-requests/{request_id}", false, (*Server).handleConnectRequestGet, delegatedAllow},
		{"GET /v1/registry-connect-requests/{request_id}/page", false, (*Server).handleConnectRequestPage, delegatedDenyRead},
		{"POST /v1/registry-connect-requests/{request_id}/decline", false, (*Server).handleConnectRequestDecline, delegatedDeny},
		// api-v1 v1.76 setup requests: create decides in its handler (it only
		// stores a proposal); the read is for the agent too; the page,
		// approve and decline are console only.
		{"POST /v1/orgs/{id}/setup-requests", false, (*Server).handleSetupRequestCreate, delegatedHandler},
		{"GET /v1/setup-requests/{request_id}", false, (*Server).handleSetupRequestGet, delegatedAllow},
		{"GET /v1/setup-requests/{request_id}/page", false, (*Server).handleSetupRequestPage, delegatedDenyRead},
		{"POST /v1/setup-requests/{request_id}/approve", false, (*Server).handleSetupRequestApprove, delegatedDeny},
		{"POST /v1/setup-requests/{request_id}/decline", false, (*Server).handleSetupRequestDecline, delegatedDeny},
		// api-v1 v1.101: agents ask to remove dead hosts.
		{"POST /v1/orgs/{id}/removal-requests", false, (*Server).handleRemovalRequestCreate, delegatedHandler},
		{"GET /v1/removal-requests/{request_id}", false, (*Server).handleRemovalRequestGet, delegatedAllow},
		{"GET /v1/removal-requests/{request_id}/page", false, (*Server).handleRemovalRequestPage, delegatedDenyRead},
		{"POST /v1/removal-requests/{request_id}/approve", false, (*Server).handleRemovalRequestApprove, delegatedDeny},
		{"POST /v1/removal-requests/{request_id}/decline", false, (*Server).handleRemovalRequestDecline, delegatedDeny},
		// api-v1 v1.104: agents ask to approve the machines they prepared.
		{"POST /v1/orgs/{id}/host-approval-requests", false, (*Server).handleHostApprovalCreate, delegatedHandler},
		{"GET /v1/host-approval-requests/{request_id}", false, (*Server).handleHostApprovalGet, delegatedAllow},
		{"GET /v1/host-approval-requests/{request_id}/page", false, (*Server).handleHostApprovalPage, delegatedDenyRead},
		{"POST /v1/host-approval-requests/{request_id}/approve", false, (*Server).handleHostApprovalApprove, delegatedDeny},
		{"POST /v1/host-approval-requests/{request_id}/decline", false, (*Server).handleHostApprovalDecline, delegatedDeny},
		// api-v1 v1.29 image access, readiness and the host-policy snippet: console or delegated.
		{"GET /v1/projects/{id}/image-access", false, (*Server).handleImageAccess, delegatedAllow},
		{"GET /v1/projects/{id}/catalog/{name}/readiness", false, (*Server).handleReadiness, delegatedAllow},
		// api-v1 v1.32 item 3: readiness of a spec before the entry exists.
		{"POST /v1/projects/{id}/catalog/readiness", false, (*Server).handleReadinessSpec, delegatedAllow},
		{"GET /v1/projects/{id}/catalog/{name}/host-policy-snippet", false, (*Server).handleHostPolicySnippet, delegatedAllow},
		// api-v1 v1.33 item 7: the runner.toml lines that open a shared network to the project.
		{"GET /v1/projects/{id}/hosts/{host_id}/network-snippet", false, (*Server).handleNetworkSnippet, delegatedAllow},
		{"GET /v1/projects/{id}/image-tags", false, (*Server).handleImageTags, delegatedAllow},
		{"GET /v1/projects/{id}/image-digest", false, (*Server).handleImageDigest, delegatedAllow},
		// api-v1 v1.45: image versions, console only.
		{"GET /v1/projects/{id}/image-versions", false, (*Server).handleImageVersions, delegatedDenyRead},
		{"DELETE /v1/projects/{id}/image-versions/{version_id}", false, (*Server).handleImageVersionDelete, delegatedDeny},
		{"GET /v1/projects/{id}/files", false, (*Server).handleFileList, delegatedAllow},
		{"GET /v1/projects/{id}/files/{name}", false, (*Server).handleFileGet, delegatedAllow},
		{"PUT /v1/projects/{id}/files/{name}", false, (*Server).handleFilePut, delegatedHandler},
		{"DELETE /v1/projects/{id}/files/{name}", false, (*Server).handleFileDelete, delegatedHandler},
		{"POST /v1/projects/{id}/file-requests", false, (*Server).handleFileRequestCreate, delegatedHandler},
		{"GET /v1/file-requests/{request_id}", false, (*Server).handleFileRequestGet, delegatedAllow},
		{"GET /v1/file-requests/{request_id}/fill", false, (*Server).handleFileRequestFillPage, delegatedDenyRead},
		{"POST /v1/file-requests/{request_id}/fill", false, (*Server).handleFileRequestFill, delegatedDeny},
		{"POST /v1/file-requests/{request_id}/decline", false, (*Server).handleFileRequestDecline, delegatedDeny},
		{"GET /v1/projects/{id}/hosts", false, (*Server).handleHostList, delegatedAllow},
		{"GET /v1/projects/{id}/services", false, (*Server).handleProjectServices, delegatedAllow},
		{"GET /v1/projects/{id}/jobs", false, (*Server).handleProjectJobs, delegatedAllow},
		{"GET /v1/hosts/{id}", false, (*Server).handleHostGet, delegatedAllow},
		{"PATCH /v1/hosts/{id}", false, (*Server).handleHostPatch, delegatedDeny},
		{"DELETE /v1/hosts/{id}/credential", false, (*Server).handleHostRevoke, delegatedDeny},
		{"POST /v1/hosts/{id}/archive", false, (*Server).handleHostArchive, delegatedDeny},
		{"GET /v1/hosts/{id}/access", false, (*Server).handleAccessList, delegatedDenyRead},
		{"PUT /v1/hosts/{id}/access/{project_id}", false, (*Server).handleAccessPut, delegatedDeny},
		{"DELETE /v1/hosts/{id}/access/{project_id}", false, (*Server).handleAccessDelete, delegatedDeny},
		// api-v1 v1.35 item 2: the host edge, console only.
		{"GET /v1/hosts/{id}/edge", false, (*Server).handleEdgeGet, delegatedDenyRead},
		{"PUT /v1/hosts/{id}/edge", false, (*Server).handleEdgePut, delegatedDeny},
		// api-v1 v1.150: the edge's log.
		{"POST /v1/hosts/{id}/edge/logs", false, (*Server).handleEdgeLogs, delegatedDeny},
		// api-v1 v1.48: agent upgrades; the MCP server asks for confirm first.
		{"POST /v1/hosts/{id}/agent-upgrade", false, (*Server).handleAgentUpgrade, delegatedAllow},
		{"GET /v1/hosts/{id}/agent-upgrades", false, (*Server).handleAgentUpgrades, delegatedAllow},
		// api-v1 v1.49 items 3 and 4: alert settings and mounts. v1.60:
		// changing them is console only; MCP sends a console link.
		{"GET /v1/hosts/{id}/alert-settings", false, (*Server).handleAlertSettingsGet, delegatedAllow},
		{"PUT /v1/hosts/{id}/alert-settings", false, (*Server).handleAlertSettingsPut, delegatedDeny},
		{"GET /v1/hosts/{id}/disks", false, (*Server).handleHostDisks, delegatedAllow},
		// api-v1 v1.24 items 3 and 4: removed routes answer 410 for one release.
		{"GET /v1/hosts/{id}/shares", false, (*Server).handleSharesGone, delegatedAllow},
		{"GET /v1/hosts/{id}/shares/{project_id}", false, (*Server).handleSharesGone, delegatedAllow},
		{"PUT /v1/hosts/{id}/shares/{project_id}", false, (*Server).handleSharesGone, delegatedDeny},
		{"DELETE /v1/hosts/{id}/shares/{project_id}", false, (*Server).handleSharesGone, delegatedDeny},
		{"GET /v1/hosts/{id}/catalog-approvals", false, (*Server).handleApprovalsGone, delegatedAllow},
		{"POST /v1/hosts/{id}/catalog-approvals", false, (*Server).handleApprovalsGone, delegatedDeny},
		{"DELETE /v1/hosts/{id}/catalog-approvals/{entry_id}", false, (*Server).handleApprovalsGone, delegatedDeny},
		{"GET /v1/hosts/{id}/services", false, (*Server).handleServiceList, delegatedAllow},
		{"GET /v1/hosts/{id}/jobs", false, (*Server).handleHostJobs, delegatedAllow},
		{"GET /v1/services/{id}", false, (*Server).handleServiceGet, delegatedAllow},
		{"PATCH /v1/services/{id}", false, (*Server).handleServicePatch, delegatedDeny},
		{"PUT /v1/services/{id}/health-checks", false, (*Server).handleHealthPut, delegatedHandler},
		{"GET /v1/hosts/{id}/metrics", false, (*Server).handleMetrics, delegatedAllow},
		{"GET /v1/hosts/{id}/processes", false, (*Server).handleProcesses, delegatedAllow},
		{"GET /v1/services/{id}/health", false, (*Server).handleHealthHistory, delegatedAllow},
		{"POST /v1/hosts/{id}/snapshot", false, (*Server).handleSnapshot, delegatedAllow},
		// api-v1 v1.59 item 2: Docker usage, org owners and admins.
		{"POST /v1/hosts/{id}/docker-usage", false, (*Server).handleDockerUsage, delegatedAllow},
		// api-v1 v1.87: the report-only host check, org owners and admins.
		{"POST /v1/hosts/{id}/check", false, (*Server).handleHostCheck, delegatedAllow},
		// api-v1 v1.89: deleting images is the person's step, in the console.
		{"POST /v1/hosts/{id}/cleanup/images", false, (*Server).handleImageCleanup, delegatedDeny},
		{"POST /v1/services/{id}/probe", false, (*Server).handleProbe, delegatedAllow},
		{"POST /v1/confirmations/{confirmation_id}", false, (*Server).handleConfirmation, delegatedAllow},
		{"GET /v1/projects/{id}/audit", false, (*Server).handleAudit, delegatedAllow},
		{"GET /v1/projects/{id}/problems", false, (*Server).handleProjectProblems, delegatedAllow},
	}
}

// Patterns is the frozen route table, including the method.
func Patterns() []string {
	routes := contractRoutes()
	out := make([]string, len(routes))
	for i, rt := range routes {
		out[i] = rt.pattern
	}
	return out
}

// Handler is the REST mux. It does not serve the agent WebSocket.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, rt := range contractRoutes() {
		s.route(mux, rt)
	}
	s.route(mux, route{pattern: "/", public: true, fn: (*Server).handleNotFound})
	if !s.ConsoleEmbed {
		return mux
	}
	return s.withConsole(mux)
}

// refusesAgent says whether an agent's session is refused before the handler.
func (rt route) refusesAgent(method string) bool {
	return mutating(method) && rt.delegated == delegatedDeny || rt.delegated == delegatedDenyRead
}

func (s *Server) route(mux *http.ServeMux, rt route) {
	// The kit's access log wraps the route's handler directly, so it reads the
	// pattern the mux matched; the panic answer below is Deploybot's envelope.
	// The logger is read per request, as s.Log may be set after Handler.
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := httpx.NewRecorder(w)
		defer func() {
			if rec := recover(); rec != nil {
				s.logger().Error("panic", "route", r.Pattern)
				if sw.Status() == 0 {
					writeCode(sw, "error", "internal error")
				}
			}
		}()
		if strings.Contains(rt.pattern, " /v1/") && s.rejectMCPAudience(sw, r) {
			return
		}
		// Public routes have no delegated principal. A mutating deny route
		// refuses api_delegated before the handler, so the answer does not
		// depend on whether the path id exists.
		if !rt.public && rt.refusesAgent(r.Method) && s.rejectDelegated(sw, r, rt.pattern) {
			return
		}
		if !rt.public {
			// api-v1 v1.65: on the console host the bot_session cookie is the
			// credential when there is no Authorization header.
			cred, fromCookie := s.credential(r)
			sess, user, err := s.Auth.Authenticate(r.Context(), cred)
			if errors.Is(err, store.ErrUnauthorized) && !fromCookie {
				// oauth-v1 v1.7: the few reads that take a project_view token.
				if ctx, view, viewer, ok := s.projectView(r, rt.pattern); ok {
					if id, idErr := uuid.Parse(r.PathValue("id")); idErr != nil || id != *view.ProjectID {
						writeCode(sw, "not_found", "not found")
						return
					}
					r, sess, user, err = r.WithContext(ctx), view, viewer, nil
				}
			}
			if err != nil || (fromCookie && sess.Kind != store.KindConsole) {
				writeCode(sw, "unauthorized", "unauthorized")
				return
			}
			if fromCookie && mutating(r.Method) && !s.consoleWriteAllowed(r) {
				s.refuseCSRF(sw, r, &user, rt.pattern)
				return
			}
			if s.now().Sub(sess.LastSeenAt) > time.Minute {
				_ = s.Store.TouchSession(r.Context(), sess.ID, s.now())
			}
			ctx := authz.WithLookup(r.Context(), s.lookup)
			ctx = authz.WithHostLookup(ctx, s.hostLookup)
			ctx = audit.WithUnlockNote(withPrincipal(ctx, principal{User: user, Session: sess}))
			r = r.WithContext(ctx)
		}
		rt.fn(s, sw, r)
	})
	mux.HandleFunc(rt.pattern, func(w http.ResponseWriter, r *http.Request) {
		httpx.AccessLog(s.logger(), httpx.LogOptions{})(h).ServeHTTP(w, r)
	})
}

func (s *Server) hostLookup(ctx context.Context, userID, hostID uuid.UUID) (authz.Relation, error) {
	if _, ok := viewedProject(ctx); ok {
		return authz.Relation{}, nil // a project_view token has no host role
	}
	facts, err := s.Store.HostFacts(ctx, userID, hostID)
	if err != nil {
		return authz.Relation{}, err
	}
	access := make([]authz.Access, len(facts.Access))
	for i, a := range facts.Access {
		access[i] = authz.Access{ProjectID: a.ProjectID, Level: a.Level, Role: a.Role}
	}
	return authz.Relate(facts.OrgID, facts.OrgRole, access), nil
}

func (s *Server) lookup(ctx context.Context, userID, projectID uuid.UUID) (authz.ProjectFacts, error) {
	pa, err := s.projectAccess(ctx, projectID, userID)
	if errors.Is(err, store.ErrNotFound) {
		return authz.ProjectFacts{}, nil
	}
	if err != nil {
		return authz.ProjectFacts{}, err
	}
	return projectFacts(pa), nil
}

type principal struct {
	User    store.User
	Session store.Session
}

// agentKind says whether a session of this kind is an agent's: an AI app's, or
// the console's assistant. Ask it, never for one of the kinds, so that a check
// cannot forget the other (docs/spec-deploy-agent.md, "The assistant's
// principal"; TestAgentKindIsAskedInOnePlace).
func agentKind(kind string) bool {
	return kind == store.KindDelegated || kind == store.KindAssistant
}

func (p principal) agent() bool { return agentKind(p.Session.Kind) }

type principalKey struct{}

func withPrincipal(ctx context.Context, p principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

func principalFrom(ctx context.Context) (principal, bool) {
	p, ok := ctx.Value(principalKey{}).(principal)
	return p, ok
}

// lazyLimiter is an in-memory kit rate limiter made on first use, over the
// server's clock.
type lazyLimiter struct {
	once sync.Once
	l    *ratelimit.Limiter
}

func (z *lazyLimiter) limiter(now func() time.Time) *ratelimit.Limiter {
	z.once.Do(func() {
		l, err := ratelimit.New(ratelimit.NewMemStore(0), now)
		if err != nil {
			panic(err) // only for a nil store
		}
		z.l = l
	})
	return z.l
}

// registryAllow takes one registry lookup for key. When refused, wait is the
// time left in the window, at least a second. A limiter error refuses too.
func (s *Server) registryAllow(ctx context.Context, key string) (ok bool, wait time.Duration) {
	return s.registryLimits.allow(ctx, s.now, registry.LookupRule, key)
}

// allow takes one slot of rule for key, as registryAllow describes.
func (z *lazyLimiter) allow(ctx context.Context, now func() time.Time, rule ratelimit.Rule, key string) (ok bool, wait time.Duration) {
	ok, wait, err := z.limiter(now).Allow(ctx, rule, key)
	if err != nil {
		return false, time.Second
	}
	return ok, wait
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Server) logger() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

func (s *Server) logErr(err error) {
	msg := err.Error()
	if strings.Contains(msg, "://") {
		msg = "redacted"
	}
	s.logger().Error("request failed", "err", msg)
}

func (s *Server) handleNotFound(w http.ResponseWriter, _ *http.Request) {
	writeCode(w, "not_found", "not found")
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, []byte(`{"status":"ok"}`))
}

func mutating(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func viaKind(kind string) string {
	switch kind {
	case store.KindLegacyMCP, store.KindMCPAccess, store.KindMCPRefresh, store.KindDelegated, store.KindProjectView:
		return audit.ViaMCP
	case store.KindAssistant:
		return audit.ViaAssistant
	default:
		return audit.ViaConsole
	}
}

// rejectMCPAudience refuses a live MCP token on /v1/*.
// That is mcp_access, mcp_refresh, or a legacy mcp session that survived cut-over.
// A missing or unknown bearer is left for the route. Expired tokens are not live.
func (s *Server) rejectMCPAudience(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("Authorization") == "" {
		return false
	}
	sess, _, err := s.Auth.Authenticate(r.Context(), r.Header.Get("Authorization"))
	if err != nil {
		return false
	}
	if sess.Kind != store.KindMCPAccess && sess.Kind != store.KindMCPRefresh && sess.Kind != store.KindLegacyMCP {
		return false
	}
	writeCode(w, "invalid_token", "invalid token")
	return true
}

// rejectDelegated refuses a live api_delegated session on a console-only write.
// A missing or invalid bearer is left for the handler, so its error code stays
// the same. Project and host stay unset: a path id may not exist, and the
// audit foreign keys would reject it.
func (s *Server) rejectDelegated(w http.ResponseWriter, r *http.Request, pattern string) bool {
	if r.Header.Get("Authorization") == "" {
		return false
	}
	sess, user, err := s.Auth.Authenticate(r.Context(), r.Header.Get("Authorization"))
	if err != nil {
		return false
	}
	if !agentKind(sess.Kind) {
		return false
	}
	code := "forbidden"
	s.Audit.Record(r.Context(), store.AuditRow{
		ActorUserID: idPtr(user.ID),
		Via:         audit.ViaMCP,
		Action:      audit.ActionDelegatedDenied,
		Decision:    audit.DecisionDenied,
		ErrorCode:   &code,
		Detail:      map[string]any{"route": pattern},
	})
	writeCode(w, "forbidden", "forbidden")
	return true
}

func idPtr(id uuid.UUID) *uuid.UUID {
	v := id
	return &v
}

func (s *Server) deny(w http.ResponseWriter, r *http.Request, p principal, projectID, hostID, serviceID *uuid.UUID, action string, err error) {
	s.denyDetail(w, r, p, projectID, hostID, serviceID, action, nil, err)
}

// denyHost is deny for a host event: the audit row carries the host's org
// (api-v1 v1.24 item 8) and projectID when one applies. A caller who cannot
// see the host (not_found) gets a row with no org, host, project or service
// (review A4), as orgGate does, so it stays out of that org's audit; the
// host id is kept in the detail.
func (s *Server) denyHost(w http.ResponseWriter, r *http.Request, p principal, host store.Host, projectID, serviceID *uuid.UUID, action string, err error) {
	s.denyHostDetail(w, r, p, host, projectID, serviceID, action, nil, err)
}

// denyHostDetail is denyHost with an audit detail.
func (s *Server) denyHostDetail(w http.ResponseWriter, r *http.Request, p principal, host store.Host, projectID, serviceID *uuid.UUID, action string, detail map[string]any, err error) {
	var denied *authz.Denied
	if errors.As(err, &denied) && denied.Code == "not_found" {
		hidden := map[string]any{"host_id": host.ID.String()}
		for k, v := range detail {
			hidden[k] = v
		}
		s.denyRow(w, r, p, nil, nil, nil, nil, action, hidden, err)
		return
	}
	s.denyRow(w, r, p, idPtr(host.OrgID), projectID, idPtr(host.ID), serviceID, action, detail, err)
}

func (s *Server) denyDetail(w http.ResponseWriter, r *http.Request, p principal, projectID, hostID, serviceID *uuid.UUID, action string, detail map[string]any, err error) {
	s.denyRow(w, r, p, nil, projectID, hostID, serviceID, action, detail, err)
}

func (s *Server) denyRow(w http.ResponseWriter, r *http.Request, p principal, orgID, projectID, hostID, serviceID *uuid.UUID, action string, detail map[string]any, err error) {
	var denied *authz.Denied
	if errors.As(err, &denied) {
		if mutating(r.Method) && action != "" {
			code := denied.Code
			s.Audit.Record(r.Context(), store.AuditRow{
				ActorUserID: idPtr(p.User.ID),
				Via:         viaKind(p.Session.Kind),
				OrgID:       orgID,
				ProjectID:   projectID,
				HostID:      hostID,
				ServiceID:   serviceID,
				Action:      action,
				Decision:    audit.DecisionDenied,
				ErrorCode:   &code,
				Detail:      detail,
			})
		}
		writeCode(w, denied.Code, denied.Msg)
		return
	}
	s.logErr(err)
	writeCode(w, "error", "internal error")
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	s.writeErr(w, err, true)
}

// failInvite maps store errors the same way as fail. A database error can
// echo token_hash, so the log line does not include err.Error().
func (s *Server) failInvite(w http.ResponseWriter, err error) {
	s.writeErr(w, err, false)
}

func (s *Server) writeErr(w http.ResponseWriter, err error, log bool) {
	switch {
	case keysDown(err) != "":
		s.logKeysDown(err)
		writeCode(w, "unavailable", keysDown(err))
	case errors.Is(err, store.ErrNotFound):
		writeCode(w, "not_found", "not found")
	case errors.Is(err, store.ErrConflict):
		writeCode(w, "conflict", "conflict")
	case errors.Is(err, store.ErrUnauthorized):
		writeCode(w, "unauthorized", "unauthorized")
	case errors.Is(err, store.ErrOwner):
		writeCode(w, "forbidden", "forbidden")
	case errors.Is(err, store.ErrExpired):
		writeCode(w, "bad_request", "expired")
	case errors.Is(err, store.ErrState):
		writeCode(w, "conflict", "conflict")
	case errors.Is(err, store.ErrInvalid):
		writeCode(w, "bad_request", "bad request")
	default:
		// The kit's rules about people refuse with codes of their own (api-v1 v1.126).
		if status, code, ok := project.Status(err); ok {
			write(w, status, code, "", nil)
			return
		}
		if log {
			s.logErr(err)
		} else {
			s.logger().Error("request failed")
		}
		writeCode(w, "error", "internal error")
	}
}

func (s *Server) ownerErr(w http.ResponseWriter, r *http.Request, p principal, projectID *uuid.UUID, action string, err error) {
	s.ownerRefusal(w, r, p, nil, projectID, action, err)
}

// ownerRefusal maps ErrOwner (the owner's role cannot change, and the owner
// cannot be removed), and the kit's own refusal of the caller, to an audited forbidden for a project or an org.
// Anything else goes to fail.
func (s *Server) ownerRefusal(w http.ResponseWriter, r *http.Request, p principal, orgID, projectID *uuid.UUID, action string, err error) {
	_, code, _ := project.Status(err)
	if errors.Is(err, store.ErrOwner) || code == project.CodeForbidden {
		s.denyRow(w, r, p, orgID, projectID, nil, nil, action, nil, &authz.Denied{Code: "forbidden"})
		return
	}
	s.fail(w, err)
}

func (s *Server) require(w http.ResponseWriter, r *http.Request) (principal, bool) {
	p, ok := principalFrom(r.Context())
	if !ok {
		writeCode(w, "unauthorized", "unauthorized")
		return principal{}, false
	}
	return p, true
}

func (s *Server) pathID(w http.ResponseWriter, r *http.Request, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue(name))
	if err != nil {
		writeCode(w, "bad_request", "invalid id")
		return uuid.Nil, false
	}
	return id, true
}

func (s *Server) hostStatus(h store.Host) string {
	if s.Hub != nil {
		return s.Hub.Status(h, s.now())
	}
	if h.RevokedAt != nil {
		return "revoked"
	}
	if !h.AlwaysOn {
		return "asleep"
	}
	return "offline"
}

// hostView is a Host as the three host reads send it, with the agent
// update hint of api-v1 v1.34 item 2.
type hostView struct {
	store.Host
	LatestAgentVersion *string `json:"latest_agent_version"`
	UpdateAvailable    bool    `json:"update_available"`
	// AgentUpgradeAllowed and AgentUpgrade are api-v1 v1.48 item 4.
	AgentUpgradeAllowed bool              `json:"agent_upgrade_allowed"`
	AgentUpgrade        *agentUpgradeView `json:"agent_upgrade"`
	// SSHAccess is api-v1 v1.139, in the organization's list only: whether the
	// relay reaches the host (sshReach).
	SSHAccess string `json:"ssh_access,omitempty"`
	// SSHSession is the host's session that is opening or open, for a person
	// (api-v1 v1.140).
	SSHSession *uuid.UUID `json:"ssh_session,omitempty"`
}

// withUpdateHint adds latest_agent_version (null when unset),
// update_available (the host's agent_version is a lower X.Y.Z; always
// false for a revoked host), agent_upgrade_allowed and agent_upgrade, the
// host's newest upgrade row (last; nil for none).
func (s *Server) withUpdateHint(h store.Host, last *store.AgentUpgrade) hostView {
	return s.withUpdateHintAt(h, last, s.latestAgentVersion())
}

// withUpdateHintAt is withUpdateHint against a latest version the caller
// read once (api-v1 v1.62).
func (s *Server) withUpdateHintAt(h store.Host, last *store.AgentUpgrade, latest string) hostView {
	allowed := agentUpgradeAllowed(h)
	// api-v1 v1.44: host files are listed by their own route, never on a
	// Host; v1.48: nor is programs.agent_upgrade; v1.50: nor is
	// programs.host_network; v1.63: nor is programs.image_healthcheck_policy;
	// v1.86: nor is programs.remove_prev; v1.88: nor is
	// programs.listener_activity; v1.89: nor is programs.image_cleanup;
	// v1.150: nor is programs.edge_logs.
	// Every Host answer goes through here (hostViews, hostRead).
	if h.Programs != nil && (h.Programs.HostFiles != nil || h.Programs.AgentUpgrade || h.Programs.HostNetwork || h.Programs.ImageHealthcheckPolicy || h.Programs.RemovePrev || h.Programs.ListenerActivity || h.Programs.EdgeLogs || h.Programs.LogLimits || h.Programs.ImageCleanup != nil || h.Programs.ImagePatterns != nil) {
		cp := *h.Programs
		cp.HostFiles = nil
		cp.AgentUpgrade = false
		cp.HostNetwork = false
		cp.ImageHealthcheckPolicy = false
		cp.RemovePrev = false
		cp.ListenerActivity = false
		cp.EdgeLogs = false
		cp.LogLimits = false
		cp.ImageCleanup = nil
		// api-v1 v1.51: image patterns only through the policy route.
		cp.ImagePatterns = nil
		h.Programs = &cp
	}
	// api-v1 v1.132: the region's place. A copy, since the store may share it.
	if h.Specs != nil && h.Specs.Provider != nil && h.Specs.Region != nil {
		cp := *h.Specs
		cp.Place = regions.Lookup(*cp.Provider, *cp.Region)
		h.Specs = &cp
	}
	v := hostView{Host: h, AgentUpgradeAllowed: allowed}
	if last != nil {
		view := upgradeView(*last)
		v.AgentUpgrade = &view
	}
	if latest != "" {
		v.LatestAgentVersion = &latest
		v.UpdateAvailable = h.RevokedAt == nil && agentversion.Older(h.AgentVersion, latest)
	}
	return v
}

func (s *Server) hostViews(ctx context.Context, hosts []store.Host) ([]hostView, error) {
	ids := make([]uuid.UUID, len(hosts))
	for i, h := range hosts {
		ids[i] = h.ID
	}
	latest, err := s.Store.LatestAgentUpgrades(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]hostView, len(hosts))
	// api-v1 v1.62: one latest version for the whole list.
	latestAgent := s.latestAgentVersion()
	for i, h := range hosts {
		var last *store.AgentUpgrade
		if row, ok := latest[h.ID]; ok {
			last = &row
		}
		out[i] = s.withUpdateHintAt(h, last, latestAgent)
	}
	return out, nil
}

func (s *Server) auditOK(ctx context.Context, p principal, row store.AuditRow) {
	row.ActorUserID = idPtr(p.User.ID)
	if row.Via == "" {
		row.Via = viaKind(p.Session.Kind)
	}
	if row.Decision == "" {
		row.Decision = audit.DecisionAllowed
	}
	s.Audit.Record(ctx, row)
}
