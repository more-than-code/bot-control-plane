package api

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/support"
	"github.com/more-than-code/product-kit/server/agent"
	"github.com/more-than-code/product-kit/server/guardrail"
	"github.com/more-than-code/product-kit/server/mail"
	"github.com/more-than-code/product-kit/server/usage"
	"github.com/more-than-code/product-kit/server/visitorchat"
	"github.com/more-than-code/product-kit/server/visitorchat/chatsummary"
)

// The weekly summary of what visitors ask (docs/spec-visitor-questions.md D10
// to D12). One model call without tools reads the week's chats; the kit checks
// what comes back. It is made from what strangers wrote, so it is data.

const (
	visitorSummaryModel    = "claude-sonnet-5-6"
	visitorSummaryEvery    = 5 * time.Minute
	visitorSummaryRetry    = time.Hour
	visitorSummaryWindow   = 48 * time.Hour
	visitorSummaryDeadline = 10 * time.Minute
	// visitorSummaryHour is the UTC hour on Sunday: Monday 8:00 in New Zealand's
	// summer.
	visitorSummaryHour = 19
	// visitorSummaryText is more than one call can read.
	visitorSummaryText = 4 << 20

	sitePageURL  = "https://deploybot.dev/"
	sitePageSize = 1 << 20
)

// visitorSummary is a week's result as it is stored and answered.
type visitorSummary struct {
	Counts []visitorCount `json:"counts"`
	// Dropped is how many chats were lost before they could be kept.
	Dropped int `json:"dropped"`
	// Sampled is set when the week had more than the model could read.
	Sampled bool `json:"sampled"`
	chatsummary.Summary
}

type visitorCount struct {
	Chat            string `json:"chat"`
	Chats           int    `json:"chats"`
	Questions       int    `json:"questions"`
	ChatsBefore     int    `json:"chats_before"`
	QuestionsBefore int    `json:"questions_before"`
}

// visitorWeekDue is the first day of the week whose summary is due at now, and
// since when it is. A week is Sunday to Saturday in UTC.
func visitorWeekDue(now time.Time) (week, since time.Time) {
	day := now.UTC().Truncate(24 * time.Hour)
	since = day.AddDate(0, 0, -int(day.Weekday())).Add(visitorSummaryHour * time.Hour)
	if now.Before(since) {
		since = since.AddDate(0, 0, -7)
	}
	return since.Add(-visitorSummaryHour*time.Hour).AddDate(0, 0, -7), since
}

// visitorWeekNumber is the calendar week most of the summary's days are in.
func visitorWeekNumber(week time.Time) int {
	_, n := week.AddDate(0, 0, 1).ISOWeek()
	return n
}

// RunVisitorSummaries makes and mails each week's summary once.
func (s *Server) RunVisitorSummaries(ctx context.Context) {
	tick := time.NewTicker(visitorSummaryEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := s.visitorSummaryRound(ctx); err != nil {
				s.logger().Error("the summary of what visitors ask failed", "why", support.ErrorKind(err))
			}
		}
	}
}

func (s *Server) visitorSummaryRound(ctx context.Context) error {
	now := s.now()
	week, since := visitorWeekDue(now)
	if now.Sub(since) > visitorSummaryWindow || now.Before(s.visitorSummaryWait) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, visitorSummaryDeadline)
	defer cancel()
	err := s.makeVisitorSummary(ctx, week)
	if err == nil {
		err = s.mailVisitorSummary(ctx, week)
	}
	if err != nil {
		s.visitorSummaryWait = now.Add(visitorSummaryRetry)
	}
	return err
}

