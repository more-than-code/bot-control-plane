package api

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/brandmail"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/mail"
	"github.com/more-than-code/product-kit/server/ratelimit"
)

// The emails about the move of an older server's people (api-v1 v1.126,
// docs/spec-personal-spaces.md, "The emails"): one to each person who joined
// an organization because they were on its projects, and one to each
// organization's owner with their names. Each goes out once.

const (
	adoptionMailEvery = time.Hour
	// adoptionMailTries is the most tries for one email in this process.
	adoptionMailTries = 3
	// adoptionNames is the most names one line lists; it counts the rest.
	adoptionNames = 30
)

// RunAdoptionMails sends what is due now and then every hour, until nothing
// is. What the day's limit held back goes out on the next day.
func (s *Server) RunAdoptionMails(ctx context.Context) {
	if s.Mail == nil || s.ConsoleOrigin == "" {
		return
	}
	tries := map[string]int{}
	for {
		left, err := s.mailAdoption(ctx, tries)
		if err != nil {
			s.logger().Error("organization member emails failed")
		}
		if err == nil && left == 0 {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(adoptionMailEvery):
		}
	}
}

// adoptionMail is one email: to a person about the organizations they joined,
// or to an owner about the people who joined theirs.
type adoptionMail struct {
	to    uuid.UUID
	owner bool
	rows  []store.AdoptionMail
}

func (m adoptionMail) key() string { return strconv.FormatBool(m.owner) + m.to.String() }

// adoptionMails groups the rows by the person each email goes to.
func adoptionMails(rows []store.AdoptionMail) []adoptionMail {
	var out []adoptionMail
	add := func(to uuid.UUID, owner bool, row store.AdoptionMail) {
		i := slices.IndexFunc(out, func(m adoptionMail) bool { return m.to == to && m.owner == owner })
		if i < 0 {
			i, out = len(out), append(out, adoptionMail{to: to, owner: owner})
		}
		out[i].rows = append(out[i].rows, row)
	}
	for _, r := range rows {
		if r.Person {
			add(r.UserID, false, r)
		}
		if r.Owner {
			add(r.OwnerID, true, r)
		}
	}
	return out
}

// mailAdoption is one round. left is how many emails may still go out later.
func (s *Server) mailAdoption(ctx context.Context, tries map[string]int) (left int, err error) {
	rows, err := s.Store.ListAdoptionMails(ctx)
	if err != nil {
		return 0, err
	}
	for _, m := range adoptionMails(rows) {
		if tries[m.key()] >= adoptionMailTries {
			continue
		}
		sent, err := s.sendAdoptionMail(ctx, m, tries)
		if err != nil {
			s.logger().Error("organization member email not prepared or recorded")
		}
		if !sent && tries[m.key()] < adoptionMailTries {
			left++
		}
	}
	return left, nil
}

// sendAdoptionMail sends one email and records it. Its log lines name no
// address and none of the text.
func (s *Server) sendAdoptionMail(ctx context.Context, m adoptionMail, tries map[string]int) (bool, error) {
	user, err := s.Store.GetUser(ctx, m.to)
	if err != nil {
		tries[m.key()]++
		return false, err
	}
	idents, err := s.Store.ListIdentities(ctx, m.to)
	if err != nil {
		tries[m.key()]++
		return false, err
	}
	if user.DisabledAt != nil || !account.AddressCurrent(idents, user.Email) {
		tries[m.key()] = adoptionMailTries // nobody to tell at that address
		return false, nil
	}
	language, err := s.Store.UserLanguage(ctx, m.to)
	if err != nil {
		tries[m.key()]++
		return false, err
	}
	if !s.takeAdoptionMail(ctx) {
		return false, nil
	}
	tries[m.key()]++
	msg, err := adoptionMessage(s.ConsoleOrigin, language, user.Email, m)
	if err != nil {
		return false, err
	}
	if err := s.Mail.Send(ctx, msg); err != nil {
		status := 0
		var refused *mail.StatusError
		if errors.As(err, &refused) {
			status = refused.Status
		}
		s.logger().Error("organization member email not sent", "status", status)
		return false, nil
	}
	// The email is out, so its record is written even if the server stops,
	// and a record that fails is not a reason to send it again.
	tries[m.key()] = adoptionMailTries
	ctx, cancel := problemCtx(ctx)
	defer cancel()
	for _, r := range m.rows {
		err = errors.Join(err, s.Store.MarkAdoptionMail(ctx, r.OrgID, r.UserID, m.owner, s.now()))
	}
	return true, err
}

