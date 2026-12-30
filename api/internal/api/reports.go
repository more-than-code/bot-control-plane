package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	deployseal "github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/feedback"
	"github.com/more-than-code/product-kit/server/jsjson"
	"github.com/more-than-code/product-kit/server/oauth/connect"
	"github.com/more-than-code/product-kit/server/seal"
	"github.com/more-than-code/product-kit/server/settings"
)

// Reports about Deploybot itself (api-v1 v1.115, docs/spec-support-agent.md,
// step 1). Product Kit's server/feedback sends them to Defect Drainer and
// server/oauth/connect holds the connection; this file is what Deploybot
// decides: who may send, the limits, the role and the page.

const (
	reportPage = 20
	// reportSends is how many reports talk to Defect Drainer at once. Each
	// holds a database connection until Defect Drainer has answered.
	reportSends   = 4
	maxReportBody = 64 << 10

	roleOrgOwner      = "organization owner"
	roleOrgAdmin      = "organization admin"
	roleProjectMember = "project member"
	roleNewUser       = "new user"

	feedbackCallbackPath = "/v1/feedback-connection/callback"
	feedbackPage         = "/feedback-connection"

	msgReportsOff  = "reports are not available on this server right now; write to support@deploybot.dev instead"
	msgReportsBusy = "your last report is still being sent; try again in a moment"
)

// ReportLimits are the settings of how much is sent, all in 24 hours but
// ReportAdditions.
type ReportLimits struct {
	// Reports is BOT_FEEDBACK_DAY_REPORTS, over all people.
	Reports int
	// PersonReports is BOT_FEEDBACK_PERSON_DAY_REPORTS, over the form and over
	// MCP, and PersonAdditions is BOT_FEEDBACK_PERSON_DAY_ADDITIONS.
	PersonReports, PersonAdditions int
	// ReportAdditions is BOT_FEEDBACK_REPORT_ADDITIONS, what one report takes.
	ReportAdditions int
}

// ReportLimitsOf reads them from the settings.
func ReportLimitsOf(v settings.Values) ReportLimits {
	return ReportLimits{Reports: limits.Count(v, limits.ReportsDay), PersonReports: limits.Count(v, limits.ReportsPersonDay),
		PersonAdditions: limits.Count(v, limits.ReportsPersonDayAdditions), ReportAdditions: limits.Count(v, limits.ReportAdditions)}
}

// FeedbackOptions are the settings of the reports.
type FeedbackOptions struct {
	// URL is Defect Drainer's origin (BOT_FEEDBACK_URL).
	URL string
	// SealKey is BOT_SEAL_KEY, "<id>:<key>", or "" with a KMS key.
	SealKey string
	// Secrets seals the connection instead, once the server writes the new form
	// (api-v1 v1.144).
	Secrets *deployseal.Keeper
	// DraftKey is the key of the report drafts' ids, or nil while they are made
	// with SealKey (Locks.DraftKey).
	DraftKey func(context.Context) ([]byte, error)
	// ConsoleOrigin is where the owner's browser comes back to.
	ConsoleOrigin string
	// Limits are the limits now, asked for with every report.
	Limits func() ReportLimits
	Log    *slog.Logger
	Now    func() time.Time
	// intake replaces URL for the reports, not for the connection. Tests only.
	intake string
}

// Feedback sends the reports. A nil one is a server without BOT_FEEDBACK_URL.
type Feedback struct {
	connection *connect.Service
	send       func(context.Context, feedback.From, feedback.Report, [][]byte) (feedback.Saved, error)
	add        func(context.Context, string, feedback.Addition, [][]byte) (time.Time, error)
	remove     func(ctx context.Context, userID, reportID string) error
	limits     func() ReportLimits
	// draftKey makes the ids of the reports agents send.
	draftKey func(context.Context) ([]byte, error)
	slots    chan struct{} // reports of text
	forms    chan struct{} // reports with pictures
	sending  sync.Map      // by user id
}

type reportLanguage struct{}

