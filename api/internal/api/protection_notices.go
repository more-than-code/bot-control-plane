package api

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/mail"
	"github.com/more-than-code/product-kit/server/ratelimit"
)

// Emails and bell items about protected projects and passkeys (api-v1
// v1.103, docs/spec-protected-projects.md D10, D11 and D13). The email is a
// help, not a lock: the change stands whether or not it could be sent.

const (
	protectionMailDeadline = 2 * time.Minute
	// protectionNoticeWindow is how long a bell item stays.
	protectionNoticeWindow = 7 * 24 * time.Hour
)

var (
	protectionMailServerRule = ratelimit.Rule{Kind: "protection-email", Window: time.Hour, Limit: 60}
	protectionMailPersonRule = ratelimit.Rule{Kind: "protection-email-to", Window: 24 * time.Hour, Limit: 20}
)

// protectionMails is the emails in flight and their limits.
type protectionMails struct {
	runs   sync.WaitGroup // tests wait on it
	limits lazyLimiter

	mu sync.Mutex
	// limitedDay is the day their share was last logged as used up.
	limitedDay time.Time
}

// full reports whether day's used-up share was not logged yet.
func (m *protectionMails) full(day time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	first := !day.Equal(m.limitedDay)
	m.limitedDay = day
	return first
}

// protectionMailDayRule is their share of the day's emails
// (docs/spec-signup-taken-address.md).
func (s *Server) protectionMailDayRule() ratelimit.Rule {
	return ratelimit.Rule{Kind: "protection-email-day", Window: 24 * time.Hour, Limit: s.mailShares().Protection}
}

// recipient is a person an email goes to.
type recipient struct {
	id    uuid.UUID
	email string
}

// mailLater sends the emails in the background.
func (s *Server) mailLater(ctx context.Context, msg account.ProtectionMail, to ...recipient) {
	if s.Mail == nil || s.ConsoleOrigin == "" || len(to) == 0 {
		return
	}
	s.protectionMails.runs.Add(1)
	go func() {
		defer s.protectionMails.runs.Done()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), protectionMailDeadline)
		defer cancel()
		s.sendProtectionMail(ctx, msg, to)
	}()
}

// sendProtectionMail sends msg to each person whose address is current,
// within the limits. Its log lines name no address and none of the text.
func (s *Server) sendProtectionMail(ctx context.Context, msg account.ProtectionMail, to []recipient) {
	for _, r := range to {
		idents, err := s.Store.ListIdentities(ctx, r.id)
		if err != nil {
			s.logger().Error("protection email not prepared")
			continue
		}
		if r.email == "" || !account.AddressCurrent(idents, r.email) {
			continue
		}
		if ok, _ := s.limitAllow(ctx, &s.protectionMails.limits, protectionMailPersonRule, r.id.String()); !ok {
			s.logger().Warn("protection email over the person's daily limit")
			continue
		}
		if ok, _ := s.limitAllow(ctx, &s.protectionMails.limits, protectionMailServerRule, "all"); !ok {
			s.logger().Warn("protection email over the server's hourly limit")
			return
		}
		dayRule := s.protectionMailDayRule()
		if ok, _ := s.limitAllow(ctx, &s.protectionMails.limits, dayRule, "all"); !ok {
			if s.protectionMails.full(s.now().Truncate(24 * time.Hour)) {
				s.logger().Warn("protection emails stopped for today (BOT_API_MAIL_DAILY_CAP)", "share", dayRule.Limit)
			}
			return
		}
		language, err := s.Store.UserLanguage(ctx, r.id)
		if err != nil {
			// English rather than no email about a security change.
			s.logger().Warn("language of a protection email not read")
		}
		if err := s.Mail.Send(ctx, msg.Message(s.ConsoleOrigin, language, r.email)); err != nil {
			status := 0
			var refused *mail.StatusError
			if errors.As(err, &refused) {
				status = refused.Status
			}
			s.logger().Error("protection email not sent", "status", status)
		}
	}
}

// mailAccount mails a person about their own account.
func (s *Server) mailAccount(ctx context.Context, user store.User, msg account.ProtectionMail) {
	s.mailLater(ctx, msg, recipient{user.ID, user.Email})
}

// projectOwners is who hears about a protected project: its owner and its
// organization's owner, without the person except names.
func (s *Server) projectOwners(ctx context.Context, projectID, except uuid.UUID) []recipient {
	people, err := s.Store.ListProjectChangers(ctx, projectID)
	if err != nil {
		s.logger().Error("protected project owners not read")
		return nil
	}
	var out []recipient
	for _, c := range people {
		if c.Owner() && c.UserID != except {
			out = append(out, recipient{c.UserID, c.Email})
		}
	}
	return out
}

func projectPage(id uuid.UUID) string { return "/projects/" + id.String() + "?tab=settings" }

// mailOwners mails a project's owners. The person who made the change is one
// of them: on a stolen session this email is how they learn of it.
func (s *Server) mailOwners(ctx context.Context, project store.Project, msg account.ProtectionMail) {
	msg.Project, msg.Path = project.Name, projectPage(project.ID)
	s.mailLater(ctx, msg, s.projectOwners(ctx, project.ID, uuid.Nil)...)
}

