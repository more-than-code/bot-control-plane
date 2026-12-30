package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"filippo.io/age"
	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/objstore"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/ratelimit"
)

// The backup storage of an organization (api-v1 v1.91). The storage secret
// is stored sealed and never returned. The private recovery key is returned
// once by the recovery-key route and never stored: a PUT takes it back only
// to prove that the person kept it.

// storageTryRule limits storage checks and recovery keys per user: a check
// sends a request to the address the user typed.
var storageTryRule = ratelimit.Rule{Kind: "backup-storage", Window: 10 * time.Minute, Limit: 20}

const (
	msgStorageStepUp  = "confirm with your passkey to change the backup storage"
	msgStorageSecret  = "secret is required"
	msgRecoveryKey    = "recovery_key must be the key you were shown (AGE-SECRET-KEY-1...) or an age public key (age1...)"
	msgRecoveryNeeded = "recovery_key is required"
	msgStorageRefused = "the storage refused the key: check the key id, the secret, the region and that the key may write, read and delete in this bucket"
	msgStorageBucket  = "the storage has no bucket with this name"
	msgStorageBlocked = "the endpoint must be a public https address"
	msgStorageSilent  = "the storage did not answer; check the endpoint and try again"
)

var storageFieldMsgs = map[string]string{
	"endpoint": "endpoint must be https://<host>, with no port or query",
	"region":   "invalid region",
	"bucket":   "invalid bucket",
	"key_id":   "invalid key_id",
	"secret":   "invalid secret",
}

type backupStorageView struct {
	Endpoint string `json:"endpoint"`
	Region   string `json:"region"`
	Bucket   string `json:"bucket"`
	KeyID    string `json:"key_id"`
	// RecoveryKey is the public half.
	RecoveryKey string    `json:"recovery_key"`
	CreatedAt   time.Time `json:"created_at"`
}

func viewBackupStorage(st store.BackupStorage) *backupStorageView {
	return &backupStorageView{Endpoint: st.Endpoint, Region: st.Region, Bucket: st.Bucket, KeyID: st.KeyID, RecoveryKey: st.RecoveryRecipient, CreatedAt: st.CreatedAt.UTC()}
}

// handleBackupStorageGet is GET /v1/orgs/{id}/backup-storage: null without one.
func (s *Server) handleBackupStorageGet(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	orgID, _, ok := s.orgGate(w, r, p, orgNeedAdmin, "")
	if !ok {
		return
	}
	st, err := s.Store.GetBackupStorage(r.Context(), orgID)
	if errors.Is(err, store.ErrNotFound) {
		writeOK(w, http.StatusOK, map[string]any{"storage": nil})
		return
	}
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	writeOK(w, http.StatusOK, map[string]any{"storage": viewBackupStorage(st)})
}

// storageWriter is the common start of the writes: a console session of an
// org owner or admin with a passkey check. body, when set, is read before the
// check so that a bad request does not ask for a passkey.
func (s *Server) storageWriter(w http.ResponseWriter, r *http.Request, action string, body any) (principal, uuid.UUID, bool) {
	p, ok := s.require(w, r)
	if !ok || !requireConsole(w, p) {
		return p, uuid.Nil, false
	}
	orgID, _, ok := s.orgGate(w, r, p, orgNeedAdmin, action)
	if !ok || (body != nil && !decodeJSON(w, r, body)) {
		return p, orgID, false
	}
	return p, orgID, s.passkeyChecked(w, r, p, store.AuditRow{OrgID: idPtr(orgID), Action: action}, msgStorageStepUp)
}

// passkeyChecked answers step_up_required, and audits row as denied, unless
// the session has a current passkey check.
func (s *Server) passkeyChecked(w http.ResponseWriter, r *http.Request, p principal, row store.AuditRow, msg string) bool {
	svc := s.passkeys()
	if svc == nil {
		writeCode(w, "unavailable", errPasskeysOrigin)
		return false
	}
	if until, _ := svc.Checked(p.Session.ID, p.User.ID); until.IsZero() {
		code := "step_up_required"
		row.Decision, row.ErrorCode = audit.DecisionDenied, &code
		s.auditOK(r.Context(), p, row)
		writeCode(w, code, msg)
		return false
	}
	return true
}