func (s *Server) makeVisitorSummary(ctx context.Context, week time.Time) error {
	if s.Assistant == nil {
		return nil
	}
	counts, dropped, total, err := s.visitorCounts(ctx, week)
	if err != nil || total == 0 {
		return err
	}
	owner, language, err := s.ownerAndLanguage(ctx)
	if err != nil {
		return err
	}
	// The row comes first: a restart from here on makes no second one.
	mine, err := s.Store.ClaimVisitorSummary(ctx, week, s.now())
	if err != nil || !mine {
		return err
	}
	chats, err := s.Store.VisitorChatsBetween(ctx, week, week.AddDate(0, 0, 6), visitorSummaryText)
	paid := false
	var sum chatsummary.Summary
	if err == nil {
		sum, err = chatsummary.Make(ctx, chatsummary.Input{
			Ask: s.Assistant.visitorAsk(owner.ID.String(), week, &paid), Chats: keptChats(chats),
			Facts: support.Facts(), Page: s.landingPage(ctx), Language: visitorTexts[language].inWords,
		})
	}
	done, cancel := context.WithTimeout(context.WithoutCancel(ctx), assistantSaveTime)
	defer cancel()
	if err != nil {
		// A failure that cost nothing is tried again. One that was paid for keeps
		// its row, and the page shows that there is no summary.
		if !paid {
			return errors.Join(err, s.Store.ReleaseVisitorSummary(done, week))
		}
		return err
	}
	out := visitorSummary{Counts: counts, Dropped: dropped, Sampled: len(chats) < total || sum.Read < sum.Different, Summary: sum}
	out.Chats = total
	for _, list := range []*[]chatsummary.Item{&out.Top, &out.Refused, &out.Unanswered} {
		*list = append([]chatsummary.Item{}, *list...) // [] and not null
	}
	out.Suggestions = append([]chatsummary.Suggestion{}, out.Suggestions...)
	raw, err := json.Marshal(out)
	if err != nil {
		return err
	}
	err = s.Store.FinishVisitorSummary(done, week, raw)
	if errors.Is(err, store.ErrNotFound) { // the owner deleted everything meanwhile
		return nil
	}
	return err
}

// visitorAsk is the summary's model call, metered on a plan of its own so that
// it does not use up the day of the people who are signed in. paid is set once
// a call used anything.
func (a *Assistant) visitorAsk(owner string, week time.Time, paid *bool) func(context.Context, guardrail.Question) (guardrail.Answer, error) {
	return func(ctx context.Context, q guardrail.Question) (guardrail.Answer, error) {
		answer, err := a.ask(ctx, q)
		base := usage.Row{Account: "visitor-summary:" + owner, Plan: "visitor-summary", Surface: usage.SurfaceLLM, Model: visitorSummaryModel, CallSite: "visitor_summary", Action: "weekly", RunKey: week.Format(dateLayout)}
		rows := a.meter.RecordTurn(ctx, base, agent.Outcome{Calls: []agent.ModelCall{{Model: answer.Model, Usage: answer.Usage, CutOff: answer.CutOff, Bytes: answer.Bytes}}})
		*paid = *paid || len(rows) > 0
		return answer, err
	}
}

func keptChats(chats []store.VisitorChat) []visitorchat.Kept {
	out := make([]visitorchat.Kept, 0, len(chats))
	for _, c := range chats {
		out = append(out, visitorchat.Kept{ID: c.ID, Chat: c.Chat, Language: c.Language, Turns: c.Turns})
	}
	return out
}

// visitorCounts counts the week's chats against the week before.
func (s *Server) visitorCounts(ctx context.Context, week time.Time) (counts []visitorCount, dropped, total int, err error) {
	now, err := s.Store.CountVisitorChats(ctx, week, week.AddDate(0, 0, 6))
	if err != nil {
		return nil, 0, 0, err
	}
	before, err := s.Store.CountVisitorChats(ctx, week.AddDate(0, 0, -7), week.AddDate(0, 0, -1))
	if err != nil {
		return nil, 0, 0, err
	}
	for _, name := range visitorChatNames {
		c := visitorCount{Chat: name}
		for _, n := range now {
			if n.Chat == name {
				c.Chats, c.Questions = n.Chats, n.Questions
				dropped, total = dropped+n.Dropped, total+n.Chats
			}
		}
		for _, n := range before {
			if n.Chat == name {
				c.ChatsBefore, c.QuestionsBefore = n.Chats, n.Questions
			}
		}
		counts = append(counts, c)
	}
	return counts, dropped, total, nil
}

func (s *Server) ownerAndLanguage(ctx context.Context) (store.User, string, error) {
	owner, err := s.Store.ServerOwner(ctx)
	if err != nil {
		return owner, "", err
	}
	language, err := s.Store.UserLanguage(ctx, owner.ID)
	return owner, store.EmailLanguage(language), err
}