// NewFeedback wires the kit's sender and connection over the store's two
// parts. Its error names a setting and holds no secret.
func NewFeedback[Tx any](o FeedbackOptions, reports feedback.FollowUpStore[Tx], connection connect.Store) (*Feedback, error) {
	var box *seal.Box
	var err error
	if o.SealKey != "" || !o.Secrets.HasKMS() {
		if box, err = seal.Parse(o.SealKey); err != nil {
			return nil, errors.New("BOT_SEAL_KEY must be <id>:<key>, the key 32 random bytes in base64")
		}
	}
	var lock connect.Lock
	if o.Secrets.HasKMS() {
		lock = feedbackLock{box: box, keys: o.Secrets}
	}
	conn, err := connect.New(connect.Config{
		Name: "defect_drainer", Issuer: strings.TrimRight(o.URL, "/"), ResourcePath: "/api/intake", Scope: "intake:write",
		ClientName: "Deploybot", RedirectURL: strings.TrimRight(o.ConsoleOrigin, "/") + feedbackCallbackPath,
		Fields: []string{"project_name"}, Box: box, Lock: lock, Store: connection, Logger: o.Log,
	})
	if err != nil {
		return nil, errors.New("BOT_FEEDBACK_URL must be an https origin such as https://api.example.com, and BOT_API_CONSOLE_ORIGIN https too")
	}
	// The kit takes a zero for a default of its own.
	if l := o.Limits(); min(l.Reports, l.PersonReports, l.PersonAdditions, l.ReportAdditions) < 1 {
		return nil, errors.New("every BOT_FEEDBACK limit must be 1 or more")
	}
	if o.intake == "" {
		o.intake = o.URL
	}
	config := feedback.Config[Tx]{
		Store: reports, Product: "deploybot", URL: o.intake, Area: "user-report",
		Token: func(ctx context.Context) (string, string, error) {
			t, err := conn.Token(ctx)
			if errors.Is(err, connect.ErrNotConnected) {
				return "", "", nil
			}
			return t.Secret(), t.ID, err
		},
		Ended: func(ctx context.Context, id string) {
			if err := conn.MarkEnded(ctx, id); err != nil {
				o.Log.Error("could not mark the feedback connection as ended")
			}
		},
		Reporters: []string{roleOrgOwner, roleOrgAdmin, roleProjectMember, roleNewUser},
		Sources: map[string]string{
			reportSource(feedback.ClientWeb): "console", reportSource(feedback.ClientIOS): "phone app",
			reportSource(feedback.ClientAndroid): "phone app", reportSource(feedback.ClientMCP): "MCP",
		},
		Redact: redactReport,
		Context: func(ctx context.Context, _ Tx, _ string, _ feedback.Report) (*jsjson.Object, error) {
			language, _ := ctx.Value(reportLanguage{}).(string)
			if language == "" {
				return nil, nil
			}
			return jsjson.NewObject("language", language), nil
		},
		Log: o.Log, Now: o.Now,
	}
	// The kit's sender is its settings and nothing else, so each report gets one
	// with the limits as they are then.
	sender := func(pictures [][]byte) (*feedback.Sender[Tx], error) {
		c, l := config, o.Limits()
		c.ProductLimit, c.AdditionsPerDay, c.AdditionsPerReport = l.Reports, l.PersonAdditions, l.ReportAdditions
		if len(pictures) > 0 {
			c.Timeout = reportFormPush
		}
		return feedback.New(c)
	}
	if _, err := sender(nil); err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, []byte(o.SealKey))
	mac.Write([]byte("deploybot report draft id"))
	oldDraftKey := mac.Sum(nil)
	return &Feedback{
		limits:     o.Limits,
		connection: conn,
		send: func(ctx context.Context, from feedback.From, r feedback.Report, pictures [][]byte) (feedback.Saved, error) {
			to, err := sender(pictures)
			if err != nil {
				return feedback.Saved{}, err
			}
			return to.SendWithPictures(ctx, from, r, pictures)
		},
		add: func(ctx context.Context, userID string, a feedback.Addition, pictures [][]byte) (time.Time, error) {
			to, err := sender(pictures)
			if err != nil {
				return time.Time{}, err
			}
			return to.Add(ctx, userID, a, pictures)
		},
		remove: func(ctx context.Context, userID, reportID string) error {
			from, err := sender(nil)
			if err != nil {
				return err
			}
			_, err = from.Delete(ctx, userID, reportID)
			if !errors.Is(err, feedback.ErrGone) {
				return err
			}
			// Defect Drainer has no such report any more: erase this copy too.
			return reports.Locked(ctx, userID, func(ctx context.Context, tx Tx) error { return reports.Erase(ctx, tx, userID, reportID) })
		},
		draftKey: func(ctx context.Context) ([]byte, error) {
			if o.DraftKey != nil {
				if key, err := o.DraftKey(ctx); key != nil || err != nil {
					return key, err
				}
			}
			if o.SealKey == "" {
				return nil, deployseal.ErrUnconfirmed
			}
			return oldDraftKey, nil
		},
		slots: make(chan struct{}, reportSends),
		forms: make(chan struct{}, reportForms),
	}, nil
}

