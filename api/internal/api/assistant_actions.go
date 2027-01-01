package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// A change the assistant prepared is a plan of the API that only its action can
// carry out, on the person's press of Confirm (api-v1 v1.124,
// docs/spec-deploy-agent.md, step 2). The tools that prepare one are in
// assistant_prepare.go.

const (
	// assistantConfirmWait is how long Confirm waits for the change to end. It
	// goes on after that, and the chat's read says how it ended.
	assistantConfirmWait = 50 * time.Second
	// assistantActionLost is when a running action without a deploy counts as
	// lost: the server stopped while it ran. A restart takes a minute at most.
	assistantActionLost = 10 * time.Minute

	msgAssistantActionsOff = "the assistant may not prepare changes on this server"
	msgActionEnded         = "this card has ended; ask the assistant again"
	msgActionDecided       = "this card was already decided"
)

// Outcomes of an action, the words the card knows. Free text is in detail.
const (
	outcomeSucceeded   = "succeeded"
	outcomeRefused     = "refused"     // by Deploybot or the host, with why in detail
	outcomeNotAllowed  = "not_allowed" // the person's role
	outcomeChanged     = "changed"     // the entry is not as it was planned for
	outcomeBusy        = "busy"        // another deploy runs
	outcomeUnavailable = "unavailable" // the host is offline
	outcomeUnknown     = "unknown"     // no answer: it may have happened
	outcomeError       = "error"
)

// planSink takes the plan made while it is in the context. Its presence is what
// lets the assistant plan on a protected project (guard).
type planSink struct {
	table, plan string
	hash        []byte
	expires     time.Time
}

type planSinkKey struct{}

func planning(ctx context.Context) bool { return ctx.Value(planSinkKey{}) != nil }

// planAnswer is the 202 body of a plan. The assistant's holds no
// confirmation_id: the plain token ends here, and its action keeps the hash.
func planAnswer(ctx context.Context, table string, hash []byte, plain, plan string, expires time.Time) []byte {
	payload := map[string]any{"plan": plan, "expires_at": expires.Format(time.RFC3339)}
	if !audit.ByAssistant(ctx) {
		payload["confirmation_id"] = plain
	} else if sink, ok := ctx.Value(planSinkKey{}).(*planSink); ok {
		*sink = planSink{table: table, plan: plan, hash: hash, expires: expires}
	}
	return envelopeRaw("ok", "ok", payload)
}

// actionRun is the action that is being carried out.
type actionRun struct {
	s      *Server
	id     uuid.UUID
	deploy *uuid.UUID
}

type actionRunKey struct{}

func runningAction(ctx context.Context) *actionRun {
	run, _ := ctx.Value(actionRunKey{}).(*actionRun)
	return run
}

// planHidden answers not_found for a plan of the assistant unless its own
// action is carrying it out, and for any other plan while an action is.
func planHidden(w http.ResponseWriter, r *http.Request, via string) bool {
	if (via == audit.ViaAssistant) == (runningAction(r.Context()) != nil) {
		return false
	}
	writeCode(w, "not_found", "not found")
	return true
}

// deployStarted tells the action being carried out which deploy it is, before
// anything goes to the host.
func deployStarted(ctx context.Context, id uuid.UUID) {
	run := runningAction(ctx)
	if run == nil {
		return
	}
	run.deploy = &id
	if err := run.s.Store.SetAssistantActionDeploy(ctx, run.id, id); err != nil && !errors.Is(err, store.ErrNotFound) {
		run.s.logger().Error("could not keep which deploy an assistant's change started")
	}
}

// assistantActions is the setting "The assistant may prepare changes" as it is
// now: off, owner or on. The host's value wins; one saved in the console is
// read each time, so turning it off needs no restart.
func (s *Server) assistantActions(ctx context.Context) string {
	g, _ := config.FindSavedGroup(config.SavedAssistantActions)
	if s.Assistant.actions != "" {
		return s.Assistant.actions
	}
	if s.Secrets == nil {
		return config.AssistantActionsOff
	}
	sealed, err := s.Store.ServerSettings(ctx)
	if err != nil {
		return config.AssistantActionsOff
	}
	values, reason, _ := openSaved(ctx, sealed, s.Secrets, g)
	if reason != "" || g.Check(values) != nil {
		return config.AssistantActionsOff
	}
	return values[config.AssistantActionsName]
}

