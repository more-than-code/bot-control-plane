package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/auth"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// The bigger jobs of the assistant (api-v1 v1.157,
// docs/spec-assistant-requests.md). A request is the one an AI app makes: the
// person answers it on its page, and the card only leads there. A step (a
// backup, or taking the chat's request back) has no plan and runs one fixed
// function on Confirm. The tools are in assistant_request_tools.go.

const (
	changeSetup           = "setup"
	changeDatabaseSetup   = "database_setup"
	changeDatabaseRestore = "database_restore"
	changeDatabaseMove    = "database_move"
	changeVolumeCopy      = "volume_copy"
	changeHostApproval    = "host_approval"
	changeHostRemoval     = "host_removal"
	changeBackup          = "backup"
	changeTakeBack        = "take_back"

	outcomeApproved = "approved" // the person approved the request on its page
	outcomeQueued   = "queued"   // a backup waits for its turn

	msgActionOnPage = "this request is answered on its own page"
	stepsRanBefore  = "These steps had run already and stay as they are: "
)

// assistantRequestKinds are the kinds of a request: its type and its page.
var assistantRequestKinds = map[string]struct{ requestType, page string }{
	changeSetup:           {store.RequestTypeSetup, "/setup/"},
	changeDatabaseSetup:   {store.RequestTypeDatabase, "/database/"},
	changeDatabaseRestore: {store.RequestTypeRestore, "/restore/"},
	changeDatabaseMove:    {store.RequestTypeMove, "/move/"},
	changeVolumeCopy:      {store.RequestTypeVolumeCopy, "/copy-volume/"},
	changeHostApproval:    {store.RequestTypeHostApproval, "/enroll/"},
	changeHostRemoval:     {store.RequestTypeRemoval, "/remove/"},
}

// unprotectedKinds may be confirmed on a protected project without the
// passkey, as their routes allow. Every kind that is not here is guarded.
var unprotectedKinds = map[string]bool{changeBackup: true, changeTakeBack: true}

var (
	errSetupRunning   = errors.New(msgSetupRunning)
	errRemovalRunning = errors.New(msgRemovalRunning)

	errAssistantTyped     = errors.New("the person did not type this turn, so there is no card. Say what happened and what you suggest, and wait for their message")
	errAssistantAnswering = errors.New("the person is approving the request of the earlier card right now, so there is no new card. Say so, and that they can ask again when it has ended")
	errAssistantAlready   = errors.New("everything asked for is true already, so there is no card. Say so")
	errAssistantNoRequest = errors.New("no request of this chat is waiting. One that their own AI agent or another chat made is declined on its page: the console lists it under Requests")
	errAssistantCode      = errors.New("the person did not type this code in this chat, so there is no card. Ask them to type the code that the server shows")
	errAssistantSource    = errors.New("the person did not type this name in this chat, so there is no card. Ask them to type the whole name of the setting that holds the database's address, as env_set.KEY, never the address itself, or show the button to the project's databases page")
	errAssistantName      = errors.New("a name may not hold control or invisible characters")
)

func requestRunning(err error) bool {
	return errors.Is(err, errSetupRunning) || errors.Is(err, errRemovalRunning)
}

// takeBack withdraws p's request that nobody answered, whatever its type. ran
// names the steps of a setup that had run before. Every way of taking a
// request back goes through here: an approval of a setup or a removal runs in
// several steps while its row still says pending, and then wins. A hash is of
// one type, so taking both guards never holds up another request.
func (s *Server) takeBack(ctx context.Context, p principal, hash []byte) (closed store.ClosedRequest, ran []string, err error) {
	if !s.setupRuns.begin(hash) {
		return closed, nil, errSetupRunning
	}
	defer s.setupRuns.end(hash)
	if !s.removalRuns.begin(hash) {
		return closed, nil, errRemovalRunning
	}
	defer s.removalRuns.end(hash)
	closed, err = s.withdrawRequest(ctx, p, hash)
	if err != nil || closed.Type != store.RequestTypeSetup {
		return closed, nil, err
	}
	req, err := s.Store.GetSetupRequest(ctx, hash)
	if err != nil {
		s.logger().Error("could not read which steps of a request had run")
		return closed, nil, nil
	}
	for _, st := range req.Steps {
		if st.State == store.StepDone {
			ran = append(ran, req.StepID(st))
		}
	}
	return closed, ran, nil
}