func reportSource(client string) string { return "deploybot-" + client }

// reseal is row, the connection in its old form, sealed for the keys in use and
// opened once.
func (f *Feedback) reseal(ctx context.Context, keys *deployseal.Keeper, row store.SealedRow) (store.SealedRow, error) {
	if f == nil {
		return row, errDecrypt // without BOT_FEEDBACK_URL nothing opens it
	}
	c := connect.Connection{ID: row.ID[0], SealedToken: string(row.Cells[0].Ciphertext)}
	text, err := f.connection.Reseal(ctx, c)
	if errors.Is(err, seal.ErrOpen) {
		return row, errDecrypt
	}
	if err != nil {
		return row, err
	}
	next := row
	next.Cells = []store.SealedCell{{Ciphertext: []byte(text)}}
	_, err = openCell(ctx, nil, keys, next, 0, deployseal.FeedbackConnectionAAD())
	return next, err
}

// feedbackStatusWait bounds what a page waits for AWS to learn whether reports
// can be sent. Fixed: it only keeps every page of the console from waiting.
const feedbackStatusWait = time.Second

// available reports whether a report can be sent. A failed read is no.
func (f *Feedback) available(ctx context.Context) bool {
	if f == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, feedbackStatusWait)
	defer cancel()
	info, err := f.connection.Status(ctx)
	return err == nil && info.Status == connect.Connected
}

// failReport answers an error of the kit with the kit's own code.
func (s *Server) failReport(w http.ResponseWriter, err error) {
	if status, code, ok := feedback.Status(err); ok {
		msg := strings.ReplaceAll(code, "_", " ")
		if code == feedback.CodeUnavailable {
			msg = msgReportsOff
		}
		if status == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "3600") // the limits are of the last 24 hours
		}
		write(w, status, code, msg, nil)
		return
	}
	s.fail(w, err)
}

// startReport takes the caller's place among the reports on their way to
// Defect Drainer. done must be called when ok; it writes the refusal itself.
func (s *Server) startReport(w http.ResponseWriter, r *http.Request, p principal) (done func(), ok bool) {
	f := s.Feedback
	if f == nil {
		s.failReport(w, feedback.ErrUnavailable)
		return nil, false
	}
	leave, ok := s.enterReport(w, p.User.ID)
	if !ok {
		return nil, false
	}
	select {
	case f.slots <- struct{}{}:
		return func() { <-f.slots; leave() }, true
	case <-r.Context().Done():
		leave()
		return nil, false
	}
}

func reportBody(w http.ResponseWriter, r *http.Request) (any, bool) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxReportBody))
	var body any
	if err == nil {
		body, err = jsjson.ParseBody(raw)
	}
	if err != nil {
		write(w, http.StatusBadRequest, feedback.CodeInvalidBody, "invalid body", nil)
		return nil, false
	}
	return body, true
}

type reportView struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Title     string    `json:"title"`
	Details   string    `json:"details"`
	CreatedAt time.Time `json:"created_at"`
}

func viewReport(r store.SentReport) reportView {
	return reportView{ID: r.ID, Kind: r.Kind, Title: r.Title, Details: r.Details, CreatedAt: r.CreatedAt}
}

// listedReport is a report in the list, with what was added to it later (v1.134)
// and the pictures that can be shown (v1.136).
type listedReport struct {
	reportView
	Pictures  []reportPictureView  `json:"pictures"`
	Additions []reportAdditionView `json:"additions"`
}

