package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/kms"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	kitseal "github.com/more-than-code/product-kit/server/seal"
)

// The server's recovery key and the state of its keys (api-v1 v1.144,
// docs/spec-keys-in-kms.md). A recovery key counts only once the server's owner
// has confirmed it: the confirmed one is a sealed row, so that a change of the
// host's file or of the database alone does nothing.

// Rows of the server's settings that are its own. The Server settings page
// neither lists nor saves them.
const (
	lockRecoveryKey = "internal.recovery-key" // the confirmed one, age1…
	lockDraftKey    = "internal.report-draft-key"
	// lockConverted was saved when the last value left the old keys.
	lockConverted = "internal.converted"
	// lockPrefix begins all of them, seal.EnvHashKeyName too.
	lockPrefix = "internal."
)

const (
	settingsPurposeRecoveryKey = "recovery-key"
	draftKeyLen                = 32
	// keysCheckWait bounds the call to AWS that the page waits for.
	keysCheckWait = 6 * time.Second

	msgNoKMS             = "this server has no AWS key"
	msgNoNewRecoveryKey  = "there is no new recovery key to confirm"
	msgOtherRecoveryKey  = "this is not the recovery key in the server's settings file; open the page again"
	msgRecoveryKeyFailed = "the recovery key was confirmed or changed in the meantime; open the page again"
)

// Locks is the server's AWS key and recovery key. A nil one is a server without
// BOT_KMS_KEY.
type Locks struct {
	LocksOptions
	box  *kitseal.Box
	wake chan struct{}

	mu        sync.Mutex
	confirmed string       // the recovery key in use, or ""
	draftKey  *seal.Sealed // nil until a recovery key is confirmed
	stuck     map[string]bool
	told      bool // this process sent the owner the email about a new key
}

// LocksOptions are its settings.
type LocksOptions struct {
	Store   lockStore
	Secrets *seal.Keeper
	// Recipient is BOT_RECOVERY_RECIPIENT, which counts once it is confirmed.
	Recipient string
	// SealKey is BOT_SEAL_KEY, or "".
	SealKey string
	Log     *slog.Logger
	Now     func() time.Time
}

type lockStore interface {
	store.ServerSettingStore
	store.SealedRowStore
}

// OpenLocks reads the confirmed recovery key and has the keeper use it. Its error
// is of AWS or the database; a stored key that does not open counts as none.
func OpenLocks(ctx context.Context, o LocksOptions) (*Locks, error) {
	if !o.Secrets.HasKMS() {
		return nil, nil
	}
	l := &Locks{LocksOptions: o, wake: make(chan struct{}, 1), stuck: map[string]bool{}}
	if o.SealKey != "" {
		var err error
		if l.box, err = kitseal.Parse(o.SealKey); err != nil {
			return nil, errors.New("BOT_SEAL_KEY must be <id>:<key>, the key 32 random bytes in base64")
		}
	}
	rows, err := o.Store.ServerSettings(ctx)
	if err != nil {
		return nil, err
	}
	recipient, err := l.open(ctx, rows, lockRecoveryKey)
	if kms.Down(err) {
		return nil, err
	}
	if err != nil {
		o.Log.Error("the confirmed recovery key does not open with this AWS key; the owner has to confirm one again")
	}
	if recipient == "" {
		all, err := o.Store.CountSealed(ctx, []byte{})
		if err != nil {
			return nil, err
		}
		first, err := o.Store.CountFirstForm(ctx)
		if err != nil {
			return nil, err
		}
		if all.Total > first {
			o.Secrets.NewFormOnly()
			o.Log.Error("saved values are locked with the AWS key and no recovery key is confirmed any more, so nothing can be saved until the owner confirms one", "fingerprint", seal.Fingerprint(o.Recipient))
			return l, nil
		}
		o.Log.Warn("no recovery key is confirmed, so nothing is locked with the AWS key yet; the owner confirms it on Server settings", "fingerprint", seal.Fingerprint(o.Recipient))
		return l, nil
	}
	own, swaps, err := l.ownKeys(ctx, rows, recipient)
	if err != nil {
		return nil, err
	}
	if len(swaps) > 0 {
		if err := o.Store.SwapServerSettings(ctx, swaps, uuid.Nil, o.Now(), nil); err != nil {
			return nil, err
		}
	}
	if err := l.use(recipient, own); err != nil {
		return nil, err
	}
	if recipient != o.Recipient {
		o.Log.Warn("the recovery key in the settings file is not confirmed; the one before stays in use", "fingerprint", seal.Fingerprint(o.Recipient))
	}
	return l, nil
}