func ranDetail(ran []string) string {
	if len(ran) == 0 {
		return ""
	}
	return foreignText(stepsRanBefore + strings.Join(ran, ", "))
}

// closeAction takes the request of a back and ends a in state. A request that
// has ended by itself leaves a to settledAction.
func (s *Server) closeAction(ctx context.Context, p principal, a store.AssistantAction, state string) error {
	_, ran, err := s.takeBack(ctx, p, a.PlanHash)
	if err != nil {
		return err
	}
	return s.Store.SettleAssistantRequest(ctx, a.ID, store.AssistantActionEnd{State: state, Detail: ranDetail(ran)}, s.now().UTC())
}

// assistantRequest is what every request has, of the type an action names.
func (s *Server) assistantRequest(ctx context.Context, requestType string, hash []byte) (store.RequestMeta, error) {
	switch requestType {
	case store.RequestTypeSetup:
		r, err := s.Store.GetSetupRequest(ctx, hash)
		return r.RequestMeta, err
	case store.RequestTypeDatabase, store.RequestTypeRestore, store.RequestTypeMove:
		r, err := s.Store.GetDatabaseRequest(ctx, hash)
		return r.RequestMeta, err
	case store.RequestTypeVolumeCopy:
		r, err := s.Store.GetVolumeCopyRequest(ctx, hash)
		return r.RequestMeta, err
	case store.RequestTypeHostApproval:
		r, err := s.Store.GetHostApproval(ctx, hash)
		return r.RequestMeta, err
	case store.RequestTypeRemoval:
		r, err := s.Store.GetRemovalRequest(ctx, hash)
		return r.RequestMeta, err
	}
	return store.RequestMeta{}, store.ErrNotFound
}

// settledRequest is an open request's action as the request stands now: the
// person may have answered on the page, in this tab or another.
func (s *Server) settledRequest(ctx context.Context, a store.AssistantAction) store.AssistantAction {
	req, err := s.assistantRequest(ctx, a.RequestType, a.PlanHash)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return a
	}
	var end store.AssistantActionEnd
	switch {
	case err != nil: // deleted with its organization or project, or long ago
		end = store.AssistantActionEnd{State: store.ActionWithdrawn, Outcome: outcomeUnknown}
	case req.State == store.RequestApproved:
		end = store.AssistantActionEnd{State: store.ActionDone, Outcome: outcomeApproved}
	case req.State == store.RequestDeclined:
		end.State = store.ActionCancelled
	case req.State == store.RequestWithdrawn:
		end.State = store.ActionWithdrawn
	default:
		a.ExpiresAt = req.ExpiresAt // a later request for the same thing ends it early
		return a
	}
	at := s.now().UTC()
	if req.DoneAt != nil {
		at = req.DoneAt.UTC()
	}
	err = s.settle(func(ctx context.Context) error {
		err := s.Store.SettleAssistantRequest(ctx, a.ID, end, at)
		if errors.Is(err, store.ErrNotFound) {
			return nil // ended by another call, or deleted with its chat
		}
		return err
	})
	if err != nil {
		s.logger().Error("could not keep how an assistant's request ended")
	}
	a.State, a.Outcome, a.Detail, a.DecidedAt = end.State, end.Outcome, end.Detail, &at
	return a
}

// runStep carries out a confirmed step: one of two fixed functions, never a
// stored route.
func (s *Server) runStep(r *http.Request, p principal, a store.AssistantAction) store.AssistantActionEnd {
	switch a.Kind {
	case changeBackup:
		return s.runBackupStep(r, a)
	case changeTakeBack:
		closed, ran, err := s.takeBack(r.Context(), p, a.PlanHash)
		switch {
		case err == nil && closed.State == store.RequestDeclined, errors.Is(err, store.ErrRequestUsed):
			return store.AssistantActionEnd{State: store.ActionFailed, Outcome: outcomeRefused, Detail: msgWithdrawAnswered}
		case requestRunning(err):
			return store.AssistantActionEnd{State: store.ActionFailed, Outcome: outcomeRefused, Detail: err.Error()}
		case errors.Is(err, store.ErrNotFound):
			return store.AssistantActionEnd{State: store.ActionFailed, Outcome: outcomeChanged}
		case err == nil && closed.State != store.RequestWithdrawn: // a newer request for the same thing had ended it
			return store.AssistantActionEnd{State: store.ActionFailed, Outcome: outcomeChanged}
		case err == nil:
			return store.AssistantActionEnd{State: store.ActionDone, Outcome: outcomeSucceeded, Detail: ranDetail(ran)}
		}
	}
	return store.AssistantActionEnd{State: store.ActionFailed, Outcome: outcomeError}
}

