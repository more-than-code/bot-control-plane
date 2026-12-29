package api

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/passkey"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/ratelimit"
)

// Passkeys and the passkey check (api-v1 v1.81, spec docs/spec-secret-reveal.md,
// fallback mode: Google does not report auth_time for our client, so the
// first passkey needs only a console session and removal without a check
// waits 24 hours). Every route here is console session only.

var (
	// passkeyBeginRule limits register and check begins per user (item 9).
	passkeyBeginRule = ratelimit.Rule{Kind: "passkey-begin", Window: time.Minute, Limit: 10}
	// revealAgainRule limits reveal-again per user (D8).
	revealAgainRule = ratelimit.Rule{Kind: "secret-reveal", Window: 10 * time.Minute, Limit: 30}
)

const (
	passkeyEventWindow  = 30 * 24 * time.Hour
	passkeyEventMax     = 20
	passkeyNoticeWindow = 7 * 24 * time.Hour
	passkeyNameMax      = 40
	errPasskeysOrigin   = "passkeys need BOT_API_CONSOLE_ORIGIN"
)

// passkeyState is the passkey service, made on first use from ConsoleOrigin.
type passkeyState struct {
	once sync.Once
	svc  *passkey.Service
}

// passkeys is the passkey service, or nil when BOT_API_CONSOLE_ORIGIN is
// unset or not an origin: then the whole feature answers unavailable.
func (s *Server) passkeys() *passkey.Service {
	s.passkeyState.once.Do(func() {
		if s.ConsoleOrigin == "" {
			return
		}
		svc, err := passkey.New(s.ConsoleOrigin, s.now)
		if err != nil {
			s.logger().Error("passkeys are off: BOT_API_CONSOLE_ORIGIN is not an origin")
			return
		}
		s.passkeyState.svc = svc
	})
	return s.passkeyState.svc
}

// limitAllow takes one unit of rule for key from the lazily made limiter.
func (s *Server) limitAllow(ctx context.Context, l *lazyLimiter, rule ratelimit.Rule, key string) (bool, time.Duration) {
	l.once.Do(func() {
		lim, err := ratelimit.New(ratelimit.NewMemStore(0), s.now)
		if err != nil {
			panic(err) // only for a nil store
		}
		l.l = lim
	})
	ok, wait, err := l.l.Allow(ctx, rule, key)
	if err != nil {
		return false, time.Second
	}
	return ok, wait
}

// takeReveals takes n units of the reveal limit for userID, all or none: a
// reveal-again takes one, a copy one per key (api-v1 v1.90 rule 6).
func (s *Server) takeReveals(ctx context.Context, userID uuid.UUID, n int) (bool, time.Duration) {
	s.revealMu.Lock()
	defer s.revealMu.Unlock()
	limiter, key := s.revealLimits.limiter(s.now), userID.String()
	// Full for this rule means fewer than n units left in revealAgainRule.
	room := revealAgainRule
	room.Limit -= n - 1
	full, wait, err := limiter.Blocked(ctx, room, key)
	if err != nil {
		return false, time.Second
	}
	if full {
		return false, wait
	}
	for range n {
		if ok, wait, err := limiter.Allow(ctx, revealAgainRule, key); err != nil || !ok {
			return false, max(wait, time.Second)
		}
	}
	return true, 0
}

func writeRetryLimited(w http.ResponseWriter, wait time.Duration) {
	setRetryAfter(w, wait)
	writeCode(w, "rate_limited", "rate limited")
}

func setRetryAfter(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
}

// passkeyCaller is the common start of every passkey route: a console
// session and the passkey service. It writes the refusal itself. Each
// handler then calls authz.Authorize with CapSession, as every route does.
func (s *Server) passkeyCaller(w http.ResponseWriter, r *http.Request) (principal, *passkey.Service, bool) {
	p, ok := s.require(w, r)
	if !ok || !requireConsole(w, p) {
		return principal{}, nil, false
	}
	svc := s.passkeys()
	if svc == nil {
		writeCode(w, "unavailable", errPasskeysOrigin)
		return principal{}, nil, false
	}
	return p, svc, true
}