// open is the value of a row, or "" for none.
func (l *Locks) open(ctx context.Context, rows map[string]store.SealedSetting, name string) (string, error) {
	row, ok := rows[name]
	if !ok {
		return "", nil
	}
	plain, err := l.Secrets.Open(ctx, seal.ServerSettingAAD(name), row.Value())
	return string(plain), err
}

// ownKeys are the two keys that came from the old ones, sealed: those stored, and
// swaps that store the missing ones for recipient.
func (l *Locks) ownKeys(ctx context.Context, rows map[string]store.SealedSetting, recipient string) (map[string]seal.Sealed, []store.SettingSwap, error) {
	own, swaps := map[string]seal.Sealed{}, []store.SettingSwap(nil)
	for name, sealNew := range map[string]func() (seal.Sealed, error){
		seal.EnvHashKeyName: func() (seal.Sealed, error) { return l.Secrets.SealEnvHashKey(ctx, recipient) },
		lockDraftKey: func() (seal.Sealed, error) {
			key := make([]byte, draftKeyLen)
			if _, err := rand.Read(key); err != nil {
				return seal.Sealed{}, err
			}
			defer clear(key)
			return l.Secrets.SealTo(ctx, recipient, seal.ServerSettingAAD(lockDraftKey), key)
		},
	} {
		if row, ok := rows[name]; ok {
			own[name] = row.Value()
			continue
		}
		v, err := sealNew()
		if err != nil {
			return nil, nil, err
		}
		own[name] = v
		swaps = append(swaps, store.SettingSwap{Name: name, New: &v})
	}
	return own, swaps, nil
}

// use starts using recipient and the server's own two keys. From here on values
// are written in the new form.
func (l *Locks) use(recipient string, own map[string]seal.Sealed) error {
	draft := own[lockDraftKey]
	l.mu.Lock()
	defer l.mu.Unlock()
	l.Secrets.UseEnvHashKey(own[seal.EnvHashKeyName])
	if err := l.Secrets.UseRecovery(recipient); err != nil {
		return err
	}
	l.confirmed, l.draftKey = recipient, &draft
	return nil
}

// confirmedKey is the recovery key in use, or "".
func (l *Locks) confirmedKey() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.confirmed
}

// newKey is the recovery key that waits for the owner, or "".
func (l *Locks) newKey() string {
	if l == nil || l.confirmedKey() == l.Recipient {
		return ""
	}
	return l.Recipient
}

// DraftKey is the key that the ids of report drafts are made with, or nil while
// they are made with the seal key.
func (l *Locks) DraftKey(ctx context.Context) ([]byte, error) {
	if l == nil {
		return nil, nil
	}
	l.mu.Lock()
	v := l.draftKey
	l.mu.Unlock()
	if v == nil {
		return nil, nil
	}
	return l.Secrets.Open(ctx, seal.ServerSettingAAD(lockDraftKey), *v)
}

// errNoNewKey: the recovery key in the host's file is in use already.
var errNoNewKey = errors.New("no new recovery key")