// runBackupStep starts the backup through its route, as the person's own
// session, if the name still belongs to the database on the card.
func (s *Server) runBackupStep(r *http.Request, a store.AssistantAction) store.AssistantActionEnd {
	db, err := s.Store.GetDatabase(r.Context(), a.ProjectID, a.Entry)
	if errors.Is(err, store.ErrNotFound) || err == nil && (a.DatabaseID == nil || db.ID != *a.DatabaseID) {
		return store.AssistantActionEnd{State: store.ActionFailed, Outcome: outcomeChanged}
	}
	if err != nil {
		return store.AssistantActionEnd{State: store.ActionFailed, Outcome: outcomeError}
	}
	r.SetPathValue("id", a.ProjectID.String())
	r.SetPathValue("name", a.Entry)
	w := &memoryResponse{header: http.Header{}}
	s.handleDatabaseBackup(w, r)
	env, ok := w.envelope()
	switch {
	case !ok:
		env.Code = "error"
	case env.Code == "ok":
		return store.AssistantActionEnd{State: store.ActionDone, Outcome: outcomeQueued}
	case env.Code == "rate_limited":
		return store.AssistantActionEnd{State: store.ActionFailed, Outcome: outcomeRefused, Detail: foreignText(env.Msg)}
	}
	return answerEnd(a.Kind, env.Code, env.Msg)
}

// openRequest is the chat's request that nobody has answered, or nil.
func (t *assistantTurn) openRequest(ctx context.Context) (*store.AssistantAction, error) {
	a, err := t.s.Store.OpenAssistantRequest(ctx, t.p.User.ID, t.chat, t.s.now().UTC())
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, errAssistantRead
	}
	return &a, nil
}

// mayCard says whether a card may be made now, and which request of the chat
// it would replace. In a turn that nobody typed there is none beside an open
// request, and none that follows from the end of a request or a step (R5).
func (t *assistantTurn) mayCard(ctx context.Context) (replaces *store.AssistantAction, err error) {
	if t.prepared {
		return nil, errAssistantOneCard
	}
	open, err := t.openRequest(ctx)
	if err != nil {
		return nil, err
	}
	if t.followUp != nil && (open != nil || t.followUp.PlanTable == store.PlanRequest || t.followUp.PlanTable == store.PlanStep) {
		return nil, errAssistantTyped
	}
	return open, nil
}

// replace takes the chat's older request back, for the new card id. One the
// person answered meanwhile is left as it is. ctx outlives a stopped turn.
func (t *assistantTurn) replace(ctx context.Context, id uuid.UUID, old *store.AssistantAction) error {
	if old == nil {
		return nil
	}
	ctx, p := t.asAssistant(ctx, id.String())
	switch err := t.s.closeAction(ctx, p, *old, store.ActionWithdrawn); {
	case err == nil, errors.Is(err, store.ErrRequestUsed), errors.Is(err, store.ErrNotFound):
		return nil
	case requestRunning(err):
		return errAssistantAnswering
	default:
		return errAssistantRead
	}
}

// keep stores a new action, the last step of making a card.
func (t *assistantTurn) keep(ctx context.Context, a store.AssistantAction) (any, error) {
	switch err := t.s.Store.PutAssistantAction(ctx, a); {
	case errors.Is(err, store.ErrConflict): // another tab made a request meanwhile
		return nil, errAssistantOneCard
	case err != nil:
		t.s.logger().Error("could not keep a change the assistant prepared")
		return nil, errAssistantRead
	}
	t.prepared = true
	return t.s.actionView(ctx, a), nil
}