// userPasskeys carries out the user's due removal, if any, then lists their
// passkeys, so a removal is never late by more than one read.
func (s *Server) userPasskeys(ctx context.Context, userID uuid.UUID) ([]store.Passkey, error) {
	if _, err := s.applyPasskeyRemovals(ctx, &userID); err != nil {
		return nil, err
	}
	return s.Store.ListPasskeys(ctx, userID)
}

// applyPasskeyRemovals carries out due removals (one user's or all) and
// audits each removed passkey with detail held.
func (s *Server) applyPasskeyRemovals(ctx context.Context, userID *uuid.UUID) (int, error) {
	applied, err := s.Store.ApplyPasskeyRemovals(ctx, s.now(), userID)
	for _, a := range applied {
		if svc := s.passkeys(); svc != nil {
			svc.ForgetUser(a.UserID)
		}
		for _, pk := range a.Passkeys {
			s.Audit.Record(context.WithoutCancel(ctx), store.AuditRow{
				ActorUserID: idPtr(a.UserID),
				Via:         audit.ViaSystem,
				Action:      audit.ActionPasskeyRemove,
				Decision:    audit.DecisionAllowed,
				Detail:      map[string]any{"passkey": pk.ID.String(), "name": pk.Name, "held": true},
			})
		}
	}
	return len(applied), err
}

// SweepPasskeys is the minute sweep: due removals and expired ceremonies.
func (s *Server) SweepPasskeys(ctx context.Context) {
	if svc := s.passkeys(); svc != nil {
		svc.Sweep()
	}
	if _, err := s.applyPasskeyRemovals(ctx, nil); err != nil {
		s.logger().Error("passkey removal sweep failed")
	}
}

func passkeyUser(u store.User, keys []store.Passkey) passkey.User {
	return passkey.User{ID: u.ID, Email: u.Email, Name: u.Name, Passkeys: keys}
}

type passkeyView struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

type passkeyEvent struct {
	At     time.Time `json:"at"`
	Action string    `json:"action"`
	Name   string    `json:"name"`
	OK     bool      `json:"ok"`
}

type passkeyDetail struct {
	Name string `json:"name"`
	OK   *bool  `json:"ok"`
	Held bool   `json:"held"`
}

// passkeyEvents is the user's own add, remove, removal and failed check
// rows of the last 30 days, newest first, at most 20.
func (s *Server) passkeyEvents(ctx context.Context, userID uuid.UUID) ([]passkeyEvent, error) {
	rows, err := s.Store.ListPasskeyAudit(ctx, userID, s.now().Add(-passkeyEventWindow), 200)
	if err != nil {
		return nil, err
	}
	out := []passkeyEvent{}
	for _, row := range rows {
		var d passkeyDetail
		_ = json.Unmarshal(row.Detail, &d)
		ok := d.OK == nil || *d.OK
		if row.Action == audit.ActionPasskeyCheck && ok {
			continue
		}
		out = append(out, passkeyEvent{At: row.At.UTC(), Action: row.Action, Name: d.Name, OK: ok})
		if len(out) == passkeyEventMax {
			break
		}
	}
	return out, nil
}

// canAdd is what adding a passkey needs: nothing for the first one, else the
// prompt for that step (api-v1 v1.103; a current check no longer counts).
func canAdd(keys []store.Passkey) string {
	if len(keys) == 0 {
		return "now"
	}
	return "check"
}

