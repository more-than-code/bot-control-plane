package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/humancheck"
	"github.com/more-than-code/product-kit/server/llm/anthropic"
	"github.com/more-than-code/product-kit/server/storage"
	"github.com/more-than-code/product-kit/server/usage/price"
)

// Saving the server's own keys on the Server settings page (api-v1 v1.118,
// docs/spec-server-keys-in-console.md). A saved value is read once, at the next
// start, and the host's file always wins.

// Why a saved group is not in use.
const (
	unusedHost       = "host"       // the host sets one of its names
	unusedUnreadable = "unreadable" // it does not open with this secrets key
	unusedInvalid    = "invalid"    // the server cannot run with it
)

const (
	// robotCheckAction is the action the form gives the Turnstile box.
	robotCheckAction = "server-settings"

	serverSettingsPage         = "/server-settings"
	serverSettingsNoticeWindow = 7 * 24 * time.Hour
	supportKeyNoticeWindow     = 30 * 24 * time.Hour
	msgSavedOnHost             = "this is set on the host, in the server's own settings file"
	msgSavedNeedsEmail         = "the robot check needs email sign-in, which is off on this server"
	msgSavedNeedsConsole       = "the assistant needs the console in this server"
	msgSupportKeyRefused       = "Anthropic did not accept this key; check it, and the billing and spending limit of its account"
	msgSupportKeyNoModel       = "this key cannot use the assistant's model"
	msgSupportKeyUnavailable   = "Anthropic could not be asked about this key; nothing was saved"
	msgSavedNeedsReports       = "pictures of reports need the reports, which are off on this server"
	msgFilesSignIn             = "Supabase did not accept this account; check the email and the password"
	msgFilesRole               = "the account's role is not deploybot_storage; run the setup of the storage first"
	msgFilesRefused            = "the account signs in, but it cannot use the bucket deploybot-reports; check the setup of the storage"
	msgFilesUnavailable        = "Supabase could not be asked about this account; nothing was saved"
	msgRobotCheckRefused       = "Cloudflare did not accept these keys"
	msgRobotCheckUnavailable   = "Cloudflare could not be asked about these keys; nothing was saved"
	settingsNonceLen           = 12
	settingsPurposeRead        = "read"
	settingsPurposeSave        = "save"
	settingsPurposeClear       = "clear"
)

// SavedSettings is what this process did with the saved settings at its start.
type SavedSettings struct {
	host   map[string]bool   // groups the host sets
	unused map[string]string // groups saved but not used, and why
	sealed map[string][]byte // what was stored, by name
}

// UseSavedSettings reads the settings saved in the console and answers those to
// run with. It never stops the start: a group that cannot be used is skipped
// with one log line that holds no value. host is the configuration of the host
// alone; valid says whether the server can run with a configuration.
func UseSavedSettings(ctx context.Context, st store.ServerSettingStore, box *seal.Box, host config.Config, valid func(config.Config) error, log *slog.Logger) (map[string]string, *SavedSettings) {
	saved := &SavedSettings{host: map[string]bool{}, unused: map[string]string{}}
	for _, g := range config.SavedGroups {
		saved.host[g.ID] = host.Sets(g)
	}
	sealed, err := st.ServerSettings(ctx)
	if err != nil {
		log.Error("settings saved in the console were not read; starting without them", "sqlstate", dbErrCode(err))
		return nil, saved
	}
	saved.sealed = sealed
	use := map[string]string{}
	for _, g := range config.SavedGroups {
		if !anySaved(sealed, g) {
			continue
		}
		values, reason := openSaved(sealed, box, g)
		switch {
		case saved.host[g.ID]:
			reason = unusedHost
		case reason != "":
		case g.Check(values) != nil || valid(host.WithSaved(values)) != nil:
			reason = unusedInvalid
		}
		if reason != "" {
			saved.unused[g.ID] = reason
			log.Warn("a setting saved in the console is not used", "group", g.ID, "reason", reason)
			continue
		}
		for name, v := range values {
			use[name] = v
		}
		log.Info("a setting saved in the console is in use", "group", g.ID)
	}
	return use, saved
}

func anySaved(sealed map[string][]byte, g config.SavedGroup) bool {
	for _, name := range g.Names {
		if _, ok := sealed[name]; ok {
			return true
		}
	}
	return false
}