// mayPrepare says whether the assistant may prepare changes for this person,
// and whether they may confirm one (D12). A failed read is no.
func (s *Server) mayPrepare(ctx context.Context, p principal) bool {
	if !s.assistantFor(ctx, p) {
		return false
	}
	switch s.assistantActions(ctx) {
	case config.AssistantActionsOn:
		return true
	case config.AssistantActionsOwner:
		is, err := s.serverOwner().Is(ctx, p.User.ID.String())
		return err == nil && is
	}
	return false
}

// assistantField is one changed field on a card. From is left out when the
// value before is not known.
type assistantField struct {
	Field string `json:"field"`
	From  string `json:"from,omitempty"`
	To    string `json:"to"`
}

// assistantActionView is an action as the page's card shows it.
type assistantActionView struct {
	ID   uuid.UUID `json:"id"`
	Kind string    `json:"kind"`
	// ProjectID is null and Project empty where there is no project: a request
	// of an organization, or for a project that is still to be made.
	ProjectID *uuid.UUID      `json:"project_id"`
	Project   string          `json:"project"`
	Org       string          `json:"org"`
	HostID    *uuid.UUID      `json:"host_id"`
	Host      string          `json:"host"`
	Entry     string          `json:"entry"`
	Changes   json.RawMessage `json:"changes"`
	Plan      string          `json:"plan"`
	Level     string          `json:"level"`
	// Review is the path of the page where the person answers a request that is
	// open, or null. It names the request by its handle, which works for them only.
	Review *string `json:"review"`
	// Passkey is set when Confirm will ask for it: the project is protected.
	Passkey   bool       `json:"passkey"`
	State     string     `json:"state"`
	Outcome   string     `json:"outcome"`
	Detail    string     `json:"detail"`
	StartedAt *time.Time `json:"started_at"`
	ExpiresAt time.Time  `json:"expires_at"`
}

// actionExpired is the state of a waiting or open action past its time.
const actionExpired = "expired"

// actionState is a's state as people see it.
func (s *Server) actionState(a store.AssistantAction) string {
	if a.State != store.ActionWaiting && a.State != store.ActionOpen {
		return a.State
	}
	if !a.ExpiresAt.After(s.now()) {
		return actionExpired
	}
	if a.PlanTable == store.PlanStep {
		return store.ActionWaiting // for the press of Confirm, as a plan
	}
	return a.State
}

func (s *Server) actionView(ctx context.Context, a store.AssistantAction) assistantActionView {
	v := assistantActionView{ID: a.ID, Kind: a.Kind, ProjectID: actionProject(a), Project: a.ProjectName, Org: a.OrgName, HostID: a.HostID, Host: a.HostName,
		Entry: a.Entry, Changes: a.Changes, Plan: a.Plan, Level: a.Level, State: s.actionState(a), Outcome: a.Outcome, Detail: a.Detail,
		ExpiresAt: a.ExpiresAt.UTC()}
	if a.DecidedAt != nil && (a.State == store.ActionRunning || a.State == store.ActionDone || a.State == store.ActionFailed) {
		at := a.DecidedAt.UTC()
		v.StartedAt = &at
	}
	if kind, ok := assistantRequestKinds[a.Kind]; ok && v.State == store.ActionOpen {
		page := kind.page + requestHandle(a.PlanHash)
		v.Review = &page
	}
	if v.State == store.ActionWaiting && !unprotectedKinds[a.Kind] {
		project, err := s.Store.GetProject(ctx, a.ProjectID)
		v.Passkey = err == nil && project.Protected
	}
	return v
}

// actionProject is a's project, or nil when it has none.
func actionProject(a store.AssistantAction) *uuid.UUID {
	if a.ProjectID == uuid.Nil {
		return nil
	}
	return idPtr(a.ProjectID)
}