// deleteChecked is passkeyChecked for deleting a project or an organization:
// someone with no passkey at all deletes without one (api-v1 v1.122), unless
// it is, or holds, a protected project. Row then says so in its detail.
func (s *Server) deleteChecked(w http.ResponseWriter, r *http.Request, p principal, row *store.AuditRow, protected bool, msg string) bool {
	if !protected {
		keys, err := s.userPasskeys(r.Context(), p.User.ID)
		if err != nil {
			s.fail(w, err)
			return false
		}
		if len(keys) == 0 {
			row.Detail = map[string]any{"passkey": "none"}
			return true
		}
	}
	return s.passkeyChecked(w, r, p, *row, msg)
}

// handleRecoveryKey is POST /v1/orgs/{id}/backup-storage/recovery-key: a new
// key pair, returned once and stored nowhere.
func (s *Server) handleRecoveryKey(w http.ResponseWriter, r *http.Request) {
	p, orgID, ok := s.storageWriter(w, r, audit.ActionBackupRecoveryKeyMade, nil)
	if !ok {
		return
	}
	if ok, wait := s.limitAllow(r.Context(), &s.storageTries, storageTryRule, p.User.ID.String()); !ok {
		writeRetryLimited(w, wait)
		return
	}
	id, err := age.GenerateX25519Identity()
	if err != nil {
		s.logger().Error("recovery key not made")
		writeCode(w, "error", "internal error")
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{OrgID: idPtr(orgID), Action: audit.ActionBackupRecoveryKeyMade, Detail: map[string]any{"public_key": id.Recipient().String()}})
	w.Header().Set("Cache-Control", "no-store")
	writeOK(w, http.StatusCreated, map[string]any{"recovery_key": id.String(), "public_key": id.Recipient().String()})
}

// recoveryRecipient is the public half of what the person pasted.
func recoveryRecipient(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if id, err := age.ParseX25519Identity(raw); err == nil {
		return id.Recipient().String(), true
	}
	if to, err := age.ParseX25519Recipient(raw); err == nil {
		return to.String(), true
	}
	return "", false
}