func openSaved(sealed map[string][]byte, box *seal.Box, g config.SavedGroup) (map[string]string, string) {
	values := map[string]string{}
	for _, name := range g.Names {
		raw, ok := sealed[name]
		if !ok {
			continue
		}
		if len(raw) <= settingsNonceLen {
			return nil, unusedUnreadable
		}
		plain, err := box.Open(seal.ServerSettingAAD(name), raw[:settingsNonceLen], raw[settingsNonceLen:])
		if err != nil {
			return nil, unusedUnreadable
		}
		values[name] = string(plain)
	}
	return values, ""
}

// hostSets reports whether the host set the group when this process started.
func (v *SavedSettings) hostSets(g config.SavedGroup) bool { return v != nil && v.host[g.ID] }

// changed reports whether the group was saved or cleared since the start.
func (v *SavedSettings) changed(g config.SavedGroup, now map[string][]byte) bool {
	for _, name := range g.Names {
		var start []byte
		if v != nil {
			start = v.sealed[name]
		}
		if !bytes.Equal(start, now[name]) {
			return true
		}
	}
	return false
}

// settingView is a setting with where it is kept. Set, Source and Value say
// what this process runs with; Origin says where the value is now, so a
// setting that is still Set with no Origin was cleared since the start.
type settingView struct {
	config.Setting
	Origin   string `json:"origin,omitempty"`   // host or console
	Editable bool   `json:"editable,omitempty"` // may be saved in the console
	Pending  string `json:"pending,omitempty"`  // restart or unused
	Reason   string `json:"reason,omitempty"`   // why it is unused
}

func (s *Server) settingViews(ctx context.Context) ([]settingView, error) {
	now, err := s.Store.ServerSettings(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]settingView, 0, len(s.Settings))
	for _, setting := range s.Settings {
		v := settingView{Setting: setting}
		if v.Set {
			v.Origin = "host"
		}
		g, listed := config.SavedGroupOf(v.Name)
		if !listed {
			out = append(out, v)
			continue
		}
		_, saved := now[v.Name]
		if s.Saved.hostSets(g) {
			if saved {
				v.Pending, v.Reason = "unused", unusedHost
			}
			out = append(out, v)
			continue
		}
		v.Editable, v.Source, v.Origin = true, "", ""
		if saved {
			v.Origin = "console"
		}
		if g.ID == config.SavedAssistantActions {
			// Read as it is needed (assistantActions), so what is saved is what runs.
			v.Set, v.Value, v.Default = false, "", config.AssistantActionsOff
			if saved {
				values, reason := openSaved(now, s.Secrets, g)
				if reason != "" || g.Check(values) != nil {
					v.Pending, v.Reason = "unused", cmp.Or(reason, unusedInvalid)
				} else {
					v.Set, v.Value, v.Default = true, values[v.Name], ""
				}
			}
			out = append(out, v)
			continue
		}
		if s.Saved.changed(g, now) {
			v.Pending = "restart"
		} else if s.Saved != nil && s.Saved.unused[g.ID] != "" {
			v.Pending, v.Reason = "unused", s.Saved.unused[g.ID]
		}
		out = append(out, v)
	}
	return out, nil
}