// mailVisitorSummary sends the week's summary to the server's owner. It is
// marked first, so that a restart sends it once at most, and unmarked when the
// provider refused it.
func (s *Server) mailVisitorSummary(ctx context.Context, week time.Time) error {
	if s.Mail == nil || s.ConsoleOrigin == "" {
		return nil
	}
	rows, err := s.Store.ListVisitorSummaries(ctx, 1)
	if err != nil || len(rows) == 0 || !rows[0].Week.Equal(week) || rows[0].Result == nil || rows[0].MailedAt != nil {
		return err
	}
	var sum visitorSummary
	if err := json.Unmarshal(rows[0].Result, &sum); err != nil {
		return err
	}
	owner, language, err := s.ownerAndLanguage(ctx)
	if err != nil {
		return err
	}
	idents, err := s.Store.ListIdentities(ctx, owner.ID)
	if err != nil || !account.AddressCurrent(idents, owner.Email) {
		return err
	}
	msg, err := visitorSummaryMail(s.ConsoleOrigin, language, owner.Email, visitorWeekNumber(week), sum)
	if err != nil {
		return err
	}
	// One email of the share of the host problems (account.Shares); with none
	// left today it waits and is tried again.
	if ok, _, err := s.problemEmailRun.limits.limiter(s.now).Allow(ctx, s.problemEmailDayRule(), "all"); err != nil || !ok {
		return errors.Join(errors.New("no email left today"), err)
	}
	now := s.now()
	if mine, err := s.Store.MailVisitorSummary(ctx, week, &now); err != nil || !mine {
		return err
	}
	if err := s.Mail.Send(ctx, msg); err != nil {
		status := 0
		var refused *mail.StatusError
		if errors.As(err, &refused) {
			status = refused.Status
		}
		s.logger().Error("the email about what visitors ask was not sent", "status", status)
		done, cancel := context.WithTimeout(context.WithoutCancel(ctx), assistantSaveTime)
		defer cancel()
		_, undo := s.Store.MailVisitorSummary(done, week, nil)
		return errors.Join(errors.New("email not sent"), undo)
	}
	return nil
}

// landingPage is the text of deploybot.dev's front page, or "" when it cannot be
// read: the summary then suggests no sentence for it.
func (s *Server) landingPage(ctx context.Context) string {
	if s.sitePage != nil {
		return s.sitePage(ctx)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sitePageURL, nil)
	if err != nil {
		return ""
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		s.logger().Warn("the landing page could not be read for the summary")
		return ""
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, sitePageSize))
	if err != nil || res.StatusCode != http.StatusOK {
		s.logger().Warn("the landing page could not be read for the summary", "status", res.StatusCode)
		return ""
	}
	return pageText(string(raw))
}

var (
	pageMain   = regexp.MustCompile(`(?is)<main\b.*</main>`)
	pageHidden = regexp.MustCompile(`(?is)<(script|style|svg|template|noscript)\b.*?</(script|style|svg|template|noscript)>|<!--.*?-->`)
	pageInline = regexp.MustCompile(`(?i)</?(a|abbr|b|code|em|i|kbd|mark|small|span|strong|sub|sup|wbr)\b[^>]*>`)
	pageTag    = regexp.MustCompile(`<[^>]*>`)
	pageSpace  = regexp.MustCompile(`[ \t\r\f\x{a0}]+`)
	pageLines  = regexp.MustCompile(` ?\n[ \n]*`)
)

// pageText is what a visitor reads on one of our own pages: a line for each
// block.
func pageText(page string) string {
	if body := pageMain.FindString(page); body != "" {
		page = body
	}
	page = pageHidden.ReplaceAllString(page, "")
	page = strings.ReplaceAll(page, "\n", " ")
	page = pageInline.ReplaceAllString(page, "")
	page = html.UnescapeString(pageTag.ReplaceAllString(page, "\n"))
	return strings.TrimSpace(pageLines.ReplaceAllString(pageSpace.ReplaceAllString(page, " "), "\n"))
}