// confirm stores the key in the host's file as the confirmed one and uses it.
func (l *Locks) confirm(ctx context.Context, by uuid.UUID, row store.AuditRow) error {
	recipient := l.newKey()
	if recipient == "" {
		return errNoNewKey
	}
	rows, err := l.Store.ServerSettings(ctx)
	if err != nil {
		return err
	}
	own, swaps, err := l.ownKeys(ctx, rows, recipient)
	if err != nil {
		return err
	}
	v, err := l.Secrets.SealTo(ctx, recipient, seal.ServerSettingAAD(lockRecoveryKey), []byte(recipient))
	if err != nil {
		return err
	}
	swap := store.SettingSwap{Name: lockRecoveryKey, New: &v}
	if old, ok := rows[lockRecoveryKey]; ok {
		swap.Old = old.Sealed
	}
	if err := l.Store.SwapServerSettings(ctx, append(swaps, swap), by, l.Now(), &row); err != nil {
		return err
	}
	if err := l.use(recipient, own); err != nil {
		return err
	}
	l.convertSoon()
	return nil
}

type recoveryView struct {
	Fingerprint    *string `json:"fingerprint"`
	NewFingerprint *string `json:"new_fingerprint"`
}

// keysView is where the server's saved secrets stand (api-v1 v1.144).
type keysView struct {
	Service            string       `json:"service"`
	Old                int          `json:"old"`
	Total              int          `json:"total"`
	OldKeysNeededUntil *time.Time   `json:"old_keys_needed_until"`
	OldKeysUnknown     bool         `json:"old_keys_unknown"`
	Recovery           recoveryView `json:"recovery"`
}

func (s *Server) keysView(ctx context.Context) (keysView, error) {
	l := s.Locks
	if l == nil {
		n, err := s.Store.CountSealed(ctx, []byte{})
		return keysView{Service: "off", Total: n.Total}, err
	}
	// An empty mark matches no value, so all are old until a key is confirmed.
	n, err := s.Store.CountSealed(ctx, append([]byte{}, l.Secrets.Mark()...))
	if err != nil {
		return keysView{}, err
	}
	out := keysView{Service: "ready", Old: n.Old, Total: n.Total}
	fingerprint := func(key string) *string {
		if key == "" {
			return nil
		}
		text := seal.Fingerprint(key)
		return &text
	}
	out.Recovery = recoveryView{Fingerprint: fingerprint(l.confirmedKey()), NewFingerprint: fingerprint(l.newKey())}
	check, cancel := context.WithTimeout(ctx, keysCheckWait)
	defer cancel()
	if err := l.Secrets.Check(check); errors.Is(err, kms.ErrUnreachable) {
		out.Service = "unreachable"
	} else if err != nil {
		out.Service = "refused"
	}
	out.OldKeysNeededUntil, out.OldKeysUnknown, err = s.oldKeysNeededUntil(ctx)
	return out, err
}

// oldKeysNeededUntil is when the last backup of Deploybot's own database that was
// made with values under the old keys is deleted, or nil when none is left, or
// some value still is under them. unknown: a database has backups from that time,
// and its address does not open or has no value, so it may be Deploybot's own.
func (s *Server) oldKeysNeededUntil(ctx context.Context) (last *time.Time, unknown bool, err error) {
	rows, err := s.Store.ServerSettingRows(ctx, []string{lockConverted})
	if err != nil || len(rows) == 0 {
		return nil, false, err
	}
	dbs, err := s.Store.ListBackedUpDatabases(ctx)
	if err != nil {
		return nil, false, err
	}
	for _, db := range dbs {
		runs, err := s.Store.ListStoredRuns(ctx, db.ID)
		if err != nil {
			return nil, false, err
		}
		runs = slices.DeleteFunc(runs, func(run store.DatabaseRun) bool { return run.CreatedAt.After(rows[0].At) })
		if len(runs) == 0 {
			continue
		}
		own, known, err := s.ownDatabase(ctx, db)
		if err != nil && !notOpened(err) {
			return nil, false, err
		}
		if err != nil || !known {
			unknown = true
			continue
		}
		if !own {
			continue
		}
		for _, run := range runs {
			keep := limits.Length(s.limitValues(), limits.DatabaseManualKeep)
			if run.Trigger == store.RunBySchedule {
				keep = days24(max(db.KeepDailyDays, db.KeepHourlyDays))
			}
			until := run.CreatedAt.Add(keep).UTC()
			// Files past their time go with a later backup.
			if tomorrow := s.now().Add(24 * time.Hour); until.Before(tomorrow) {
				until = tomorrow
			}
			if last == nil || until.After(*last) {
				last = &until
			}
		}
	}
	return last, unknown, nil
}

