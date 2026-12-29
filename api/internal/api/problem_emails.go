package api

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/mail"
	"github.com/more-than-code/product-kit/server/ratelimit"
)

// Emails about host problems (api-v1 v1.95, spec
// docs/spec-host-problem-emails.md): after each sweep, an owner or admin of
// an org gets one email for its hosts that are offline, low on memory or
// have a disk nearly full.

const (
	// problemEmailWait: a problem younger than this is not mailed yet, so
	// hosts that only lost the server for a moment resolve first.
	problemEmailWait = 2 * time.Minute
	// problemEmailTries is the most tries for one problem.
	problemEmailTries = 3
	// problemEmailDeadline bounds one run.
	problemEmailDeadline = 10 * time.Minute
)

// NoticeLimits are the settings of the emails about host problems and about
// protected projects. The two kinds count apart. Zero is the defaults.
type NoticeLimits struct {
	// Hour is BOT_API_MAIL_NOTICES_HOUR, for the whole server, and PersonDay is
	// BOT_API_MAIL_NOTICES_PERSON_DAY.
	Hour, PersonDay int
	// ProblemGap is the least time between two tries to one person.
	ProblemGap time.Duration
	// ProblemQuiet: a problem that ends and comes back is not mailed again
	// this soon after the last email about it.
	ProblemQuiet time.Duration
}

// NoticeLimitsOf reads them from the settings.
func NoticeLimitsOf(c config.Config) NoticeLimits {
	return NoticeLimits{Hour: c.MailNoticesHour, PersonDay: c.MailNoticesPersonDay,
		ProblemGap: time.Duration(c.MailProblemGap) * time.Minute, ProblemQuiet: time.Duration(c.MailProblemQuiet) * time.Hour}
}

func (s *Server) noticeLimits() NoticeLimits {
	if s.NoticeLimits == (NoticeLimits{}) {
		return NoticeLimitsOf(config.Config{MailNoticesHour: config.DefaultMailNoticesHour, MailNoticesPersonDay: config.DefaultMailNoticesPersonDay,
			MailProblemGap: config.DefaultMailProblemGap, MailProblemQuiet: config.DefaultMailProblemQuiet})
	}
	return s.NoticeLimits
}

func (l NoticeLimits) hourRule(kind string) ratelimit.Rule {
	return ratelimit.Rule{Kind: kind, Window: time.Hour, Limit: l.Hour}
}

func (l NoticeLimits) personRule(kind string) ratelimit.Rule {
	return ratelimit.Rule{Kind: kind + "-to", Window: 24 * time.Hour, Limit: l.PersonDay}
}

// problemEmailRun is the sender's state in this process.
type problemEmailRun struct {
	mu     sync.Mutex
	busy   bool
	runs   sync.WaitGroup // tests wait on it
	limits lazyLimiter
	// limited is the hour the server's limit was last logged.
	limited time.Time
	// limitedDay is the day its share was last logged as used up.
	limitedDay time.Time
}

// problemEmailsAvailable reports whether this server mails host problems.
func (s *Server) problemEmailsAvailable() bool {
	return s.Mail != nil && s.ConsoleOrigin != "" && s.problemsOn()
}

// startProblemEmails runs mailProblems apart from the sweep, so a slow mail
// provider delays no detector. Never two at once.
func (s *Server) startProblemEmails(ctx context.Context, now time.Time) {
	if !s.problemEmailsAvailable() {
		return
	}
	run := &s.problemEmailRun
	run.mu.Lock()
	defer run.mu.Unlock()
	if run.busy {
		return
	}
	run.busy = true
	run.runs.Add(1)
	go func() {
		defer func() {
			run.mu.Lock()
			run.busy = false
			run.mu.Unlock()
			run.runs.Done()
		}()
		ctx, cancel := context.WithTimeout(ctx, problemEmailDeadline)
		defer cancel()
		if err := s.mailProblems(ctx, now); err != nil {
			s.logger().Error("host problem emails failed")
		}
	}()
}

