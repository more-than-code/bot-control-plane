package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/settings"
	"github.com/more-than-code/product-kit/server/usage"
	"github.com/more-than-code/product-kit/server/usage/price"
)

// The limits on the Server settings page (api-v1 v1.142,
// docs/spec-settings-sections.md). Product Kit's settings package says which
// value counts, checks the changes and saves them; package limits is the list.

// limitValues are the limits in use now.
func (s *Server) limitValues() settings.Values {
	if s.Limits == nil {
		return limits.Defaults()
	}
	return s.Limits.Values()
}

// sectionView is a section with its limits. The assistant's has what it cost
// since the day began; the visitors' chats' is in visitorChatsView.
type sectionView struct {
	ID       string          `json:"id"`
	Limits   []settings.View `json:"limits"`
	Spent    *int64          `json:"spent,omitempty"` // micro-USD
	ResetsAt *time.Time      `json:"resets_at,omitempty"`
}

func (s *Server) sectionViews(ctx context.Context, visitors visitorChatsView) ([]sectionView, error) {
	all := []settings.View{}
	if s.Limits != nil {
		var err error
		if all, err = s.Limits.Section(ctx, ""); err != nil {
			return nil, err
		}
	}
	var out []sectionView
	for _, id := range config.Sections() {
		v := sectionView{ID: id, Limits: []settings.View{}}
		for _, l := range all {
			if l.Section == id {
				v.Limits = append(v.Limits, s.limitView(l, visitors))
			}
		}
		if id == config.SectionAssistant && s.Assistant != nil {
			day := usage.Day(s.now())
			spent, err := s.Assistant.meter.Store.GroupSpentSince(ctx, assistantGroup, day.From)
			if err != nil {
				return nil, err
			}
			resets := day.ResetsAt.UTC()
			v.Spent, v.ResetsAt = &spent, &resets
		}
		out = append(out, v)
	}
	return out, nil
}

// limitView adds what the kit can't know: that nothing can be saved without the
// secrets key, and what the demo server says about its own amount.
func (s *Server) limitView(l settings.View, visitors visitorChatsView) settings.View {
	l.Editable = l.Editable && s.Secrets != nil
	if l.Key != limits.VisitorDay {
		return l
	}
	l.Editable = l.Editable && visitors.Key
	if visitors.Least != nil && *visitors.Least > 0 {
		l.Min = usdText(*visitors.Least)
	}
	if visitors.InUse == nil {
		return l
	}
	inUse := usdText(*visitors.InUse)
	if l.Source != settings.FromSaved {
		l.Value, l.Default = inUse, inUse // its own setting
	} else if inUse != l.Value {
		l.InUse = &inUse
	}
	return l
}

// usdText is an amount in the form the kit's settings have, such as "2.5".
func usdText(micro int64) string {
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%d.%06d", micro/microUSD, micro%microUSD), "0"), ".")
}

func (s *Server) sectionView(ctx context.Context, id string) (sectionView, visitorChatsView, error) {
	visitors, err := s.visitorChatsView(ctx)
	if err != nil {
		return sectionView{}, visitors, err
	}
	views, err := s.sectionViews(ctx, visitors)
	if err != nil {
		return sectionView{}, visitors, err
	}
	i := slices.IndexFunc(views, func(v sectionView) bool { return v.ID == id })
	return views[i], visitors, nil
}

// hasLimits says whether the section has limits to change.
func (v sectionView) hasLimits() bool { return len(v.Limits) > 0 }

// limitsPurpose binds a passkey check to these changes of this section: another
// change, or the same one elsewhere, needs its own.
func limitsPurpose(section string, changes []settings.Change) (string, error) {
	raw, err := json.Marshal(changes)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return "save-limits " + section + " " + hex.EncodeToString(sum[:]), nil
}

// limitsRefusal is why nothing can be saved on this server, whatever the
// values, or "". Removing a saved value is always possible.
func (s *Server) limitsRefusal(section string, changes []settings.Change, visitors visitorChatsView) (code, msg string) {
	if !slices.ContainsFunc(changes, func(c settings.Change) bool { return c.Value != nil }) {
		return "", ""
	}
	if s.Secrets == nil {
		return "unavailable", errSecretsKey.Error()
	}
	if section == config.SectionVisitorChats && !visitors.Key {
		return "unavailable", msgVisitorsNotConnected
	}
	return "", ""
}

// limitsChallenge is the part of the challenge for a section. Without changes it
// answers what a direct link shows before the passkey: this section's limits
// and what was spent, nothing of another section, no key and no other setting
// (D3 of the spec). With changes it also starts the check for saving them.
func (s *Server) limitsChallenge(w http.ResponseWriter, r *http.Request, p principal, section string, changes []settings.Change) {
	if !slices.Contains(config.Sections(), section) {
		writeCode(w, "validation", "unknown section")
		return
	}
	if !s.passkeyBeginAllowed(w, r, p) {
		return
	}
	svc, user, ok := s.settingsPasskeys(w, r, p)
	if !ok {
		return
	}
	if len(user.Passkeys) == 0 {
		writeCode(w, "conflict", msgPasskeyFirst)
		return
	}
	view, visitors, err := s.sectionView(r.Context(), section)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !view.hasLimits() {
		writeCode(w, "validation", "this section has no limits")
		return
	}
	payload := map[string]any{"section": view}
	if section == config.SectionVisitorChats {
		payload["visitor_chats"] = visitors
	}
	if len(changes) > 0 {
		// Said before the prompt, so that nobody confirms for nothing.
		if code, msg := s.limitsRefusal(section, changes, visitors); code != "" {
			writeCode(w, code, msg)
			return
		}
		purpose, err := limitsPurpose(section, changes)
		if err != nil {
			s.fail(w, err)
			return
		}
		opts, err := svc.BeginSettings(p.Session.ID, user, purpose)
		if err != nil {
			s.passkeyBeginErr(w, err)
			return
		}
		payload["options"] = opts
	}
	writeOK(w, http.StatusOK, payload)
}