// reportPictureView names a picture for GET /v1/reports/{id}/pictures/{picture_id}.
type reportPictureView struct {
	ID uuid.UUID `json:"id"`
}

func viewPictures(ids []uuid.UUID) []reportPictureView {
	out := make([]reportPictureView, 0, len(ids))
	for _, id := range ids {
		out = append(out, reportPictureView{id})
	}
	return out
}

type reportAdditionView struct {
	Note      string              `json:"note"`
	CreatedAt time.Time           `json:"created_at"`
	Pictures  []reportPictureView `json:"pictures"`
}

func viewListedReport(r store.SentReport) listedReport {
	out := listedReport{reportView: viewReport(r), Pictures: viewPictures(r.Pictures), Additions: make([]reportAdditionView, 0, len(r.Additions))}
	for _, a := range r.Additions {
		out.Additions = append(out.Additions, reportAdditionView{Note: a.Note, CreatedAt: a.CreatedAt, Pictures: viewPictures(a.Pictures)})
	}
	return out
}

// handleReportSend is POST /v1/reports, with pictures since v1.119. The answer holds the text as it was
// sent, after redaction.
func (s *Server) handleReportSend(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	body, pictures, done, ok := s.reportInput(w, r, p, "report")
	if !ok {
		return
	}
	defer done()
	userID := p.User.ID.String()
	report, err := s.readReport(r.Context(), p, userID, body)
	if err != nil {
		s.failReport(w, err)
		return
	}
	role, err := s.reporterRole(r.Context(), p.User.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	language, err := s.Store.UserLanguage(r.Context(), p.User.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	ctx := context.WithValue(r.Context(), reportLanguage{}, language)
	saved, err := s.Feedback.send(ctx, feedback.From{
		UserID: userID, Reporter: role, Source: reportSource(report.Client), DailyLimit: s.Feedback.limits().PersonReports,
	}, report, pictures.sent)
	if err == nil && saved.Deleted {
		err = feedback.ErrGone
	}
	if err != nil {
		s.failReport(w, err)
		return
	}
	// It is sent: the rest also when the person has gone.
	ctx = context.WithoutCancel(ctx)
	s.auditOK(ctx, p, store.AuditRow{Action: audit.ActionReportSend, Detail: map[string]any{"report": report.ID}})
	s.ReportCopies.keep(ctx, p.User.ID, report.ID, "", pictures.copies)
	sent, err := s.Store.GetReport(ctx, p.User.ID, report.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeOK(w, http.StatusCreated, viewReport(sent))
}

// readReport reads the form's body, or an agent's draft, which has no id, page
// or client of its own.
func (s *Server) readReport(ctx context.Context, p principal, userID string, body any) (feedback.Report, error) {
	if p.agent() {
		draft, err := feedback.ReadDraft(body)
		if err != nil {
			return feedback.Report{}, err
		}
		key, err := s.Feedback.draftKey(ctx)
		if err != nil {
			return feedback.Report{}, err
		}
		return feedback.Report{
			ID: feedback.DraftID(key, userID, draft, s.now()), Draft: draft, Client: feedback.ClientMCP,
		}, nil
	}
	report, err := feedback.ReadReport(body)
	report.Route = reportRoute(report.Route)
	return report, err
}

// reporterRole is all that Defect Drainer learns about the sender.
func (s *Server) reporterRole(ctx context.Context, userID uuid.UUID) (string, error) {
	projects, err := s.Store.ListAllProjects(ctx, userID)
	if err != nil {
		return "", err
	}
	if len(projects) == 0 {
		return roleNewUser, nil
	}
	orgs, err := s.Store.ListUserOrgs(ctx, userID)
	if err != nil {
		return "", err
	}
	// Everyone owns an organization of their own from the start: only one
	// that holds a project of theirs says something about them.
	role := roleProjectMember
	for _, o := range orgs {
		holds := slices.ContainsFunc(projects, func(p store.Project) bool { return p.OrgID == o.ID })
		switch {
		case holds && o.Role == store.OrgRoleOwner:
			return roleOrgOwner, nil
		case holds && o.Role == store.OrgRoleAdmin:
			role = roleOrgAdmin
		}
	}
	return role, nil
}

// handleReportList is GET /v1/reports: the caller's own, newest first.
func (s *Server) handleReportList(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	var before *store.Cursor
	if raw := r.URL.Query().Get("before"); raw != "" {
		var err error
		if before, err = decodeCursor(raw); err != nil {
			writeCode(w, "bad_request", "invalid before")
			return
		}
	}
	reports, next, err := s.Store.ListReports(r.Context(), p.User.ID, reportPage, before)
	if err != nil {
		s.fail(w, err)
		return
	}
	items := make([]listedReport, 0, len(reports))
	for _, report := range reports {
		items = append(items, viewListedReport(report))
	}
	writeList(w, items, next)
}

// reportID is the {id} of a report route, as the kit stores it.
func reportID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		write(w, http.StatusNotFound, feedback.CodeReportNotFound, "report not found", nil)
		return "", false
	}
	return id.String(), true
}

// handleReportAdd is POST /v1/reports/{id}/additions.
func (s *Server) handleReportAdd(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	id, ok := reportID(w, r)
	if !ok {
		return
	}
	body, pictures, done, ok := s.reportInput(w, r, p, "addition")
	if !ok {
		return
	}
	defer done()
	addition, err := feedback.ReadAddition(body)
	if err != nil {
		s.failReport(w, err)
		return
	}
	addition.ReportID = id
	at, err := s.Feedback.add(r.Context(), p.User.ID.String(), addition, pictures.sent)
	if err != nil {
		s.failReport(w, err)
		return
	}
	ctx := context.WithoutCancel(r.Context())
	s.auditOK(ctx, p, store.AuditRow{Action: audit.ActionReportAdd, Detail: map[string]any{"report": id}})
	s.ReportCopies.keep(ctx, p.User.ID, id, addition.ID, pictures.copies)
	writeOK(w, http.StatusCreated, map[string]any{"id": addition.ID, "created_at": at})
}

// handleReportDelete is DELETE /v1/reports/{id}: in Defect Drainer first, then
// its text here.
func (s *Server) handleReportDelete(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	done, ok := s.startReport(w, r, p)
	if !ok {
		return
	}
	defer done()
	id, ok := reportID(w, r)
	if !ok {
		return
	}
	if err := s.Feedback.remove(r.Context(), p.User.ID.String(), id); err != nil {
		s.failReport(w, err)
		return
	}
	s.ReportCopies.deleteSoon()
	s.auditOK(context.WithoutCancel(r.Context()), p, store.AuditRow{Action: audit.ActionReportDelete, Detail: map[string]any{"report": id}})
	writeOK(w, http.StatusOK, nil)
}

var reportCode = regexp.MustCompile(`^[0-9A-Z]{4}-[0-9A-Z]{4}$`)

// handleReportLookup is GET /v1/feedback-connection/reports/{code}: who sent
// the report with this code, for the server's owner, so that they can answer.
func (s *Server) handleReportLookup(w http.ResponseWriter, r *http.Request) {
	p, ok := s.feedbackOwner(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	code := strings.ToUpper(strings.TrimSpace(r.PathValue("code")))
	var found []store.FoundReport
	if reportCode.MatchString(code) {
		var err error
		if found, err = s.Store.ReportsByCode(r.Context(), code); err != nil {
			s.fail(w, err)
			return
		}
	}
	if len(found) == 0 {
		write(w, http.StatusNotFound, feedback.CodeReportNotFound, "report not found", nil)
		return
	}
	s.auditOK(context.WithoutCancel(r.Context()), p, store.AuditRow{Action: audit.ActionReportLookup, Detail: map[string]any{"code": code}})
	type item struct {
		reportView
		Code    string `json:"code"`
		ItemID  string `json:"item_id"`
		Deleted bool   `json:"deleted"`
		User    struct {
			Name  string `json:"name"`
			Email string `json:"email"`
		} `json:"user"`
	}
	items := make([]item, 0, len(found))
	for _, f := range found {
		it := item{reportView: viewReport(f.SentReport), Code: f.Reference, ItemID: f.ItemID, Deleted: f.Deleted}
		it.User.Name, it.User.Email = f.UserName, f.UserEmail
		items = append(items, it)
	}
	writeOK(w, http.StatusOK, map[string]any{"items": items})
}