// settledAction is a as it stands now. A running one ends when its deploy has,
// also one whose answer came late or after a restart of the server. The state
// of a request is that of the request.
func (s *Server) settledAction(ctx context.Context, a store.AssistantAction) store.AssistantAction {
	if a.State == store.ActionOpen && a.PlanTable == store.PlanRequest {
		return s.settledRequest(ctx, a)
	}
	if a.State != store.ActionRunning {
		return a
	}
	end, ended := s.deployEnd(ctx, a)
	if !ended && a.DeployID == nil && a.DecidedAt != nil && s.now().Sub(*a.DecidedAt) > assistantActionLost {
		end, ended = store.AssistantActionEnd{State: store.ActionFailed, Outcome: outcomeUnknown}, true
	}
	if !ended {
		return a
	}
	s.endAction(a.ID, end)
	a.State, a.Outcome, a.Detail = end.State, end.Outcome, end.Detail
	return a
}

func (s *Server) endAction(id uuid.UUID, end store.AssistantActionEnd) {
	err := s.settle(func(ctx context.Context) error {
		err := s.Store.EndAssistantAction(ctx, id, end)
		if errors.Is(err, store.ErrNotFound) {
			return nil // decided by another call, or deleted with its chat
		}
		return err
	})
	if err != nil {
		s.logger().Error("could not keep how an assistant's change ended")
	}
}

// deployEnd is how the action's deploy ended, or false while it runs or when
// there is none.
func (s *Server) deployEnd(ctx context.Context, a store.AssistantAction) (store.AssistantActionEnd, bool) {
	if a.DeployID == nil || a.HostID == nil {
		return store.AssistantActionEnd{}, false
	}
	plan, err := s.Store.GetConfirmation(ctx, a.PlanHash)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.AssistantActionEnd{State: store.ActionFailed, Outcome: outcomeUnknown}, true
		}
		return store.AssistantActionEnd{}, false
	}
	row, err := s.Store.GetImageDeploy(ctx, plan.EntryID, *a.HostID, *a.DeployID)
	if err != nil {
		// Released before it reached the host, or gone with its entry.
		return store.AssistantActionEnd{State: store.ActionFailed, Outcome: outcomeUnknown}, errors.Is(err, store.ErrNotFound)
	}
	if row.InFlight {
		return store.AssistantActionEnd{}, false
	}
	end := store.AssistantActionEnd{State: store.ActionFailed, Outcome: "failed"}
	switch row.Outcome {
	case outcomeSucceeded, "unchanged":
		return store.AssistantActionEnd{State: store.ActionDone, Outcome: row.Outcome}, true
	case "rolled_back", "rollback_failed", "image_unavailable", outcomeRefused:
		end.Outcome = row.Outcome
	case "timeout":
		end.Outcome = outcomeUnknown
	}
	// The host wrote the reason. Without the entry's secrets it is not shown.
	if forms, err := s.entrySecretForms(ctx, a.ProjectID, a.Entry); err == nil {
		if reason := redactDeployRead(row, forms).Reason; reason != nil {
			end.Detail = foreignText(*reason)
		}
	}
	return end, true
}

// onHostKinds are the changes that run on a host, where another deploy may be in
// the way.
var onHostKinds = map[string]bool{changeDeploy: true, changeRollback: true, changeRestart: true, changeStop: true, changeRun: true, changeRemove: true}

// answerEnd is how a change ended by the answer of the API's confirm step.
func answerEnd(kind, code, msg string) store.AssistantActionEnd {
	end := store.AssistantActionEnd{State: store.ActionFailed, Outcome: outcomeError}
	switch code {
	case "ok":
		return store.AssistantActionEnd{State: store.ActionDone, Outcome: outcomeSucceeded}
	case "not_found":
		end.Outcome = outcomeChanged
	case "conflict":
		end.Outcome = outcomeChanged
		switch {
		case msg == msgPlanChanged || msg == "conflict" || kind == changeVersion:
		case onHostKinds[kind] || kind == changeBackup:
			end.Outcome, end.Detail = outcomeBusy, foreignText(msg)
		default: // what is in the way, such as a hostname that another entry took
			end.Detail = foreignText(msg)
		}
	case "forbidden":
		if end.Outcome = outcomeNotAllowed; msg != "forbidden" {
			end.Outcome, end.Detail = outcomeRefused, foreignText(msg)
		}
	case "bad_request", "unsupported_agent":
		end.Outcome, end.Detail = outcomeRefused, foreignText(msg)
	case "unavailable":
		end.Outcome, end.Detail = outcomeUnavailable, foreignText(msg)
	case "timeout":
		end.Outcome = outcomeUnknown
	}
	return end
}