// newCard is an action of this chat for a project, an organization or both,
// with the names of what the person can see.
func (t *assistantTurn) newCard(ctx context.Context, kind, level, projectID, orgID string) (a store.AssistantAction, err error) {
	if t.followUp != nil {
		return a, errAssistantTyped
	}
	if err := t.s.limitAssistantActions(ctx, t.p.User.ID); err != nil {
		return a, err
	}
	a = store.AssistantAction{ID: uuid.New(), UserID: t.p.User.ID, ChatID: t.chat, Kind: kind, Level: level,
		IdempotencyKey: uuid.NewString(), State: store.ActionOpen}
	if projectID != "" {
		project, err := t.thing(ctx, "/projects/{id}", projectID)
		if err != nil {
			return a, err
		}
		a.ProjectID, a.ProjectName = uuid.MustParse(projectID), project.Name
		stored, err := t.s.Store.GetProject(ctx, a.ProjectID)
		if err != nil {
			return a, errAssistantRead
		}
		org, err := t.s.Store.GetOrg(ctx, stored.OrgID)
		if err != nil {
			return a, errAssistantRead
		}
		a.OrgID, a.OrgName = &org.ID, foreignText(org.Name)
		return a, nil
	}
	org, err := t.thing(ctx, "/orgs/{id}", orgID)
	if err != nil {
		return a, err
	}
	id := uuid.MustParse(orgID)
	a.OrgID, a.OrgName = &id, org.Name
	return a, nil
}

// requestedChange is a request for ask: the route that makes it, and what the
// card shows of what was stored.
type requestedChange struct {
	kind, level    string
	projectID, org string // one of the two is enough
	entry          string
	pattern        string
	body           any
	// hide are words that a refusal may hold and the model does not get.
	hide []string
	// stored reads the request and says what the card shows. It may set the
	// action's level, project and entry.
	stored func(ctx context.Context, hash []byte, a *store.AssistantAction) ([]assistantField, error)
}