// handleBackupStoragePut is PUT /v1/orgs/{id}/backup-storage. It writes,
// reads and deletes a small object with the new key before it stores
// anything. secret and recovery_key may be left out to keep the current ones,
// the secret only for the same endpoint and key id.
func (s *Server) handleBackupStoragePut(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Endpoint    string `json:"endpoint"`
		Region      string `json:"region"`
		Bucket      string `json:"bucket"`
		KeyID       string `json:"key_id"`
		Secret      string `json:"secret"`
		RecoveryKey string `json:"recovery_key"`
	}
	p, orgID, ok := s.storageWriter(w, r, audit.ActionBackupStorageSet, &body)
	if !ok {
		return
	}
	ctx := r.Context()
	bucket := objstore.Bucket{Endpoint: strings.TrimSpace(body.Endpoint), Region: strings.TrimSpace(body.Region), Name: strings.TrimSpace(body.Bucket),
		KeyID: strings.TrimSpace(body.KeyID), Secret: strings.TrimSpace(body.Secret)}
	if clean, ok := objstore.CleanEndpoint(bucket.Endpoint); ok {
		bucket.Endpoint = clean
	}
	if field := bucket.Check(); field != "" {
		writeCode(w, "bad_request", storageFieldMsgs[field])
		return
	}
	if s.Secrets == nil {
		s.secretWriteErr(w, errSecretsKey)
		return
	}
	old, err := s.Store.GetBackupStorage(ctx, orgID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.writeErr(w, err, false)
		return
	}
	have := err == nil
	recipient := old.RecoveryRecipient
	if body.RecoveryKey != "" {
		if recipient, ok = recoveryRecipient(body.RecoveryKey); !ok {
			writeCode(w, "bad_request", msgRecoveryKey)
			return
		}
	}
	if recipient == "" {
		writeCode(w, "bad_request", msgRecoveryNeeded)
		return
	}
	if bucket.Secret == "" {
		// The stored secret goes only to where the person sent it before.
		if !have || old.Endpoint != bucket.Endpoint || old.KeyID != bucket.KeyID {
			writeCode(w, "bad_request", msgStorageSecret)
			return
		}
		stored, err := s.openStorage(ctx, old)
		if keysDown(err) != "" {
			s.secretWriteErr(w, err)
			return
		}
		if err != nil {
			writeCode(w, "bad_request", msgStorageSecret)
			return
		}
		bucket.Secret = stored.Secret
	}
	if ok, wait := s.limitAllow(ctx, &s.storageTries, storageTryRule, p.User.ID.String()); !ok {
		writeRetryLimited(w, wait)
		return
	}
	if err := s.objects().Try(ctx, bucket, orgID.String()+"/deploybot-check-"+uuid.NewString()); err != nil {
		msg := msgStorageSilent
		switch {
		case errors.Is(err, objstore.ErrRefused):
			msg = msgStorageRefused
		case errors.Is(err, objstore.ErrNoBucket):
			msg = msgStorageBucket
		case errors.Is(err, objstore.ErrBlocked):
			msg = msgStorageBlocked
		}
		writeCode(w, "bad_request", msg)
		return
	}
	st := store.BackupStorage{ID: uuid.New(), OrgID: orgID, Endpoint: bucket.Endpoint, Region: bucket.Region, Bucket: bucket.Name, KeyID: bucket.KeyID,
		RecoveryRecipient: recipient, CreatedAt: s.now(), CreatedBy: p.User.ID}
	v, err := s.Secrets.Seal(ctx, seal.BackupStorageAAD(orgID.String(), st.ID.String()), []byte(bucket.Secret))
	if err != nil {
		s.secretWriteErr(w, err)
		return
	}
	st.Nonce, st.Ciphertext, st.KeyVersion = v.Nonce, v.Ciphertext, v.KeyVersion
	if err := s.Store.SetBackupStorage(ctx, st); err != nil {
		s.writeErr(w, err, false)
		return
	}
	s.auditOK(ctx, p, store.AuditRow{OrgID: idPtr(orgID), Action: audit.ActionBackupStorageSet, Detail: map[string]any{
		"endpoint": st.Endpoint, "bucket": st.Bucket, "recovery_key_changed": have && old.RecoveryRecipient != recipient, "replaced": have,
	}})
	s.resolveProblem(ctx, store.ProblemBackupStorage, orgID.String(), storageResolvedTitle, "The storage was set again and checked.")
	s.wakeDatabases()
	writeOK(w, http.StatusOK, map[string]any{"storage": viewBackupStorage(st)})
}

// handleBackupStorageDelete is DELETE /v1/orgs/{id}/backup-storage. Backups
// wait until there is a storage again. Older files are still deleted by age.
func (s *Server) handleBackupStorageDelete(w http.ResponseWriter, r *http.Request) {
	p, orgID, ok := s.storageWriter(w, r, audit.ActionBackupStorageRemove, nil)
	if !ok {
		return
	}
	if err := s.Store.RetireBackupStorage(r.Context(), orgID, s.now()); err != nil {
		s.writeErr(w, err, false)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{OrgID: idPtr(orgID), Action: audit.ActionBackupStorageRemove})
	s.resolveProblem(r.Context(), store.ProblemBackupStorage, orgID.String(), "", "The storage was removed.")
	writeOK(w, http.StatusOK, map[string]any{"storage": nil})
}