// mailProblems is one run: every person with something due gets one email.
func (s *Server) mailProblems(ctx context.Context, now time.Time) error {
	open, err := s.mailableProblems(ctx, now)
	if err != nil || len(open) == 0 {
		return err
	}
	byOrg := map[uuid.UUID][]hostProblem{}
	var orgs []uuid.UUID
	for _, p := range open {
		if byOrg[p.orgID] == nil {
			orgs = append(orgs, p.orgID)
		}
		byOrg[p.orgID] = append(byOrg[p.orgID], p)
	}
	people, err := s.Store.ListProblemRecipients(ctx, orgs)
	if err != nil {
		return err
	}
	person := map[uuid.UUID]store.ProblemRecipient{}
	theirs := map[uuid.UUID][]hostProblem{}
	var ids []uuid.UUID // in ListProblemRecipients' order
	for _, r := range people {
		if _, ok := person[r.UserID]; !ok {
			ids = append(ids, r.UserID)
		}
		person[r.UserID] = r
		theirs[r.UserID] = append(theirs[r.UserID], byOrg[r.OrgID]...)
	}
	rows, err := s.Store.ListProblemEmails(ctx, ids)
	if err != nil {
		return err
	}
	past := map[uuid.UUID][]store.ProblemEmail{}
	for _, e := range rows {
		past[e.UserID] = append(past[e.UserID], e)
	}
	details := &problemNumbers{s: s, now: now}
	for _, id := range ids {
		due, records := dueProblems(id, theirs[id], past[id], now, s.noticeLimits())
		if len(due) == 0 {
			continue
		}
		// One person's failure must not keep the others from their email.
		if err := s.mailPerson(ctx, person[id], due, records, details); err != nil {
			s.logger().Error("host problem email not recorded or prepared")
		}
	}
	return nil
}

// hostProblem is one open problem an email can be about.
type hostProblem struct {
	id            uuid.UUID
	kind, subject string
	orgID, hostID uuid.UUID
	host          string
	lastSeen      *time.Time
	// measurement is mem or disk, "" for an offline host.
	measurement string
}

// mailableProblems is the open problems this feature covers (D1), at least
// problemEmailWait old, on always-on live hosts whose alerts are on (D4).
func (s *Server) mailableProblems(ctx context.Context, now time.Time) ([]hostProblem, error) {
	var rows []store.Problem
	for _, kind := range []string{store.ProblemHostOffline, store.ProblemHostResource} {
		got, err := s.Store.ListProblems(ctx, store.ProblemFilter{All: true, Kind: kind})
		if err != nil {
			return nil, err
		}
		rows = append(rows, got...)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	hosts, err := s.Store.ListProblemHosts(ctx)
	if err != nil {
		return nil, err
	}
	settings, err := s.Store.ListHostAlertSettings(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[uuid.UUID]store.ProblemHost{}
	for _, h := range hosts {
		if set, ok := settings[h.ID]; h.AlwaysOn && (!ok || set.AlertsEnabled) {
			byID[h.ID] = h
		}
	}
	var out []hostProblem
	for _, p := range rows {
		if p.HostID == nil || now.Sub(p.OpenedAt) < problemEmailWait {
			continue
		}
		h, ok := byID[*p.HostID]
		if !ok {
			continue
		}
		hp := hostProblem{id: p.ID, kind: p.Kind, subject: p.Subject, orgID: h.OrgID, hostID: h.ID, host: h.Name, lastSeen: h.LastSeenAt}
		if p.Kind == store.ProblemHostResource {
			_, hp.measurement, _ = parseResourceSubject(p.Subject)
			if hp.measurement != store.ResourceMem && hp.measurement != store.ResourceDisk {
				continue
			}
		}
		out = append(out, hp)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].host != out[j].host {
			return out[i].host < out[j].host
		}
		return out[i].subject < out[j].subject
	})
	return out, nil
}