// carryOut runs the plan of a claimed action as the person's own session and
// ends the action. It answers false when nothing ran because the passkey check
// is too old: the action waits again.
func (s *Server) carryOut(ctx context.Context, p principal, a store.AssistantAction) (ran bool) {
	defer func() {
		if recover() != nil {
			s.logger().Error("panic while an assistant's change was carried out")
			s.endAction(a.ID, store.AssistantActionEnd{State: store.ActionFailed, Outcome: outcomeError})
			ran = true
		}
	}()
	run := &actionRun{s: s, id: a.ID}
	ctx = context.WithValue(context.WithoutCancel(ctx), actionRunKey{}, run)
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "/", http.NoBody)
	if err != nil {
		panic(err)
	}
	if a.PlanTable == store.PlanStep {
		s.endAction(a.ID, s.runStep(r, p, a))
		return true
	}
	w := &memoryResponse{header: http.Header{}}
	s.confirmPlan(w, r, p, a.PlanHash, a.IdempotencyKey)
	env, ok := w.envelope()
	if !ok {
		env.Code = "error"
	}
	if env.Code == "step_up_required" {
		s.endAction(a.ID, store.AssistantActionEnd{State: store.ActionWaiting})
		return false
	}
	a.DeployID = run.deploy
	if run.deploy != nil {
		if end, ended := s.deployEnd(ctx, a); ended && !(end.Outcome == outcomeUnknown && env.Code != "ok") {
			s.endAction(a.ID, end)
			return true
		} else if !ended {
			return true // the host may still finish; settledAction ends it then
		}
	}
	s.endAction(a.ID, answerEnd(a.Kind, env.Code, env.Msg))
	return true
}

// actionOf is the caller's own action for confirm and cancel, in a request
// marked as the assistant's work. It writes the refusal itself.
func (s *Server) actionOf(w http.ResponseWriter, r *http.Request) (principal, store.AssistantAction, *http.Request, bool) {
	p, ok := s.require(w, r)
	if !ok {
		return p, store.AssistantAction{}, r, false
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return p, store.AssistantAction{}, r, false
	}
	if !requireConsole(w, p) {
		return p, store.AssistantAction{}, r, false
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return p, store.AssistantAction{}, r, false
	}
	a, err := s.Store.GetAssistantAction(r.Context(), p.User.ID, id)
	if err != nil {
		s.fail(w, err)
		return p, store.AssistantAction{}, r, false
	}
	return p, a, r.WithContext(audit.WithAssistant(r.Context(), a.ChatID.String(), a.ID.String())), true
}

// actionNotWaiting answers conflict with the action as it stands now.
func (s *Server) actionNotWaiting(w http.ResponseWriter, r *http.Request, a store.AssistantAction) {
	if now, err := s.Store.GetAssistantAction(r.Context(), a.UserID, a.ID); err == nil {
		a = now
	}
	a = s.settledAction(r.Context(), a)
	msg := msgActionDecided
	switch s.actionState(a) {
	case actionExpired, store.ActionWithdrawn:
		msg = msgActionEnded
	case store.ActionOpen:
		msg = msgActionOnPage
	}
	write(w, statusFor("conflict"), "conflict", msg, s.actionView(r.Context(), a))
}