// limitChange is a change as the audit row and the notice tell it: the values
// that counted before and after.
type limitChange struct {
	Name string `json:"name"`
	From string `json:"from"`
	To   string `json:"to"`
}

func (s *Server) saveLimits(w http.ResponseWriter, r *http.Request, p principal, section string, changes []settings.Change, credential json.RawMessage) {
	if s.Limits == nil || len(changes) == 0 || !slices.Contains(config.Sections(), section) {
		writeCode(w, "validation", "changes must hold limits of one section")
		return
	}
	purpose, err := limitsPurpose(section, changes)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !s.finishSettingsCheck(w, r, p, purpose, credential) {
		return
	}
	view, visitors, err := s.sectionView(r.Context(), section)
	if err != nil {
		s.fail(w, err)
		return
	}
	before := map[string]settings.View{}
	for _, v := range view.Limits {
		before[v.Key] = v
	}
	refused := func(code string) {
		names := []string{}
		for _, c := range changes {
			if _, known := before[c.Key]; known {
				names = append(names, c.Key)
			}
		}
		s.auditOK(context.WithoutCancel(r.Context()), p, store.AuditRow{Action: audit.ActionServerSettingsSave, Decision: audit.DecisionDenied,
			ErrorCode: &code, Detail: map[string]any{"section": section, "settings": names}})
	}
	if code, msg := s.limitsRefusal(section, changes, visitors); code != "" {
		refused(code)
		writeCode(w, code, msg)
		return
	}
	var changed []limitChange
	ctx := limits.WithAudit(r.Context(), func(writes []settings.Write) store.AuditRow {
		changed = limitChanges(before, writes)
		return store.AuditRow{At: s.now(), ActorUserID: idPtr(p.User.ID), Via: viaKind(p.Session.Kind), Action: audit.ActionServerSettingsSave,
			Decision: audit.DecisionAllowed, Detail: map[string]any{"section": section, "changes": changed}}
	})
	if err = visitors.checkAmount(changes); err == nil {
		_, err = s.Limits.Save(ctx, section, p.User.ID.String(), changes)
	}
	if status, code, extra, ok := settings.Status(err); ok {
		refused(code)
		msg := "a value can't be used; nothing was saved"
		if code == settings.CodeChanged {
			msg = "someone changed this in the meantime; nothing was saved"
		}
		write(w, status, code, msg, extra)
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	if up := raisedLimits(before, changed); len(up) > 0 {
		s.mailAccount(r.Context(), p.User, account.ProtectionMail{Kind: account.MailLimitsRaised, Section: section, Raised: up})
	}
	s.writeSettings(w, r)
}

// checkAmount refuses an amount for the visitors' chats that does not pay for
// one answer. 0 is a choice, to let them rest.
func (v visitorChatsView) checkAmount(changes []settings.Change) error {
	for _, c := range changes {
		if c.Key != limits.VisitorDay || c.Value == nil || v.Least == nil {
			continue
		}
		if n, err := price.ParseUSD(*c.Value); err == nil && n > 0 && n < *v.Least {
			return settings.Refuse(c.Key, settings.FieldTooSmall)
		}
	}
	return nil
}

func limitChanges(before map[string]settings.View, writes []settings.Write) []limitChange {
	out := make([]limitChange, 0, len(writes))
	for _, w := range writes {
		v := before[w.Key]
		c := limitChange{Name: w.Key, From: v.Value, To: v.Default}
		switch {
		case w.New != nil:
			c.To = *w.New
		case v.Server != nil:
			c.To = *v.Server
		}
		out = append(out, c)
	}
	return out
}

// raisedLimits are the changes that let more through: the owner gets an email
// about these, and only the bell's notice about the others.
func raisedLimits(before map[string]settings.View, changes []limitChange) []account.LimitRaise {
	var out []account.LimitRaise
	for _, c := range changes {
		if kind := before[c.Name].Kind; limits.Raises(c.Name, kind, c.From, c.To) {
			out = append(out, account.LimitRaise{Key: c.Name, Kind: kind, From: c.From, To: c.To})
		}
	}
	return out
}

// limitsNotice is the bell item of a Save of limits.
func limitsNotice(n notification, section string, changes []limitChange) notification {
	names := map[string]string{config.SectionVisitorChats: "visitors' chats", config.SectionAssistant: "assistant", config.SectionEmail: "email", config.SectionReports: "reports about Deploybot", config.SectionServer: "server and database"}
	n.Kind, n.Label, n.Changes = "server_limits_saved", section, changes
	n.Href = serverSettingsPage + "/" + section
	n.Title = "Limits changed in Server settings: " + names[section]
	var said []string
	for _, c := range changes {
		said = append(said, strings.ToUpper(c.Name)+" from "+c.From+" to "+c.To)
	}
	n.Detail = strings.Join(said, ", ") + ". If this was not you, change it back, remove passkeys you do not know and sign out everywhere."
	return n
}
