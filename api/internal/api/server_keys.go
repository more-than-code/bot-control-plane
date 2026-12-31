package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/kms"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/humancheck"
	"github.com/more-than-code/product-kit/server/llm/anthropic"
	"github.com/more-than-code/product-kit/server/settings"
	"github.com/more-than-code/product-kit/server/storage"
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
	// The console has its own words for the first four, by their text (console/src/lib/owner-settings.ts).
	msgFilesKey              = "Cloudflare did not accept this key; check its ID and its secret"
	msgFilesNoAccess         = "this key cannot use this bucket; check the bucket's name, and that the key has Object Read & Write for it"
	msgFilesNoBucket         = "this account has no bucket with this name"
	msgFilesEveryBucket      = "This key opens every bucket. Make one for this bucket only."
	msgFilesUnavailable      = "Cloudflare R2 did not answer for this account; check the account's id; nothing was saved"
	msgRobotCheckRefused     = "Cloudflare did not accept these keys"
	msgRobotCheckUnavailable = "Cloudflare could not be asked about these keys; nothing was saved"
	settingsPurposeRead      = "read"
	settingsPurposeSave      = "save"
	settingsPurposeClear     = "clear"
)

// SavedSettings is what this process did with the saved settings at its start.
type SavedSettings struct {
	host   map[string]bool                // groups the host sets
	unused map[string]string              // groups saved but not used, and why
	sealed map[string]store.SealedSetting // what was stored, by name
}