// handleRecoveryKeyConfirm is POST /v1/server-settings/recovery-key.
func (s *Server) handleRecoveryKeyConfirm(w http.ResponseWriter, r *http.Request) {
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
		Credential  json.RawMessage `json:"credential"`
		Fingerprint string          `json:"fingerprint"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if code, msg := s.recoveryKeyRefusal(); code != "" {
		writeCode(w, code, msg)
		return
	}
	want := seal.Fingerprint(s.Locks.newKey())
	if !s.finishSettingsCheck(w, r, p, recoveryKeyPurpose(want), body.Credential) {
		return
	}
	row := store.AuditRow{At: s.now(), ActorUserID: idPtr(p.User.ID), Via: viaKind(p.Session.Kind), Action: audit.ActionRecoveryKeyConfirm,
		Decision: audit.DecisionAllowed, Detail: map[string]any{"fingerprint": want}}
	refuse := func(code, msg string) {
		row.Decision, row.ErrorCode = audit.DecisionDenied, &code
		s.auditOK(context.WithoutCancel(r.Context()), p, row)
		writeCode(w, code, msg)
	}
	if body.Fingerprint != want {
		refuse("validation", msgOtherRecoveryKey)
		return
	}
	err := s.Locks.confirm(r.Context(), p.User.ID, row)
	switch {
	case errors.Is(err, store.ErrSettingChanged), errors.Is(err, errNoNewKey):
		refuse("conflict", msgRecoveryKeyFailed)
		return
	case err != nil:
		s.fail(w, err)
		return
	}
	s.logger().Info("a recovery key was confirmed", "fingerprint", want)
	s.mailAccount(r.Context(), p.User, account.ProtectionMail{Kind: account.MailRecoveryKeyConfirmed, Fingerprint: want})
	s.writeSettings(w, r)
}

// recoveryKeyChallenge is the passkey prompt for the new recovery key.
func (s *Server) recoveryKeyChallenge(w http.ResponseWriter, r *http.Request, p principal) {
	if code, msg := s.recoveryKeyRefusal(); code != "" {
		writeCode(w, code, msg)
		return
	}
	if payload, ok := s.settingsPrompt(w, r, p, recoveryKeyPurpose(seal.Fingerprint(s.Locks.newKey()))); ok {
		payload["mail"] = s.Mail != nil
		writeOK(w, http.StatusOK, payload)
	}
}

// recoveryKeyPurpose ties the passkey prompt to one key.
func recoveryKeyPurpose(fingerprint string) string {
	return settingsPurposeRecoveryKey + " " + fingerprint
}

func (s *Server) recoveryKeyRefusal() (code, msg string) {
	switch {
	case s.Locks == nil:
		return "unavailable", msgNoKMS
	case s.Locks.newKey() == "":
		return "conflict", msgNoNewRecoveryKey
	}
	return "", ""
}

// tellNewRecoveryKey emails the server's owner at each start while the recovery
// key in the host's file is not the one in use. No row says that the owner knows:
// whoever puts back or deletes the confirmed key could write that one too. A
// server that sends no mail shows it on Server settings.
func (s *Server) tellNewRecoveryKey(ctx context.Context) error {
	key := s.Locks.newKey()
	if key == "" || s.Locks.told || s.Mail == nil || s.ConsoleOrigin == "" {
		return nil
	}
	owner, err := s.Store.ServerOwner(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	s.mailAccount(ctx, owner, account.ProtectionMail{Kind: account.MailRecoveryKeyNew, Fingerprint: seal.Fingerprint(key)})
	s.Locks.told = true
	return nil
}