// handlePasskeyList is GET /v1/me/passkeys (item 1).
func (s *Server) handlePasskeyList(w http.ResponseWriter, r *http.Request) {
	p, svc, ok := s.passkeyCaller(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	keys, err := s.userPasskeys(r.Context(), p.User.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	events, err := s.passkeyEvents(r.Context(), p.User.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	views := make([]passkeyView, 0, len(keys))
	for _, k := range keys {
		views = append(views, passkeyView{ID: k.ID, Name: k.Name, CreatedAt: k.CreatedAt.UTC(), LastUsedAt: k.LastUsedAt})
	}
	until := svc.CheckedUntil(p.Session.ID, p.User.ID)
	var checked any
	if !until.IsZero() {
		checked = until
	}
	var removal any
	if rm, err := s.Store.GetPasskeyRemoval(r.Context(), p.User.ID); err == nil {
		removal = map[string]any{"requested_at": rm.RequestedAt.UTC(), "effective_at": rm.EffectiveAt.UTC()}
	} else if !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	writeOK(w, http.StatusOK, map[string]any{
		"passkeys":      views,
		"events":        events,
		"checked_until": checked,
		"can_add":       canAdd(keys),
		"removal":       removal,
	})
}

// passkeyName is the trimmed name, 1 to 40 characters with no control
// character; empty becomes "Passkey".
func passkeyName(v string) (string, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "Passkey", true
	}
	if !utf8.ValidString(v) || utf8.RuneCountInString(v) > passkeyNameMax {
		return "", false
	}
	for _, c := range v {
		if unicode.IsControl(c) {
			return "", false
		}
	}
	return v, true
}

func (s *Server) passkeyBeginAllowed(w http.ResponseWriter, r *http.Request, p principal) bool {
	if ok, wait := s.limitAllow(r.Context(), &s.passkeyLimits, passkeyBeginRule, p.User.ID.String()); !ok {
		writeRetryLimited(w, wait)
		return false
	}
	return true
}

// handlePasskeyRegisterBegin is POST /v1/me/passkeys/register/begin (item 2).
func (s *Server) handlePasskeyRegisterBegin(w http.ResponseWriter, r *http.Request) {
	p, svc, ok := s.passkeyCaller(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	var body struct {
		Name string `json:"name"`
		// Credential answers the add_passkey prompt: for a further passkey.
		Credential json.RawMessage `json:"credential"`
	}
	if r.ContentLength != 0 && !decodeJSON(w, r, &body) {
		return
	}
	name, ok := passkeyName(body.Name)
	if !ok {
		writeCode(w, "bad_request", "name must be 1 to 40 characters")
		return
	}
	if !s.passkeyBeginAllowed(w, r, p) {
		return
	}
	keys, err := s.userPasskeys(r.Context(), p.User.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if len(keys) >= store.MaxPasskeys {
		writeCode(w, "conflict", "you have 10 passkeys; remove one first")
		return
	}
	proved := false
	if canAdd(keys) != "now" {
		if !s.finishPrompt(w, r, p, purposePasskeyAdd, body.Credential, msgAddStepUp) {
			return
		}
		proved = true
	}
	opts, err := svc.BeginRegistration(p.Session.ID, passkeyUser(p.User, keys), name, proved)
	if err != nil {
		s.passkeyBeginErr(w, err)
		return
	}
	writeOK(w, http.StatusOK, map[string]any{"options": opts})
}

func (s *Server) passkeyBeginErr(w http.ResponseWriter, err error) {
	if errors.Is(err, passkey.ErrBusy) {
		writeRetryLimited(w, time.Minute)
		return
	}
	s.logger().Error("passkey begin failed")
	writeCode(w, "error", "internal error")
}

// credentialBody reads {"credential": <the browser's answer>}.
func credentialBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	var body struct {
		Credential json.RawMessage `json:"credential"`
	}
	if !decodeJSON(w, r, &body) {
		return nil, false
	}
	if len(body.Credential) == 0 || body.Credential[0] != '{' {
		writeCode(w, "bad_request", "credential is required")
		return nil, false
	}
	return body.Credential, true
}

func failReason(err error) string {
	var f *passkey.Failed
	if errors.As(err, &f) {
		return f.Reason
	}
	return passkey.ReasonInvalid
}

// handlePasskeyRegisterFinish is POST /v1/me/passkeys/register/finish (item 3).
// The add rule is checked again: a passkey added meanwhile from another
// session makes this one need the prompt too.
func (s *Server) handlePasskeyRegisterFinish(w http.ResponseWriter, r *http.Request) {
	p, svc, ok := s.passkeyCaller(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	raw, ok := credentialBody(w, r)
	if !ok {
		return
	}
	keys, err := s.userPasskeys(r.Context(), p.User.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	pk, err := svc.FinishRegistration(p.Session.ID, passkeyUser(p.User, keys), raw)
	if errors.Is(err, passkey.ErrNotProved) {
		writeCode(w, "step_up_required", msgAddStepUp)
		return
	}
	if err != nil {
		writeCode(w, "forbidden", "the passkey could not be added")
		return
	}
	saved, err := s.Store.CreatePasskey(r.Context(), pk)
	if errors.Is(err, store.ErrConflict) {
		writeCode(w, "conflict", "this passkey is already added, or you have 10")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	// D9: a finished registration counts as a check for this session.
	svc.MarkChecked(p.Session.ID, p.User.ID, saved.ID)
	s.auditOK(context.WithoutCancel(r.Context()), p, store.AuditRow{
		Action: audit.ActionPasskeyAdd,
		Detail: map[string]any{"passkey": saved.ID.String(), "name": saved.Name},
	})
	s.passkeyAdded(context.WithoutCancel(r.Context()), p, len(keys) == 0)
	writeOK(w, http.StatusCreated, map[string]any{"id": saved.ID, "name": saved.Name, "created_at": saved.CreatedAt.UTC()})
}

// msgAddStepUp refuses a further passkey without its prompt.
const msgAddStepUp = "confirm with a passkey you already have to add another"

// handlePasskeyDelete is DELETE /v1/me/passkeys/{id} (item 4): the prompt for
// removing this passkey is needed (api-v1 v1.103; fallback mode: without a
// passkey, use the held removal).
func (s *Server) handlePasskeyDelete(w http.ResponseWriter, r *http.Request) {
	p, _, ok := s.passkeyCaller(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	var body struct {
		Credential json.RawMessage `json:"credential"`
	}
	if !decodeOptionalJSON(w, r, &body) {
		return
	}
	if _, err := s.applyPasskeyRemovals(r.Context(), &p.User.ID); err != nil {
		s.fail(w, err)
		return
	}
	if !s.finishPrompt(w, r, p, purposePasskeyDrop+id.String(), body.Credential, "confirm with your passkey to remove one") {
		return
	}
	pk, err := s.Store.DeletePasskey(r.Context(), p.User.ID, id)
	if err != nil {
		s.writeErr(w, err, true)
		return
	}
	ctx := context.WithoutCancel(r.Context())
	s.auditOK(ctx, p, store.AuditRow{
		Action: audit.ActionPasskeyRemove,
		Detail: map[string]any{"passkey": pk.ID.String(), "name": pk.Name},
	})
	s.mailAccount(ctx, p.User, account.ProtectionMail{Kind: account.MailPasskeyRemoved})
	// A pending removal of all passkeys ends with the last one, so it never
	// removes a passkey added after it (review of PR 167, low 1).
	if left, err := s.Store.ListPasskeys(ctx, p.User.ID); err == nil && len(left) == 0 {
		if err := s.Store.CancelPasskeyRemoval(ctx, p.User.ID); err == nil {
			s.auditOK(ctx, p, store.AuditRow{Action: audit.ActionPasskeyRemovalCancelled, Detail: map[string]any{"reason": "no_passkeys"}})
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// handlePasskeyRemovalRequest is POST /v1/me/passkeys/removal (item 4,
// fallback mode): every passkey of the caller goes after 24 hours, or after 7
// days for someone who can change a protected project (api-v1 v1.103). A
// second call does not move the time.
func (s *Server) handlePasskeyRemovalRequest(w http.ResponseWriter, r *http.Request) {
	p, _, ok := s.passkeyCaller(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	keys, err := s.userPasskeys(r.Context(), p.User.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if len(keys) == 0 {
		writeCode(w, "conflict", "you have no passkeys")
		return
	}
	now := s.now()
	rm, created, err := s.Store.RequestPasskeyRemoval(r.Context(), p.User.ID, now)
	if err != nil {
		s.fail(w, err)
		return
	}
	if created {
		s.auditOK(context.WithoutCancel(r.Context()), p, store.AuditRow{
			Action: audit.ActionPasskeyRemovalRequested,
			Detail: map[string]any{"effective_at": rm.EffectiveAt.UTC().Format(time.RFC3339)},
		})
		s.passkeyRemovalAsked(context.WithoutCancel(r.Context()), p, rm.EffectiveAt)
	}
	writeOK(w, http.StatusAccepted, map[string]any{"requested_at": rm.RequestedAt.UTC(), "effective_at": rm.EffectiveAt.UTC()})
}

// handlePasskeyRemovalCancel is DELETE /v1/me/passkeys/removal: any
// console session of the person, no check (cancelling only keeps the guard).
func (s *Server) handlePasskeyRemovalCancel(w http.ResponseWriter, r *http.Request) {
	p, _, ok := s.passkeyCaller(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	if _, err := s.applyPasskeyRemovals(r.Context(), &p.User.ID); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.Store.CancelPasskeyRemoval(r.Context(), p.User.ID); err != nil {
		s.writeErr(w, err, true)
		return
	}
	s.auditOK(context.WithoutCancel(r.Context()), p, store.AuditRow{Action: audit.ActionPasskeyRemovalCancelled})
	w.WriteHeader(http.StatusNoContent)
}

// handlePasskeyCheckBegin is POST /v1/me/passkey-check/begin (item 5).
func (s *Server) handlePasskeyCheckBegin(w http.ResponseWriter, r *http.Request) {
	p, svc, ok := s.passkeyCaller(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	if !s.passkeyBeginAllowed(w, r, p) {
		return
	}
	keys, err := s.userPasskeys(r.Context(), p.User.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if len(keys) == 0 {
		writeCode(w, "conflict", msgPasskeyFirst)
		return
	}
	opts, err := svc.BeginCheck(p.Session.ID, passkeyUser(p.User, keys))
	if err != nil {
		s.passkeyBeginErr(w, err)
		return
	}
	writeOK(w, http.StatusOK, map[string]any{"options": opts})
}

// handlePasskeyCheckFinish is POST /v1/me/passkey-check/finish (item 6).
func (s *Server) handlePasskeyCheckFinish(w http.ResponseWriter, r *http.Request) {
	p, svc, ok := s.passkeyCaller(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	raw, ok := credentialBody(w, r)
	if !ok {
		return
	}
	keys, err := s.userPasskeys(r.Context(), p.User.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	used, until, err := svc.FinishCheck(p.Session.ID, passkeyUser(p.User, keys), raw)
	if err != nil {
		s.refusePasskeyCheck(w, r, p, err)
		return
	}
	s.touchPasskey(r.Context(), used)
	name := ""
	for _, k := range keys {
		if k.ID == used.PasskeyID {
			name = k.Name
		}
	}
	s.auditOK(context.WithoutCancel(r.Context()), p, store.AuditRow{
		Action: audit.ActionPasskeyCheck,
		Detail: map[string]any{"ok": true, "passkey": used.PasskeyID.String(), "name": name},
	})
	writeOK(w, http.StatusOK, map[string]any{"checked_until": until})
}

// refusePasskeyCheck audits a failed passkey answer and refuses it.
func (s *Server) refusePasskeyCheck(w http.ResponseWriter, r *http.Request, p principal, err error) {
	code := "forbidden"
	s.auditOK(context.WithoutCancel(r.Context()), p, store.AuditRow{
		Action:    audit.ActionPasskeyCheck,
		Decision:  audit.DecisionDenied,
		ErrorCode: &code,
		Detail:    map[string]any{"ok": false, "reason": failReason(err)},
	})
	writeCode(w, "forbidden", "the passkey check failed")
}

// touchPasskey keeps the used passkey's new counter and time.
func (s *Server) touchPasskey(ctx context.Context, used passkey.Used) {
	if err := s.Store.TouchPasskey(ctx, used.PasskeyID, used.SignCount, used.BackedUp, s.now()); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.logger().Error("passkey touch failed")
	}
}

// handleSignOutAll is POST /v1/me/sessions/signout-all (item 10): every
// console session of the caller, this one included, with their checks.
func (s *Server) handleSignOutAll(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok || !requireConsole(w, p) {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	ids, err := s.Store.DeleteConsoleSessions(r.Context(), p.User.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if svc := s.passkeys(); svc != nil {
		svc.Forget(ids...)
		svc.Forget(p.Session.ID)
	}
	s.endUserUnlocks(context.WithoutCancel(r.Context()), p, "signout_all")
	s.endUserSQLAccess(context.WithoutCancel(r.Context()), p, "signout_all")
	s.endUserHostSessions(context.WithoutCancel(r.Context()), p.User.ID, endSignOut)
	// Whoever asked for a second email may not be the owner (api-v1 v1.112).
	if err := s.Auth.Accounts().CancelSecondEmail(context.WithoutCancel(r.Context()), p.User.ID); err != nil {
		s.logger().Error("second email request not canceled")
	}
	s.auditOK(context.WithoutCancel(r.Context()), p, store.AuditRow{
		Action: audit.ActionSessionSignOutAll,
		Detail: map[string]any{"sessions": len(ids)},
	})
	if _, fromCookie := s.credential(r); fromCookie {
		s.clearCookie(w, sessionCookie)
	}
	w.WriteHeader(http.StatusNoContent)
}

// forgetSessionChecks drops a signed-out session's passkey state.
func (s *Server) forgetSessionChecks(sessionID uuid.UUID) {
	if svc := s.passkeys(); svc != nil {
		svc.Forget(sessionID)
	}
}

// revealRights is what a console caller may reveal in one project: a
// pending key with CapMembers (v1.27), a saved one with CapSecretReveal (D2).
type revealRights struct {
	console, members, again bool
}

func (s *Server) revealRightsFor(ctx context.Context, p principal, projectID uuid.UUID) revealRights {
	if p.Session.Kind != store.KindConsole {
		return revealRights{}
	}
	return revealRights{
		console: true,
		members: authz.Authorize(ctx, p.User.ID, projectID, authz.CapMembers) == nil,
		again:   authz.Authorize(ctx, p.User.ID, projectID, authz.CapSecretReveal) == nil,
	}
}

// flag is can_reveal for one key (item 8), nil off the console.
func (rr revealRights) flag(secret, needsValue, pending bool) *bool {
	if !rr.console {
		return nil
	}
	v := secret && !needsValue && ((pending && rr.members) || rr.again)
	return &v
}

// withCanReveal sets can_reveal on every key of set.
func (rr revealRights) withCanReveal(set store.EnvSet) store.EnvSet {
	keys := make([]store.EnvKey, len(set.Keys))
	for i, k := range set.Keys {
		k.CanReveal = rr.flag(k.IsSecret, k.NeedsValue, k.RevealPending)
		keys[i] = k
	}
	set.Keys = keys
	return set
}

// passkeyNotices are the bell items (api-v1 v1.81): one per passkey add or
// remove of the last 7 days, read from audit rows so removing a passkey
// keeps its notice, and the pending removal, which is pinned and never read.
func (s *Server) passkeyNotices(ctx context.Context, userID uuid.UUID) (pinned, rest []notification, err error) {
	if _, err := s.applyPasskeyRemovals(ctx, &userID); err != nil {
		return nil, nil, err
	}
	rows, err := s.Store.ListPasskeyAudit(ctx, userID, s.now().Add(-passkeyNoticeWindow), 200)
	if err != nil {
		return nil, nil, err
	}
	for _, row := range rows {
		var d passkeyDetail
		_ = json.Unmarshal(row.Detail, &d)
		day := row.At.UTC().Format("2 Jan 2006")
		switch row.Action {
		case audit.ActionPasskeyAdd:
			rest = append(rest, notification{
				Key: "passkey:" + row.ID, Kind: "passkey_added",
				Title:  "A passkey was added to your account (" + d.Name + ", " + day + ")",
				Detail: "If this was not you, remove it and sign out everywhere.",
				Href:   "/account/passkeys", At: row.At.UTC(),
			})
		case audit.ActionPasskeyRemove:
			rest = append(rest, notification{
				Key: "passkey:" + row.ID, Kind: "passkey_removed",
				Title:  "A passkey was removed from your account (" + d.Name + ", " + day + ")",
				Detail: "If this was not you, sign out everywhere.",
				Href:   "/account/passkeys", At: row.At.UTC(),
			})
		}
	}
	rm, err := s.Store.GetPasskeyRemoval(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, rest, nil
	}
	if err != nil {
		return nil, nil, err
	}
	pinned = []notification{{
		Key: "passkey_removal:" + strconv.FormatInt(rm.RequestedAt.Unix(), 10), Kind: "passkey_removal_pending",
		Title:  "All your passkeys will be removed on " + rm.EffectiveAt.UTC().Format("2 Jan 2006 at 15:04 UTC"),
		Detail: "If this was not you, cancel it.",
		Href:   "/account/passkeys", At: rm.RequestedAt.UTC(),
	}}
	return pinned, rest, nil
}