// UseSavedSettings reads the settings saved in the console and answers those to
// run with. A group that cannot be used is skipped with one log line that holds
// no value; only AWS being away is an error, since nothing is wrong with a value
// then and the start is tried again. host is the configuration of the host
// alone; valid says whether the server can run with a configuration.
func UseSavedSettings(ctx context.Context, st store.ServerSettingStore, box *seal.Keeper, host config.Config, valid func(config.Config) error, log *slog.Logger) (map[string]string, *SavedSettings, error) {
	saved := &SavedSettings{host: map[string]bool{}, unused: map[string]string{}}
	for _, g := range config.SavedGroups {
		saved.host[g.ID] = host.Sets(g)
	}
	sealed, err := st.ServerSettings(ctx)
	if err != nil {
		log.Error("settings saved in the console were not read; starting without them", "sqlstate", dbErrCode(err))
		return nil, saved, nil
	}
	saved.sealed = sealed
	use := map[string]string{}
	for _, g := range config.SavedGroups {
		if !anySaved(sealed, g) {
			continue
		}
		values, reason, err := openSaved(ctx, sealed, box, g)
		if kms.Down(err) {
			return nil, nil, err
		}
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
	return use, saved, nil
}

func anySaved(sealed map[string]store.SealedSetting, g config.SavedGroup) bool {
	for _, name := range g.Names {
		if _, ok := sealed[name]; ok {
			return true
		}
	}
	return false
}

// openSaved opens the saved values of a group. reason says why they can't be
// used, and err what was wrong.
func openSaved(ctx context.Context, sealed map[string]store.SealedSetting, box *seal.Keeper, g config.SavedGroup) (values map[string]string, reason string, err error) {
	values = map[string]string{}
	for _, name := range g.Names {
		row, ok := sealed[name]
		if !ok {
			continue
		}
		plain, err := box.Open(ctx, seal.ServerSettingAAD(name), row.Value())
		if err != nil {
			return nil, unusedUnreadable, err
		}
		values[name] = string(plain)
	}
	return values, "", nil
}

// hostSets reports whether the host set the group when this process started.
func (v *SavedSettings) hostSets(g config.SavedGroup) bool { return v != nil && v.host[g.ID] }

// changed reports whether the group was saved or cleared since the start. The
// sealed bytes don't tell: they change too when the server locks a value for
// other keys, which leaves the time it was saved.
func (v *SavedSettings) changed(g config.SavedGroup, now map[string]store.SealedSetting) bool {
	for _, name := range g.Names {
		var start store.SealedSetting
		if v != nil {
			start = v.sealed[name]
		}
		if !start.At.Equal(now[name].At) {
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
				values, reason, _ := openSaved(ctx, now, s.Secrets, g)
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
	sections, err := s.sectionViews(r.Context(), visitors)
	if err != nil {
		s.fail(w, err)
		return
	}
	keys, err := s.keysView(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeOK(w, http.StatusOK, map[string]any{"keys": keys, "features": s.settingsFeatures(), "sections": sections, "settings": views, "visitor_chats": visitors})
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

func (s *Server) auditSetting(r *http.Request, p principal, action string, g config.SavedGroup, refusal string) {
	row := store.AuditRow{Action: action, Detail: map[string]any{"group": g.ID, "settings": g.Names}}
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
		// A section's limits, in place of values (api-v1 v1.142).
		Section string            `json:"section"`
		Changes []settings.Change `json:"changes"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Section != "" && len(body.Values) == 0 {
		s.saveLimits(w, r, p, body.Section, body.Changes, body.Credential)
		return
	}
	g, ok := groupOfNames(body.Values)
	if !ok || body.Section != "" || len(body.Changes) > 0 {
		writeCode(w, "validation", "values must hold the settings of one group that can be saved here")
		return
	}
	if !s.finishSettingsCheck(w, r, p, settingsPurposeSave+" "+g.ID, body.Credential) {
		return
	}
	refuse := func(code, msg string) {
		s.auditSetting(r, p, audit.ActionServerSettingsSave, g, code)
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
	sealed := map[string]seal.Sealed{}
	for name, v := range body.Values {
		one, err := s.Secrets.Seal(r.Context(), seal.ServerSettingAAD(name), []byte(v))
		if err != nil {
			s.fail(w, err)
			return
		}
		sealed[name] = one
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
	if len(g.Retired) > 0 {
		if _, err := s.Store.ClearServerSettings(r.Context(), g.Retired); err != nil {
			// They are not read, and the next save tries again.
			s.logger().Warn("values saved under a group's old names were not deleted", "group", g.ID, "sqlstate", dbErrCode(err))
		}
	}
	s.auditSetting(r, p, audit.ActionServerSettingsSave, g, "")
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

// proveReportFiles tries the storage with the settings.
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
	case errors.Is(err, errEveryBucket):
		return "validation", msgFilesEveryBucket
	case !errors.As(err, &answer):
		return "validation", msgFilesNoAccess
	case answer.Code == "NoSuchBucket":
		return "validation", msgFilesNoBucket
	case answer.Code == "AccessDenied":
		return "validation", msgFilesNoAccess
	case answer.Status >= 400 && answer.Status < 500 && answer.Status != http.StatusTooManyRequests:
		return "validation", msgFilesKey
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
		s.auditSetting(r, p, audit.ActionServerSettingsClear, g, code)
		writeCode(w, code, msg)
		return
	}
	had, err := s.Store.ClearServerSettings(r.Context(), slices.Concat(g.Names, g.Retired))
	if err != nil {
		s.fail(w, err)
		return
	}
	if had {
		s.auditSetting(r, p, audit.ActionServerSettingsClear, g, "")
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
			Group   string        `json:"group"`
			Section string        `json:"section"`
			Changes []limitChange `json:"changes"`
			// The visitors' amount had a group of its own until v1.142.
			From *int64 `json:"from_micro_usd"`
			To   *int64 `json:"to_micro_usd"`
		}
		_ = json.Unmarshal(row.Detail, &d)
		name := map[string]string{
			config.SavedRobotCheck:          "robot check keys",
			config.SavedAgentReleaseWebhook: "agent release webhook secret",
			config.SavedSupportAgent:        "assistant key",
			config.SavedAssistantActions:    "who the assistant may prepare changes for",
			config.SavedReportPictures:      "report pictures",
			config.SectionVisitorChats:      "daily limit of the visitors' chats",
		}[d.Group]
		if row.Decision != audit.DecisionAllowed || name == "" && d.Section == "" {
			continue
		}
		if d.Group != config.SavedSupportAgent && row.At.Before(s.now().Add(-serverSettingsNoticeWindow)) {
			continue
		}
		n := notification{Key: "server_settings:" + row.ID, Href: serverSettingsPage, At: row.At.UTC(), Label: d.Group}
		if d.Section != "" {
			out = append(out, limitsNotice(n, d.Section, d.Changes))
			continue
		}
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
		if d.Group == config.SectionVisitorChats {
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