// takeAdoptionMail takes one email of the day: from the share of the host
// problems, and at most a third of it, so that these emails, which can wait,
// stop no alert.
func (s *Server) takeAdoptionMail(ctx context.Context) bool {
	limits := s.problemEmailRun.limits.limiter(s.now)
	day := s.problemEmailDayRule()
	own := ratelimit.Rule{Kind: "adoption-email-day", Window: 24 * time.Hour, Limit: max(1, day.Limit/3)}
	if full, _, err := limits.Blocked(ctx, day, "all"); err != nil || full {
		return false
	}
	for _, r := range []ratelimit.Rule{own, day} {
		if ok, _, err := limits.Allow(ctx, r, "all"); err != nil || !ok {
			return false
		}
	}
	return true
}

// adoptionWords is the text in one language. {org}, {projects} and {people}
// are names that other people typed: plain text, one line each.
type adoptionWords struct {
	subject, intro, row, shows, button, why                      string
	ownerSubject, ownerIntro, joined, returned, remove, whyOwner string
	comma, more                                                  string
}

var adoptionTexts = map[string]adoptionWords{
	store.LanguageEnglish: {
		subject: "You are now a member of an organization",
		intro:   "Projects in Deploybot now belong to people who are in the project's organization. You have a role on a project, so you are now a member of its organization too. Your roles on projects have not changed.",
		row:     "Your projects there: {projects}",
		shows:   "Members of an organization see each other's names and pictures, and the projects that are opened to the organization. They do not see your email address.",
		button:  "Open Deploybot",
		why:     "You get this once, because you have a role on a project in this organization.",

		ownerSubject: "New members in your organization",
		ownerIntro:   "Projects in Deploybot now belong to people who are in the project's organization. People who had a role on your projects are now members of your organization. Their roles on projects have not changed.",
		joined:       "Now members: {people}",
		returned:     "Removed from the organization earlier, but still on a project, so members again: {people}",
		remove:       "To remove someone, open the organization, then Members, and choose Remove in their row. They also lose their roles on its projects.",
		whyOwner:     "You get this once, because you own this organization.",
		comma:        ", ", more: "{people} and %d more",
	},
	store.LanguageSimplified: {
		subject: "你现在是一个组织的成员",
		intro:   "在 Deploybot 中，参与项目的人现在都属于该项目所在的组织。你在项目中有角色，因此你现在也是其组织的成员。你在各项目中的角色没有变化。",
		row:     "你在其中的项目：{projects}",
		shows:   "同一组织的成员可以看到彼此的姓名和头像，以及向组织开放的项目，但看不到你的邮箱地址。",
		button:  "打开 Deploybot",
		why:     "这封邮件只发送一次。你收到它，是因为你在该组织的项目中有角色。",

		ownerSubject: "你的组织有了新成员",
		ownerIntro:   "在 Deploybot 中，参与项目的人现在都属于该项目所在的组织。在你的项目中有角色的人，现在是你的组织的成员。他们在各项目中的角色没有变化。",
		joined:       "新成员：{people}",
		returned:     "以前被移出组织，但仍在项目中，因此重新成为成员：{people}",
		remove:       "要移除某人，请打开组织的“成员”页面，在其所在行选择“移除”。他们在该组织项目中的角色也会一并取消。",
		whyOwner:     "这封邮件只发送一次。你收到它，是因为你是该组织的所有者。",
		comma:        "、", more: "{people} 等，另有 %d 人",
	},
	store.LanguageTraditional: {
		subject: "你現在是一個組織的成員",
		intro:   "在 Deploybot 中，參與專案的人現在都屬於該專案所在的組織。你在專案中有角色，因此你現在也是其組織的成員。你在各專案中的角色沒有變化。",
		row:     "你在其中的專案：{projects}",
		shows:   "同一組織的成員可以看到彼此的姓名和頭像，以及向組織開放的專案，但看不到你的電子郵件地址。",
		button:  "打開 Deploybot",
		why:     "這封郵件只寄送一次。你收到它，是因為你在該組織的專案中有角色。",

		ownerSubject: "你的組織有了新成員",
		ownerIntro:   "在 Deploybot 中，參與專案的人現在都屬於該專案所在的組織。在你的專案中有角色的人，現在是你的組織的成員。他們在各專案中的角色沒有變化。",
		joined:       "新成員：{people}",
		returned:     "以前被移出組織，但仍在專案中，因此重新成為成員：{people}",
		remove:       "要移除某人，請打開組織的「成員」頁面，在其所在列選擇「移除」。他們在該組織專案中的角色也會一併取消。",
		whyOwner:     "這封郵件只寄送一次。你收到它，是因為你是該組織的擁有者。",
		comma:        "、", more: "{people} 等，另有 %d 人",
	},
}