// handleAssistantActionConfirm is POST /v1/assistant/actions/{id}/confirm: the
// person's press on a card. It answers the action once the change has ended, or
// as running after assistantConfirmWait.
func (s *Server) handleAssistantActionConfirm(w http.ResponseWriter, r *http.Request) {
	p, a, r, ok := s.actionOf(w, r)
	if !ok {
		return
	}
	if !s.mayPrepare(r.Context(), p) {
		writeCode(w, "forbidden", msgAssistantActionsOff)
		return
	}
	if s.actionState(a) != store.ActionWaiting {
		s.actionNotWaiting(w, r, a)
		return
	}
	// Before the claim, so a card that needs the passkey first keeps waiting.
	if !unprotectedKinds[a.Kind] && !s.projectChangeAllowed(w, r, p, audit.ActionAssistantActionConfirm, a.ProjectID) {
		return
	}
	a, err := s.Store.ClaimAssistantAction(r.Context(), p.User.ID, a.ID, s.now().UTC())
	if errors.Is(err, store.ErrConflict) {
		s.actionNotWaiting(w, r, a)
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	// The API writes no row for running, stopping or restarting an image entry.
	s.auditOK(r.Context(), p, store.AuditRow{OrgID: a.OrgID, ProjectID: actionProject(a), HostID: a.HostID, Action: audit.ActionAssistantActionConfirm,
		Detail: map[string]any{"entry": a.Entry, "kind": a.Kind}})
	ran := make(chan bool, 1)
	go func() { ran <- s.carryOut(r.Context(), p, a) }()
	wait := time.NewTimer(assistantConfirmWait)
	defer wait.Stop()
	select {
	case ok := <-ran:
		if !ok {
			writeCode(w, "step_up_required", errProtectedStepUp)
			return
		}
		if now, err := s.Store.GetAssistantAction(r.Context(), p.User.ID, a.ID); err == nil {
			a = now
		}
	case <-wait.C:
	case <-r.Context().Done(): // the page is gone; the change goes on
		return
	}
	writeOK(w, http.StatusOK, s.actionView(r.Context(), a))
}

// handleAssistantActionCancel is POST /v1/assistant/actions/{id}/cancel. It
// works with the assistant off too, as reading and deleting a chat do. Of a
// request it takes the request back; an approval that is running wins.
func (s *Server) handleAssistantActionCancel(w http.ResponseWriter, r *http.Request) {
	p, a, r, ok := s.actionOf(w, r)
	if !ok {
		return
	}
	var err error
	if a.PlanTable == store.PlanRequest {
		if a = s.settledAction(r.Context(), a); a.State != store.ActionOpen {
			s.actionNotWaiting(w, r, a)
			return
		}
		err = s.closeAction(r.Context(), p, a, store.ActionCancelled)
		if requestRunning(err) {
			write(w, statusFor("conflict"), "conflict", err.Error(), s.actionView(r.Context(), a))
			return
		}
	} else {
		err = s.Store.CancelAssistantAction(r.Context(), p.User.ID, a.ID, s.now().UTC())
	}
	if errors.Is(err, store.ErrConflict) || a.PlanTable == store.PlanRequest && (errors.Is(err, store.ErrRequestUsed) || errors.Is(err, store.ErrNotFound)) {
		s.actionNotWaiting(w, r, a)
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{OrgID: a.OrgID, ProjectID: actionProject(a), HostID: a.HostID, Action: audit.ActionAssistantActionCancel,
		Detail: map[string]any{"entry": a.Entry, "kind": a.Kind}})
	w.WriteHeader(http.StatusNoContent)
}

// chatActions is every action of a chat as it stands now, by id.
func (s *Server) chatActions(ctx context.Context, userID, chatID uuid.UUID) (map[uuid.UUID]store.AssistantAction, error) {
	list, err := s.Store.ListAssistantActions(ctx, userID, chatID)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]store.AssistantAction, len(list))
	for _, a := range list {
		out[a.ID] = s.settledAction(ctx, a)
	}
	return out, nil
}

// withActions is a message's stored parts with each action's card as it stands
// now. What is stored of a card is its id (assistantTurn.card).
func (s *Server) withActions(ctx context.Context, parts json.RawMessage, actions map[uuid.UUID]store.AssistantAction) json.RawMessage {
	var list []uiPart
	if len(actions) == 0 || json.Unmarshal(parts, &list) != nil {
		return parts
	}
	for i, part := range list {
		if tool, ok := strings.CutPrefix(part.Type, "tool-"); !ok || !isPrepareTool(tool) {
			continue
		}
		card, _ := part.Output.(map[string]any)
		text, _ := card["id"].(string)
		id, _ := uuid.Parse(text)
		if a, ok := actions[id]; ok {
			list[i].Output = s.actionView(ctx, a)
		}
	}
	out, err := json.Marshal(list)
	if err != nil {
		return parts
	}
	return out
}

// limitAssistantActions is errAssistantChanges once the person has had the
// day's prepared changes. The table counts them, so a restart does not.
func (s *Server) limitAssistantActions(ctx context.Context, userID uuid.UUID) error {
	n, err := s.Store.CountAssistantActions(ctx, userID, s.now().Add(-24*time.Hour))
	if err != nil {
		return errAssistantRead
	}
	if n >= limits.Count(s.limitValues(), limits.AssistantPersonChanges) {
		return errAssistantChanges
	}
	return nil
}