// ask makes one request as the assistant and keeps it as the chat's open
// action. The one-time id of its link ends here: the action holds its hash.
func (t *assistantTurn) ask(ctx context.Context, change requestedChange) (any, error) {
	older, err := t.mayCard(ctx)
	if err != nil {
		return nil, err
	}
	a, err := t.newCard(ctx, change.kind, change.level, change.projectID, change.org)
	if err != nil {
		return nil, err
	}
	a.Entry, a.PlanTable, a.RequestType = change.entry, store.PlanRequest, assistantRequestKinds[change.kind].requestType
	id := change.org
	if change.projectID != "" {
		id = change.projectID
	}
	// From here on a stopped turn may leave no request without its card.
	ctx = context.WithoutCancel(ctx)
	env, status, err := t.dispatch(ctx, a.ID.String(), change.pattern, map[string]string{"id": id}, nil, change.body)
	if err != nil {
		return nil, err
	}
	for _, name := range change.hide {
		env.Msg = strings.ReplaceAll(env.Msg, name, "the setting with the database's address")
	}
	if env.Code == "not_found" && env.Msg != "not found" {
		return nil, errors.New("there is no card. The reason: " + foreignText(env.Msg))
	}
	if env.Code != "ok" {
		return nil, refusedPlan(env)
	}
	var made struct {
		ID        *string   `json:"request_id"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if status == http.StatusOK {
		return nil, errAssistantAlready
	}
	if status != http.StatusCreated || json.Unmarshal(env.Payload, &made) != nil || made.ID == nil {
		t.s.logger().Error("a route answered the assistant without a request")
		return nil, errAssistantRead
	}
	a.PlanHash, a.CreatedAt, a.ExpiresAt = secret.Hash(*made.ID), t.s.now().UTC(), made.ExpiresAt
	view, err := t.keepRequest(ctx, a, change, older)
	if err != nil {
		mine, p := t.asAssistant(ctx, a.ID.String())
		if _, _, undo := t.s.takeBack(mine, p, a.PlanHash); undo != nil {
			t.s.logger().Error("could not take back a request the assistant has no card for")
		}
		return nil, err
	}
	return view, nil
}

func (t *assistantTurn) keepRequest(ctx context.Context, a store.AssistantAction, change requestedChange, older *store.AssistantAction) (any, error) {
	rows, err := change.stored(ctx, a.PlanHash, &a)
	if err != nil {
		return nil, err
	}
	if rows, err = cardRows(rows); err != nil {
		return nil, err
	}
	if len(rows) == 0 { // what it names was gone by the time it was read
		return nil, errAssistantMissing
	}
	if a.Changes, err = json.Marshal(rows); err != nil {
		return nil, errAssistantRead
	}
	if err := t.replace(ctx, a.ID, older); err != nil {
		return nil, err
	}
	return t.keep(ctx, a)
}

// prepareBackup prepares a backup now.
func (t *assistantTurn) prepareBackup(ctx context.Context, in assistantInput) (any, error) {
	older, err := t.mayCard(ctx)
	if err != nil {
		return nil, err
	}
	a, err := t.newCard(ctx, changeBackup, levelOrdinary, in.ProjectID, "")
	if err != nil {
		return nil, err
	}
	agent, _ := t.asAssistant(ctx, a.ID.String())
	if authz.Authorize(agent, t.p.User.ID, a.ProjectID, authz.CapMembers) != nil {
		return nil, errAssistantRole
	}
	db, err := t.s.Store.GetDatabase(ctx, a.ProjectID, in.Database)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errAssistantMissing
	}
	if err != nil {
		return nil, errAssistantRead
	}
	off := &memoryResponse{header: http.Header{}}
	if !t.s.databaseJobsOn(off, db) {
		env, _ := off.envelope()
		return nil, refusedPlan(env)
	}
	// The row needs a hash of its own, and there is no plan to take one from.
	hash := sha256.Sum256([]byte("assistant step " + a.ID.String()))
	if host, err := t.thing(ctx, "/hosts/{id}", db.HostID.String()); err == nil {
		a.HostID, a.HostName = &db.HostID, host.Name
	}
	a.Entry, a.DatabaseID, a.PlanTable, a.PlanHash, a.Changes = db.Name, &db.ID, store.PlanStep, hash[:], json.RawMessage("[]")
	a.CreatedAt = t.s.now().UTC()
	a.ExpiresAt = a.CreatedAt.Add(store.ConfirmationTTL)
	ctx = context.WithoutCancel(ctx)
	if err := t.replace(ctx, a.ID, older); err != nil {
		return nil, err
	}
	return t.keep(ctx, a)
}

// prepareTakeBack prepares taking the chat's own open request back. It takes
// no id (R4).
func (t *assistantTurn) prepareTakeBack(ctx context.Context, _ assistantInput) (any, error) {
	open, err := t.mayCard(ctx)
	if err != nil {
		return nil, err
	}
	if t.followUp != nil {
		return nil, errAssistantTyped
	}
	if open == nil {
		return nil, errAssistantNoRequest
	}
	if err := t.s.limitAssistantActions(ctx, t.p.User.ID); err != nil {
		return nil, err
	}
	now := t.s.now().UTC()
	a := store.AssistantAction{
		ID: uuid.New(), UserID: t.p.User.ID, ChatID: t.chat, Kind: changeTakeBack, Level: levelOrdinary, State: store.ActionOpen,
		ProjectID: open.ProjectID, ProjectName: open.ProjectName, OrgID: open.OrgID, OrgName: open.OrgName, Entry: open.Entry,
		PlanTable: store.PlanStep, PlanHash: open.PlanHash, RequestType: open.RequestType, IdempotencyKey: uuid.NewString(),
		CreatedAt: now, ExpiresAt: now.Add(store.ConfirmationTTL),
	}
	if a.ExpiresAt.After(open.ExpiresAt) {
		a.ExpiresAt = open.ExpiresAt
	}
	if a.Changes, err = json.Marshal([]assistantField{{Field: "request", To: open.Kind}}); err != nil {
		return nil, errAssistantRead
	}
	return t.keep(ctx, a)
}

// typedCode says whether the person typed a waiting server's code in this chat
// (R8). Whole words count, each in its normal form.
func (t *assistantTurn) typedCode(code string) bool {
	want, ok := auth.NormalizeUserCode(code)
	return ok && t.typedWord(func(r rune) bool { return r == '-' }, func(word string) bool {
		got, ok := auth.NormalizeUserCode(word)
		return ok && got == want
	})
}

// typedSetting says whether the person typed the whole name set.KEY (R9).
func (t *assistantTurn) typedSetting(ref string) bool {
	if _, _, ok := secretRef(ref); !ok {
		return false
	}
	return t.typedWord(func(r rune) bool { return r == '-' || r == '_' || r == '.' }, func(word string) bool {
		return strings.TrimRight(word, ".") == ref // it may end a sentence
	})
}

// typedWord looks for a word among what the person typed. A word is of ASCII
// letters, digits and the characters that more allows.
func (t *assistantTurn) typedWord(more func(rune) bool, found func(string) bool) bool {
	for _, text := range t.typed {
		words := strings.FieldsFunc(text, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || more(r))
		})
		if slices.ContainsFunc(words, found) {
			return true
		}
	}
	return false
}