// dueProblems is which of a person's open problems to mail now, given what
// was tried before (D5), and the rows that record this try, not yet sent.
// Nothing is due within l.ProblemGap of the last try.
func dueProblems(userID uuid.UUID, open []hostProblem, past []store.ProblemEmail, now time.Time, l NoticeLimits) ([]hostProblem, []store.ProblemEmail) {
	type key struct{ kind, subject string }
	last := map[key]store.ProblemEmail{}
	for _, e := range past {
		if now.Sub(e.TriedAt) < l.ProblemGap {
			return nil, nil
		}
		last[key{e.Kind, e.Subject}] = e
	}
	var due []hostProblem
	var records []store.ProblemEmail
	for _, p := range open {
		e, tried := last[key{p.kind, p.subject}]
		tries := 1
		switch {
		case tried && e.ProblemID == p.id:
			if e.SentAt != nil || e.Tries >= problemEmailTries {
				continue
			}
			tries = e.Tries + 1
		case tried && e.SentAt != nil && now.Sub(*e.SentAt) < l.ProblemQuiet:
			continue
		}
		due = append(due, p)
		records = append(records, store.ProblemEmail{UserID: userID, Kind: p.kind, Subject: p.subject, ProblemID: p.id, Tries: tries, TriedAt: now})
	}
	return due, records
}

// mailPerson sends one email about due and records the try. Its log lines
// name no address and none of the text.
func (s *Server) mailPerson(ctx context.Context, to store.ProblemRecipient, due []hostProblem, records []store.ProblemEmail, details *problemNumbers) error {
	idents, err := s.Store.ListIdentities(ctx, to.UserID)
	if err != nil {
		return err
	}
	if !account.AddressCurrent(idents, to.Email) || !s.takeProblemEmail(ctx, to.UserID) {
		return nil
	}
	msg, err := problemMessage(s.ConsoleOrigin, to.Language, to.Email, details.lines(ctx, to.Language, due))
	if err == nil {
		err = s.Mail.Send(ctx, msg)
	}
	if err != nil {
		status := 0
		var refused *mail.StatusError
		if errors.As(err, &refused) {
			status = refused.Status
		}
		s.logger().Error("host problem email not sent", "status", status)
	} else {
		sent := s.now()
		for i := range records {
			records[i].SentAt = &sent
		}
	}
	// The email is out, so its record is written even if the run ended.
	ctx, cancel := problemCtx(ctx)
	defer cancel()
	return s.Store.RecordProblemEmails(ctx, records)
}

// problemEmailDayRule is the share of the day's emails host problems have
// (docs/spec-signup-taken-address.md).
func (s *Server) problemEmailDayRule() ratelimit.Rule {
	return ratelimit.Rule{Kind: "problem-email-day", Window: 24 * time.Hour, Limit: s.mailShares().HostProblems}
}

// mailShares is the emails of a day by kind.
func (s *Server) mailShares() account.Shares {
	if s.MailShares == (account.Shares{}) {
		return account.SharesOf(0)
	}
	return s.MailShares
}

// takeProblemEmail takes one email of the server's hour, of its day and of the
// person's day, or none. Without one the problem is not recorded as mailed, so
// it goes out later if it is still open. One run sends at a time, so nothing takes a slot between.
func (s *Server) takeProblemEmail(ctx context.Context, userID uuid.UUID) bool {
	run := &s.problemEmailRun
	limits := run.limits.limiter(s.now)
	hourRule, personRule := s.noticeLimits().hourRule("problem-email"), s.noticeLimits().personRule("problem-email")
	if full, _, err := limits.Blocked(ctx, hourRule, "all"); err != nil || full {
		if hour := s.now().Truncate(time.Hour); !hour.Equal(run.limited) {
			run.limited = hour
			s.logger().Warn("host problem emails stopped for this hour (BOT_API_MAIL_NOTICES_HOUR)", "limit", hourRule.Limit)
		}
		return false
	}
	dayRule := s.problemEmailDayRule()
	if full, _, err := limits.Blocked(ctx, dayRule, "all"); err != nil || full {
		if day := s.now().Truncate(24 * time.Hour); !day.Equal(run.limitedDay) {
			run.limitedDay = day
			s.logger().Warn("host problem emails stopped for today (BOT_API_MAIL_DAILY_CAP)", "share", dayRule.Limit)
		}
		return false
	}
	if ok, _, err := limits.Allow(ctx, personRule, userID.String()); err != nil || !ok {
		return false
	}
	for _, r := range []ratelimit.Rule{hourRule, dayRule} {
		if ok, _, err := limits.Allow(ctx, r, "all"); err != nil || !ok {
			return false
		}
	}
	return true
}