// mailBreaks stops a mail app from turning a name into a link: a word is no
// address with an invisible break after its dots, slashes and the like.
var mailBreaks = strings.NewReplacer(".", ".\u200b", "/", "/\u200b", ":", ":\u200b", "@", "@\u200b")

// mailName is a name that a person typed, for an email to somebody else.
func mailName(v string) string {
	v = strings.Join(strings.Fields(v), " ")
	if r := []rune(v); len(r) > 80 {
		v = string(r[:80]) + "…"
	}
	return mailBreaks.Replace(v)
}

func (t adoptionWords) names(list []string) string {
	more := len(list) - adoptionNames
	if more > 0 {
		list = list[:adoptionNames]
	}
	shown := make([]string, len(list))
	for i, n := range list {
		shown[i] = mailName(n)
	}
	out := strings.Join(shown, t.comma)
	if more > 0 {
		out = strings.Replace(strings.Replace(t.more, "%d", strconv.Itoa(more), 1), "{people}", out, 1)
	}
	return out
}

func adoptionMessage(origin, language, to string, m adoptionMail) (mail.Message, error) {
	language = store.EmailLanguage(language)
	t := adoptionTexts[language]
	origin = strings.TrimRight(origin, "/")
	c := mail.Content{
		To: to, Lang: language, Subject: t.subject, Text: []string{t.intro, t.shows},
		Button: mail.Link{Label: t.button, URL: origin + "/"}, Reason: t.why,
	}
	if m.owner {
		c.Subject, c.Text, c.Reason = t.ownerSubject, []string{t.ownerIntro, t.remove}, t.whyOwner
	}
	type orgNames struct {
		name             string
		joined, returned []string
	}
	var orgs []uuid.UUID
	byOrg := map[uuid.UUID]*orgNames{}
	for _, r := range m.rows {
		o := byOrg[r.OrgID]
		if o == nil {
			o = &orgNames{name: r.OrgName}
			byOrg[r.OrgID], orgs = o, append(orgs, r.OrgID)
		}
		switch {
		case !m.owner:
			o.joined = append(o.joined, r.Projects...)
		case r.Returned:
			o.returned = append(o.returned, r.Name)
		default:
			o.joined = append(o.joined, r.Name)
		}
	}
	joined, key := t.row, "{projects}"
	if m.owner {
		joined, key = t.joined, "{people}"
	}
	for _, id := range orgs {
		o := byOrg[id]
		if len(o.joined) > 0 {
			c.Rows = append(c.Rows, mail.Row{Title: mailName(o.name), Text: strings.Replace(joined, key, t.names(o.joined), 1)})
		}
		if len(o.returned) > 0 {
			c.Rows = append(c.Rows, mail.Row{Level: mail.LevelWarning, Title: mailName(o.name), Text: strings.Replace(t.returned, key, t.names(o.returned), 1)})
		}
		if len(o.joined)+len(o.returned) == 0 {
			c.Rows = append(c.Rows, mail.Row{Title: mailName(o.name)})
		}
	}
	return brandmail.Message(origin, c)
}