// tellOtherOwners audits action once for each protected project the person can
// change and mails its other owners, each once.
func (s *Server) tellOtherOwners(ctx context.Context, p principal, projects []store.Project, action string, detail map[string]any, msg account.ProtectionMail) {
	type letter struct {
		to    recipient
		names []string
		path  string
	}
	var letters []*letter
	byOwner := map[uuid.UUID]*letter{}
	for _, project := range projects {
		row := map[string]any{"project": project.Name}
		for k, v := range detail {
			row[k] = v
		}
		s.auditOK(ctx, p, store.AuditRow{OrgID: idPtr(project.OrgID), ProjectID: idPtr(project.ID), Action: action, Detail: row})
		for _, to := range s.projectOwners(ctx, project.ID, p.User.ID) {
			l := byOwner[to.id]
			if l == nil {
				l = &letter{to: to, path: projectPage(project.ID)}
				byOwner[to.id] = l
				letters = append(letters, l)
			}
			l.names = append(l.names, project.Name)
		}
	}
	for _, l := range letters {
		msg.Person, msg.Project, msg.Path = p.User.Email, strings.Join(l.names, ", "), l.path
		s.mailLater(ctx, msg, l.to)
	}
}

// passkeyAdded mails the person, and for a first passkey tells the owners of
// each protected project the person can change (D10).
func (s *Server) passkeyAdded(ctx context.Context, p principal, first bool) {
	s.mailAccount(ctx, p.User, account.ProtectionMail{Kind: account.MailPasskeyAdded})
	if !first {
		return
	}
	projects, err := s.Store.ListChangeableProtected(ctx, p.User.ID)
	if err != nil {
		s.logger().Error("protected projects not read")
		return
	}
	s.tellOtherOwners(ctx, p, projects, audit.ActionMemberPasskeyAdded, nil, account.ProtectionMail{Kind: account.MailMemberPasskeyAdded})
}

// passkeyRemovalAsked ends the person's unlocks and, when they can change a
// protected project, tells them and its other owners (D11).
func (s *Server) passkeyRemovalAsked(ctx context.Context, p principal, effective time.Time) {
	s.endUserUnlocks(ctx, p, "passkey_removal")
	projects, err := s.Store.ListChangeableProtected(ctx, p.User.ID)
	if err != nil {
		s.logger().Error("protected projects not read")
		return
	}
	if len(projects) == 0 {
		return
	}
	s.mailAccount(ctx, p.User, account.ProtectionMail{Kind: account.MailPasskeyRemoval, At: effective})
	s.tellOtherOwners(ctx, p, projects, audit.ActionMemberPasskeyRemoval,
		map[string]any{"effective_at": effective.UTC().Format(time.RFC3339)},
		account.ProtectionMail{Kind: account.MailMemberPasskeyRemoval, At: effective})
}

// protectionNoticeActions are the audit rows the owners' bell items come from.
var protectionNoticeActions = []string{
	audit.ActionProjectProtect, audit.ActionProjectUnprotect, audit.ActionUnlockApprove,
	audit.ActionMemberPasskeyAdded, audit.ActionMemberPasskeyRemoval,
}

// protectionNotices are the bell items of the last 7 days for the owners of
// a project: its protection went on or off, an agent was let in, or someone
// who can change it added a first passkey or asked to remove all of theirs.
func (s *Server) protectionNotices(ctx context.Context, userID uuid.UUID) ([]notification, error) {
	rows, err := s.Store.ListProtectionAudit(ctx, userID, protectionNoticeActions, s.now().Add(-protectionNoticeWindow), 50)
	if err != nil {
		return nil, err
	}
	people := map[uuid.UUID]string{}
	person := func(id *uuid.UUID) (string, error) {
		if id == nil {
			return "", nil
		}
		if _, ok := people[*id]; !ok {
			u, err := s.Store.GetUser(ctx, *id)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return "", err
			}
			people[*id] = u.Email
		}
		return people[*id], nil
	}
	var out []notification
	for _, row := range rows {
		var d struct {
			Project     string `json:"project"`
			Via         string `json:"via"`
			Until       string `json:"until"`
			EffectiveAt string `json:"effective_at"`
		}
		_ = json.Unmarshal(row.Detail, &d)
		if row.ProjectID == nil {
			continue
		}
		who, err := person(row.ActorUserID)
		if err != nil {
			return nil, err
		}
		own := row.ActorUserID != nil && *row.ActorUserID == userID
		if who == "" {
			who = "Someone"
		}
		n := notification{Key: "protection:" + row.ID, Href: projectPage(*row.ProjectID), At: row.At.UTC(), Project: d.Project, Person: who}
		switch row.Action {
		case audit.ActionProjectProtect:
			n.Kind = "project_protected"
			n.Title = d.Project + " is now protected"
			n.Detail = who + " turned protection on. Every change now needs a passkey."
		case audit.ActionProjectUnprotect:
			n.Kind = "project_unprotected"
			n.Title = d.Project + " is no longer protected"
			n.Detail = who + " turned protection off."
			if d.Via == audit.ViaHost {
				n.Kind, n.Person = "project_unprotected_host", ""
				n.Detail = "Protection was turned off with a command on the server itself."
			}
		case audit.ActionUnlockApprove:
			n.Kind, n.Until = "project_unlocked", noticeTime(d.Until)
			n.Title = "An agent may change " + d.Project
			n.Detail = who + " approved it. If you did not expect this, open the project and choose Lock now."
		case audit.ActionMemberPasskeyAdded:
			if own {
				continue
			}
			n.Kind = "member_passkey_added"
			n.Title = who + " added a first passkey"
			n.Detail = "They can now confirm changes to " + d.Project + "."
		case audit.ActionMemberPasskeyRemoval:
			if own {
				continue
			}
			n.Kind, n.Until = "member_passkey_removal", noticeTime(d.EffectiveAt)
			n.Title = who + " asked to remove all their passkeys"
			n.Detail = "They can change " + d.Project + ". If it was not them, they can cancel it, or you can remove them from the project."
		default:
			continue
		}
		out = append(out, n)
	}
	return out, nil
}

// noticeTime is a time kept in an audit row's detail, or nil.
func noticeTime(v string) *time.Time {
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return nil
	}
	t = t.UTC()
	return &t
}