// problemNumbers reads the current numbers of the problems being mailed,
// once per measurement and run.
type problemNumbers struct {
	s     *Server
	now   time.Time
	stats map[string]map[string]problemReading
}

// problemReading is a percentage (available memory, used disk) and, for a
// disk, its path.
type problemReading struct {
	percent float64
	path    string
}

// reading is the newest number for p; false when the host sent none or it
// could not be read, and the email then goes out without it.
func (n *problemNumbers) reading(ctx context.Context, p hostProblem, all []hostProblem) (problemReading, bool) {
	if n.stats == nil {
		n.stats = map[string]map[string]problemReading{}
	}
	// Another person's hosts may not be read yet: the subject decides.
	if got, ok := n.stats[p.measurement][p.subject]; ok {
		return got, true
	}
	seen := map[uuid.UUID]bool{}
	var ids []uuid.UUID
	for _, q := range all {
		if q.measurement == p.measurement && !seen[q.hostID] {
			seen[q.hostID] = true
			ids = append(ids, q.hostID)
		}
	}
	stats, err := n.s.Store.HostResourceStats(ctx, p.measurement, ids, n.now)
	if err != nil {
		return problemReading{}, false
	}
	if n.stats[p.measurement] == nil {
		n.stats[p.measurement] = map[string]problemReading{}
	}
	for _, st := range stats {
		r := problemReading{percent: st.Last, path: st.Path}
		if p.measurement == store.ResourceMem {
			r = problemReading{percent: percentOf(st.Short.Avg, st.Short.AvgTotal)}
			if st.Short.Count == 0 {
				continue
			}
		}
		n.stats[p.measurement][resourceSubject(st.HostID, p.measurement, st.Path)] = r
	}
	got, ok := n.stats[p.measurement][p.subject]
	return got, ok
}

func (n *problemNumbers) lines(ctx context.Context, language string, due []hostProblem) []problemLine {
	words := problemTexts[store.EmailLanguage(language)]
	out := make([]problemLine, 0, len(due))
	for _, p := range due {
		if p.measurement == "" {
			quiet := time.Duration(0)
			if p.lastSeen != nil {
				quiet = n.now.Sub(*p.lastSeen)
			}
			out = append(out, words.offlineLine(p.hostID, p.host, quiet))
			continue
		}
		r, ok := n.reading(ctx, p, due)
		if p.measurement == store.ResourceMem {
			out = append(out, words.memoryLine(p.hostID, p.host, r.percent, ok))
		} else {
			out = append(out, words.diskLine(p.hostID, p.host, r.path, r.percent, ok))
		}
	}
	return out
}

// --- the person's switch ----------------------------------------------------

type problemEmailsView struct {
	// Available is whether this server can send them.
	Available bool `json:"available"`
	On        bool `json:"on"`
}

// handleProblemEmailsPut is PUT /v1/me/problem-emails: the caller's own
// switch. Console session only, not audited, like the bell's read marks.
func (s *Server) handleProblemEmailsPut(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok || !requireConsole(w, p) {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	var body struct {
		On *bool `json:"on"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.On == nil {
		writeCode(w, "bad_request", "send on")
		return
	}
	if err := s.Store.SetProblemEmails(r.Context(), p.User.ID, *body.On); err != nil {
		s.fail(w, err)
		return
	}
	writeOK(w, http.StatusOK, problemEmailsView{Available: s.problemEmailsAvailable(), On: *body.On})
}