// writeSettings is the answer of read, save and clear.
func (s *Server) writeSettings(w http.ResponseWriter, r *http.Request) {
	views, err := s.settingViews(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	visitors, err := s.visitorChatsView(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeOK(w, http.StatusOK, map[string]any{"features": s.settingsFeatures(), "settings": views, "visitor_chats": visitors})
}

// settingsPurpose is what a passkey check of the page is for: opening it, or
// saving or clearing one group. A check made for one is refused for another.
func settingsPurpose(purpose, group string) (string, config.SavedGroup, bool) {
	if purpose == "" || purpose == settingsPurposeRead {
		return settingsPurposeRead, config.SavedGroup{}, group == ""
	}
	g, ok := config.FindSavedGroup(group)
	return purpose + " " + group, g, ok && (purpose == settingsPurposeSave || purpose == settingsPurposeClear)
}

// settingsRefusal is why the group cannot be saved or cleared on this server,
// whatever the values, or "".
func (s *Server) settingsRefusal(purpose string, g config.SavedGroup) (code, msg string) {
	switch {
	case s.Saved.hostSets(g):
		return "conflict", msgSavedOnHost
	case purpose != settingsPurposeSave:
		return "", ""
	case s.Secrets == nil:
		return "unavailable", errSecretsKey.Error()
	case g.ID == config.SavedRobotCheck && !s.emailSignInOn():
		return "unavailable", msgSavedNeedsEmail
	case (g.ID == config.SavedSupportAgent || g.ID == config.SavedAssistantActions) && !s.ConsoleEmbed:
		return "unavailable", msgSavedNeedsConsole
	case g.ID == config.SavedReportPictures && s.Feedback == nil:
		return "unavailable", msgSavedNeedsReports
	}
	return "", ""
}

func (s *Server) emailSignInOn() bool {
	accounts := s.Auth.Accounts()
	return accounts != nil && accounts.EmailOn()
}

// finishSettingsCheck uses up the passkey check made for purpose. It writes
// the refusal itself; the caller has checked the owner.
func (s *Server) finishSettingsCheck(w http.ResponseWriter, r *http.Request, p principal, purpose string, credential []byte) bool {
	svc, user, ok := s.settingsPasskeys(w, r, p)
	if !ok {
		return false
	}
	if len(user.Passkeys) == 0 {
		writeCode(w, "conflict", msgPasskeyFirst)
		return false
	}
	used, err := svc.FinishSettings(p.Session.ID, user, purpose, credential)
	if err != nil {
		s.refusePasskeyCheck(w, r, p, err)
		return false
	}
	s.touchPasskey(r.Context(), used)
	return true
}

// settingChange is what an audit row says of a change beside its group: the
// amounts before and after, for a setting that is not a secret.
type settingChange struct {
	From *int64 `json:"from_micro_usd"`
	To   *int64 `json:"to_micro_usd"`
}

func (s *Server) auditSetting(r *http.Request, p principal, action string, g config.SavedGroup, refusal string, change settingChange) {
	row := store.AuditRow{Action: action, Detail: map[string]any{"group": g.ID, "settings": g.Names}}
	if g.ID == config.SavedVisitorChats {
		row.Detail["from_micro_usd"], row.Detail["to_micro_usd"] = change.From, change.To
	}
	if refusal != "" {
		row.Decision, row.ErrorCode = audit.DecisionDenied, &refusal
	}
	s.auditOK(context.WithoutCancel(r.Context()), p, row)
}

// handleServerSettingsSave is POST /v1/server-settings/save. The order matters:
// the owner, then the passkey, then the values, and the provider last, so that a
// refused save asks nobody. The names come first only to know the group.
func (s *Server) handleServerSettingsSave(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	if !s.requireServerOwner(w, r, p) {
		return
	}
	var body struct {
		Credential json.RawMessage   `json:"credential"`
		Values     map[string]string `json:"values"`
		Proof      string            `json:"proof"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	g, ok := groupOfNames(body.Values)
	if !ok {
		writeCode(w, "validation", "values must hold the settings of one group that can be saved here")
		return
	}
	if !s.finishSettingsCheck(w, r, p, settingsPurposeSave+" "+g.ID, body.Credential) {
		return
	}
	refuse := func(code, msg string) {
		s.auditSetting(r, p, audit.ActionServerSettingsSave, g, code, settingChange{})
		writeCode(w, code, msg)
	}
	if code, msg := s.settingsRefusal(settingsPurposeSave, g); code != "" {
		refuse(code, msg)
		return
	}
	for name, v := range body.Values {
		body.Values[name] = strings.TrimSpace(v)
	}
	if err := g.Check(body.Values); err != nil {
		refuse("validation", err.Error())
		return
	}
	var change settingChange
	if g.ID == config.SavedVisitorChats {
		now, err := s.visitorChatsView(r.Context())
		if err != nil {
			s.fail(w, err)
			return
		}
		amount, _ := price.ParseUSD(body.Values[config.VisitorChatsDayName]) // checked above
		if !now.Key {
			refuse("unavailable", msgVisitorsNotConnected)
			return
		}
		if msg := now.tooSmall(amount); msg != "" {
			refuse("validation", msg)
			return
		}
		change = settingChange{From: now.before(), To: &amount}
	}
	sealed := map[string][]byte{}
	for name, v := range body.Values {
		nonce, ciphertext, err := s.Secrets.Seal(seal.ServerSettingAAD(name), []byte(v))
		if err != nil {
			s.fail(w, err)
			return
		}
		sealed[name] = append(nonce, ciphertext...)
	}
	if g.ID == config.SavedRobotCheck {
		if code, msg := s.proveRobotCheck(r.Context(), body.Values["BOT_API_TURNSTILE_SECRET_KEY"], body.Proof); code != "" {
			refuse(code, msg)
			return
		}
	}
	if g.ID == config.SavedSupportAgent {
		if code, msg := s.proveSupportKey(r.Context(), body.Values[config.AssistantAPIKeyName]); code != "" {
			refuse(code, msg)
			return
		}
	}
	if g.ID == config.SavedReportPictures {
		if code, msg := s.proveReportFiles(r.Context(), body.Values); code != "" {
			refuse(code, msg)
			return
		}
	}
	if err := s.Store.SaveServerSettings(r.Context(), sealed, p.User.ID, s.now()); err != nil {
		s.fail(w, err)
		return
	}
	s.auditSetting(r, p, audit.ActionServerSettingsSave, g, "", change)
	if g.ID == config.SavedSupportAgent {
		s.mailAccount(r.Context(), p.User, account.ProtectionMail{Kind: account.MailSupportKeySaved})
	}
	s.writeSettings(w, r)
}

// groupOfNames is the one group all names belong to.
func groupOfNames(values map[string]string) (config.SavedGroup, bool) {
	var group config.SavedGroup
	for name := range values {
		g, ok := config.SavedGroupOf(name)
		if !ok || group.ID != "" && group.ID != g.ID {
			return config.SavedGroup{}, false
		}
		group = g
	}
	return group, group.ID != ""
}

// proveRobotCheck asks Cloudflare whether proof, the token of the box shown
// with the site key, passes with secret on the console's own host.
func (s *Server) proveRobotCheck(ctx context.Context, secret, proof string) (code, msg string) {
	newCheck := s.NewRobotCheck
	if newCheck == nil {
		newCheck = humancheck.NewTurnstile
	}
	console, err := url.Parse(s.ConsoleOrigin)
	if err != nil {
		return "unavailable", msgRobotCheckUnavailable
	}
	checker, err := newCheck(secret, console.Hostname())
	if err != nil {
		return "unavailable", msgRobotCheckUnavailable
	}
	passed, err := checker.Check(ctx, robotCheckAction, proof)
	switch {
	case err != nil && errors.Is(err, humancheck.ErrSecretKey):
		return "validation", msgRobotCheckRefused
	case err != nil:
		s.logger().Warn("robot check keys could not be checked", "err", err)
		return "unavailable", msgRobotCheckUnavailable
	case !passed:
		return "validation", msgRobotCheckRefused
	}
	return "", ""
}

// proveSupportKey asks Anthropic whether the key can use the agent's model. A
// pass does not promise that a chat will work: the account may be at a limit.
func (s *Server) proveSupportKey(ctx context.Context, key string) (code, msg string) {
	if s.CheckSupportKey == nil {
		return "unavailable", msgSupportKeyUnavailable
	}
	err := s.CheckSupportKey(ctx, key)
	switch {
	case err == nil:
		return "", ""
	case errors.Is(err, anthropic.ErrKeyRefused):
		return "validation", msgSupportKeyRefused
	case errors.Is(err, anthropic.ErrModelUnavailable):
		return "validation", msgSupportKeyNoModel
	}
	s.logger().Warn("the assistant's key could not be checked", "err", err)
	return "unavailable", msgSupportKeyUnavailable
}

// proveReportFiles signs in to the storage with the settings and tries it.
func (s *Server) proveReportFiles(ctx context.Context, values map[string]string) (code, msg string) {
	if s.CheckReportFiles == nil {
		return "unavailable", msgFilesUnavailable
	}
	err := s.CheckReportFiles(ctx, values)
	if err == nil {
		return "", ""
	}
	s.logger().Warn("the storage of the report pictures could not be used", "err", err)
	var answer *storage.Error
	switch {
	case errors.Is(err, storage.ErrSignIn):
		return "validation", msgFilesSignIn
	case errors.Is(err, storage.ErrRole):
		return "validation", msgFilesRole
	case !errors.As(err, &answer), answer.Status >= 400 && answer.Status < 500 && answer.Status != http.StatusTooManyRequests:
		return "validation", msgFilesRefused
	}
	return "unavailable", msgFilesUnavailable
}

// handleServerSettingsClear is POST /v1/server-settings/clear.
func (s *Server) handleServerSettingsClear(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	if !s.requireServerOwner(w, r, p) {
		return
	}
	var body struct {
		Credential json.RawMessage `json:"credential"`
		Group      string          `json:"group"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	g, ok := config.FindSavedGroup(body.Group)
	if !ok {
		writeCode(w, "validation", "unknown group")
		return
	}
	if !s.finishSettingsCheck(w, r, p, settingsPurposeClear+" "+g.ID, body.Credential) {
		return
	}
	if code, msg := s.settingsRefusal(settingsPurposeClear, g); code != "" {
		s.auditSetting(r, p, audit.ActionServerSettingsClear, g, code, settingChange{})
		writeCode(w, code, msg)
		return
	}
	var change settingChange
	if g.ID == config.SavedVisitorChats {
		saved, err := s.visitorDay(r.Context())
		if err != nil {
			s.fail(w, err)
			return
		}
		change.From = saved
	}
	had, err := s.Store.ClearServerSettings(r.Context(), g.Names)
	if err != nil {
		s.fail(w, err)
		return
	}
	if had {
		s.auditSetting(r, p, audit.ActionServerSettingsClear, g, "", change)
		if g.ID == config.SavedSupportAgent {
			s.mailAccount(r.Context(), p.User, account.ProtectionMail{Kind: account.MailSupportKeyCleared})
		}
	}
	s.writeSettings(w, r)
}

// serverSettingsNotices are the bell items of the last 7 days for the owner, 30
// for the support agent's key: a setting of the server was saved or cleared
// from their account.
func (s *Server) serverSettingsNotices(ctx context.Context, userID uuid.UUID) ([]notification, error) {
	rows, err := s.Store.ListServerSettingsAudit(ctx, userID, s.now().Add(-supportKeyNoticeWindow), 500)
	if err != nil {
		return nil, err
	}
	var out []notification
	for _, row := range rows {
		var d struct {
			Group string `json:"group"`
			settingChange
		}
		_ = json.Unmarshal(row.Detail, &d)
		name := map[string]string{
			config.SavedRobotCheck:          "robot check keys",
			config.SavedAgentReleaseWebhook: "agent release webhook secret",
			config.SavedSupportAgent:        "assistant key",
			config.SavedAssistantActions:    "who the assistant may prepare changes for",
			config.SavedReportPictures:      "report pictures",
			config.SavedVisitorChats:        "daily limit of the visitors' chats",
		}[d.Group]
		if row.Decision != audit.DecisionAllowed || name == "" {
			continue
		}
		if d.Group != config.SavedSupportAgent && row.At.Before(s.now().Add(-serverSettingsNoticeWindow)) {
			continue
		}
		n := notification{Key: "server_settings:" + row.ID, Href: serverSettingsPage, At: row.At.UTC(), Label: d.Group}
		if row.Action == audit.ActionServerSettingsSave {
			n.Kind, n.Title = "server_setting_saved", "Saved in Server settings: "+name
		} else {
			n.Kind, n.Title = "server_setting_cleared", "Cleared in Server settings: "+name
		}
		n.Detail = "It takes effect when the server restarts. If this was not you, remove passkeys you do not know and sign out everywhere."
		if d.Group == config.SavedSupportAgent && row.Action == audit.ActionServerSettingsSave {
			n.Detail = "It takes effect when the server restarts. If this was not you, clear the key, remove passkeys you do not know and sign out everywhere."
		}
		if d.Group == config.SavedAssistantActions {
			n.Detail = "It is in effect now. If this was not you, turn it off, remove passkeys you do not know and sign out everywhere."
		}
		if d.Group == config.SavedVisitorChats {
			n.AmountFrom, n.AmountTo = d.From, d.To
			n.Detail = "The demo server takes it within a few minutes. If this was not you, remove passkeys you do not know and sign out everywhere."
			if d.To != nil {
				n.Title += ", " + dollarText(*d.To) + " a day"
			}
			if d.From != nil {
				n.Detail = "It was " + dollarText(*d.From) + " a day. " + n.Detail
			}
		}
		out = append(out, n)
	}
	return out, nil
}
