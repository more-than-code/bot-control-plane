package db

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/account"
)

// accountStore is the kit's account.Store over Postgres (api-v1 v1.84,
// migration 0051).
type accountStore struct {
	d *DB
	h store.AccountHooks
}

var _ account.Store = accountStore{}

// Accounts implements store.AccountStore.
func (d *DB) Accounts(h store.AccountHooks) account.Store {
	if h.Now == nil {
		h.Now = func() time.Time { return time.Now().UTC() }
	}
	return accountStore{d: d, h: h}
}

// deadlockTries bounds the retries of a step that ends everything a sign-in
// opened and that Postgres stopped as one side of a deadlock, such as with an
// MCP token refresh: a reset's link is used up.
const deadlockTries = 3

func isDeadlock(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "40P01"
}

func (a accountStore) one(ctx context.Context, where string, args ...any) (*account.User, error) {
	var u account.User
	err := a.d.pool.QueryRow(ctx, `
SELECT u.id::text, u.email, u.password_hash, u.email_verified FROM app.users u `+where, args...).
		Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Verified)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return &u, nil
}

func (a accountStore) UserByEmail(ctx context.Context, email string) (*account.User, error) {
	return a.one(ctx, `WHERE u.email = $1`, email)
}

func (a accountStore) UserByID(ctx context.Context, id string) (*account.User, error) {
	return a.one(ctx, `WHERE u.id = $1::uuid`, id)
}

func (a accountStore) UserByIdentity(ctx context.Context, provider, subject string) (*account.User, error) {
	return a.one(ctx, `
JOIN app.user_identities i ON i.user_id = u.id
WHERE i.provider = $1 AND i.provider_subject = $2`, provider, subject)
}

func (a accountStore) CreateUser(ctx context.Context, n account.NewUser) (string, bool, error) {
	tx, err := a.d.pool.Begin(ctx)
	if err != nil {
		return "", false, mapErr(err)
	}
	defer tx.Rollback(ctx)
	id, at := uuid.New(), a.h.Now()
	err = exec(ctx, tx, `
INSERT INTO app.users (id, email, name, avatar_url, password_hash, email_verified, created_at)
VALUES ($1::uuid, $2, $3, $4, $5, $6, $7)
`, id.String(), n.Email, n.Name, n.Picture, n.PasswordHash, n.Verified, at)
	if err == nil && n.Identity != nil {
		err = insertIdentity(ctx, tx, id, n.Identity.Provider, n.Identity.Subject, n.Identity.Label, n.Email, at)
	}
	if isUnique(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, mapErr(err)
	}
	if n.Verified {
		if err := ensureOrg(ctx, tx, id, n.Name, n.Email, at); err != nil {
			return "", false, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return "", false, mapErr(err)
	}
	return id.String(), true, nil
}

// insertIdentity adds an identity. email is the account's address, which the
// provider verified, or "" for one that a person adds to an account.
func insertIdentity(ctx context.Context, tx pgx.Tx, userID uuid.UUID, provider, subject, label, email string, at time.Time) error {
	return exec(ctx, tx, `
INSERT INTO app.user_identities (
    id, user_id, provider, provider_subject, label, email, email_verified, created_at, last_login_at
) VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $6 <> '', $7, $7)
`, uuid.New().String(), userID.String(), provider, subject, label, email, at)
}

// ensureOrg gives the user a personal org when they are in none (D-8).
func ensureOrg(ctx context.Context, tx pgx.Tx, userID uuid.UUID, name, email string, at time.Time) error {
	var inOrg bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (
    SELECT 1 FROM app.org_members m JOIN app.orgs o ON o.id = m.org_id AND o.deleted_at IS NULL
    WHERE m.user_id = $1::uuid
)
`, userID.String()).Scan(&inOrg); err != nil {
		return mapErr(err)
	}
	if inOrg {
		return nil
	}
	_, err := createOrgTx(ctx, tx, userID, store.PersonalOrgName(name, email), store.PersonalOrgSlug(userID), "", at)
	return mapErr(err)
}

func (a accountStore) IssueLink(ctx context.Context, l account.NewLink) error {
	tx, err := a.d.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(ctx)
	if l.Purpose != account.PurposeVerify {
		if err := voidLinks(ctx, tx, l.UserID, l.Purpose); err != nil {
			return err
		}
	}
	var hash, name *string
	if l.Pending != nil {
		hash, name = &l.Pending.PasswordHash, &l.Pending.Name
	}
	if err := exec(ctx, tx, `
INSERT INTO app.account_links (
    user_id, purpose, token_hash, email, pending_password_hash, pending_name, created_at, expires_at
) VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8)
`, l.UserID, string(l.Purpose), l.TokenHash, l.Email, hash, name, l.CreatedAt, l.ExpiresAt); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

func purposeNames(purposes []account.Purpose) []string {
	out := make([]string, len(purposes))
	for i, p := range purposes {
		out[i] = string(p)
	}
	return out
}

func scanLink(row pgx.Row) (*account.Link, error) {
	var l account.Link
	var purpose string
	var hash, name *string
	err := row.Scan(&l.UserID, &purpose, &l.Email, &hash, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, mapErr(err)
	}
	l.Purpose = account.Purpose(purpose)
	if hash != nil && name != nil {
		l.Pending = &account.Pending{PasswordHash: *hash, Name: *name}
	}
	return &l, nil
}

func (a accountStore) ConsumeLink(ctx context.Context, tokenHash []byte, purposes []account.Purpose, now time.Time) (*account.Link, error) {
	return scanLink(a.d.pool.QueryRow(ctx, `
UPDATE app.account_links SET used_at = $3
WHERE token_hash = $1 AND purpose = ANY($2::text[]) AND used_at IS NULL AND expires_at > $3
RETURNING user_id::text, purpose, email, pending_password_hash, pending_name
`, tokenHash, purposeNames(purposes), now))
}

func (a accountStore) PeekLink(ctx context.Context, tokenHash []byte, purpose account.Purpose, now time.Time) (*account.Link, error) {
	return scanLink(a.d.pool.QueryRow(ctx, `
SELECT user_id::text, purpose, email, pending_password_hash, pending_name
FROM app.account_links
WHERE token_hash = $1 AND purpose = $2 AND used_at IS NULL AND expires_at > $3
`, tokenHash, string(purpose), now))
}

func (a accountStore) VoidLinks(ctx context.Context, userID string, purposes ...account.Purpose) error {
	return voidLinks(ctx, a.d.pool, userID, purposes...)
}

// voidLinks deletes the user's unused links of purposes, or all of them.
func voidLinks(ctx context.Context, q queryer, userID string, purposes ...account.Purpose) error {
	return mapErr(exec(ctx, q, `
DELETE FROM app.account_links
WHERE user_id = $1::uuid AND used_at IS NULL AND (cardinality($2::text[]) = 0 OR purpose = ANY($2::text[]))
`, userID, purposeNames(purposes)))
}

func deleteSessions(ctx context.Context, q queryer, userID, keep string) (int, error) {
	tag, err := q.Exec(ctx, `
DELETE FROM app.sessions WHERE user_id = $1::uuid AND ($2 = '' OR id::text <> $2)
`, userID, keep)
	return int(tag.RowsAffected()), mapErr(err)
}

// lockedUser is a user row held FOR UPDATE by a step.
type lockedUser struct {
	id          uuid.UUID
	email, name string
	verified    bool
}

func lockUser(ctx context.Context, tx pgx.Tx, userID string) (*lockedUser, error) {
	id, err := parseID(userID)
	if err != nil {
		return nil, err
	}
	u := lockedUser{id: id}
	err = tx.QueryRow(ctx, `
SELECT email, name, email_verified FROM app.users WHERE id = $1::uuid FOR UPDATE
`, userID).Scan(&u.email, &u.name, &u.verified)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return &u, nil
}

// step runs fn on the locked user in one transaction. When fn returns true
// and has set u.verified on an unproven account, the step has just proven it:
// the personal org is created in the same transaction and the hook runs after
// the commit. A missing user, or fn returning false, changes nothing and is
// false.
func (a accountStore) step(ctx context.Context, userID string, fn func(tx pgx.Tx, u *lockedUser) (bool, error)) (bool, error) {
	tx, err := a.d.pool.Begin(ctx)
	if err != nil {
		return false, mapErr(err)
	}
	defer tx.Rollback(ctx)
	u, err := lockUser(ctx, tx, userID)
	if err != nil || u == nil {
		return false, err
	}
	was := u.verified
	ok, err := fn(tx, u)
	if err != nil || !ok {
		return false, err
	}
	proven := u.verified && !was
	if proven {
		if err := ensureOrg(ctx, tx, u.id, u.name, u.email, a.h.Now()); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false, mapErr(err)
	}
	if proven && a.h.Verified != nil {
		a.h.Verified(ctx, u.id)
	}
	return true, nil
}

func (a accountStore) ConfirmRegistration(ctx context.Context, userID, email string, pending *account.Pending) (bool, error) {
	return a.step(ctx, userID, func(tx pgx.Tx, u *lockedUser) (bool, error) {
		if u.verified || u.email != email {
			return false, nil
		}
		hash := ""
		if pending != nil {
			hash, u.name = pending.PasswordHash, pending.Name
		}
		u.verified = true
		if err := exec(ctx, tx, `
UPDATE app.users SET password_hash = $2, name = $3, email_verified = true WHERE id = $1::uuid
`, userID, hash, u.name); err != nil {
			return false, mapErr(err)
		}
		if err := voidLinks(ctx, tx, userID, account.PurposeVerify); err != nil {
			return false, err
		}
		_, err := deleteSessions(ctx, tx, userID, "")
		return true, err
	})
}

func (a accountStore) ConfirmEmailChange(ctx context.Context, userID, newEmail, keepSessionID string) (account.EmailChange, error) {
	taken := false
	ok, err := a.step(ctx, userID, func(tx pgx.Tx, u *lockedUser) (bool, error) {
		// An unproven holder never signed in, so nothing else refers to it.
		// The server's owner stays, and its address counts as taken.
		if err := exec(ctx, tx, `
DELETE FROM app.users WHERE email = $1 AND id <> $2::uuid AND NOT email_verified AND NOT is_owner
`, newEmail, userID); err != nil {
			return false, mapErr(err)
		}
		err := exec(ctx, tx, `
UPDATE app.users SET email = $2, email_verified = true WHERE id = $1::uuid
`, userID, newEmail)
		if isUnique(err) {
			taken = true
			return false, nil
		}
		if err != nil {
			return false, mapErr(err)
		}
		u.email, u.verified = newEmail, true
		if err := voidLinks(ctx, tx, userID, account.PurposeChangeEmail, account.PurposeVerify); err != nil {
			return false, err
		}
		_, err = deleteSessions(ctx, tx, userID, keepSessionID)
		return true, err
	})
	switch {
	case err != nil:
		return account.EmailTaken, err
	case taken:
		return account.EmailTaken, nil
	case !ok:
		return account.EmailTaken, store.ErrNotFound
	}
	return account.EmailChanged, nil
}

func (a accountStore) ResetPassword(ctx context.Context, userID, email, passwordHash string) (ok bool, err error) {
	for range deadlockTries {
		ok, err = a.resetPassword(ctx, userID, email, passwordHash)
		if !isDeadlock(err) {
			break
		}
	}
	return ok, err
}

func (a accountStore) resetPassword(ctx context.Context, userID, email, passwordHash string) (bool, error) {
	return a.step(ctx, userID, func(tx pgx.Tx, u *lockedUser) (bool, error) {
		if u.email != email {
			return false, nil
		}
		if err := exec(ctx, tx, `
UPDATE app.users SET password_hash = $2, email_verified = true WHERE id = $1::uuid
`, userID, passwordHash); err != nil {
			return false, mapErr(err)
		}
		u.verified = true
		if _, err := endSignIns(ctx, tx, userID, ""); err != nil {
			return false, err
		}
		return true, voidLinks(ctx, tx, userID)
	})
}

// endSignIns deletes everything the user's sign-ins opened, MCP and CLI
// included, but the session keep ("" keeps none). Deleting a grant takes its
// codes and sessions with it. Passkeys and a pending removal stay. It returns
// how many sessions went, without those of the grants.
func endSignIns(ctx context.Context, tx pgx.Tx, userID, keep string) (int, error) {
	for _, sql := range []string{
		`DELETE FROM app.oauth_grants WHERE user_id = $1::uuid`,
		`DELETE FROM app.oauth_codes WHERE user_id = $1::uuid`,
		`DELETE FROM app.oauth_requests WHERE user_id = $1::uuid`,
		`DELETE FROM app.device_codes WHERE approved_by_user_id = $1::uuid AND consumed_at IS NULL`,
	} {
		if err := exec(ctx, tx, sql, userID); err != nil {
			return 0, mapErr(err)
		}
	}
	return deleteSessions(ctx, tx, userID, keep)
}

// ChangePassword with signOutOthers also ends MCP and CLI access, as a reset
// does.
func (a accountStore) ChangePassword(ctx context.Context, userID, passwordHash, keepSessionID string, signOutOthers bool) (n int, err error) {
	for range deadlockTries {
		n, err = a.changePassword(ctx, userID, passwordHash, keepSessionID, signOutOthers)
		if !isDeadlock(err) {
			break
		}
	}
	return n, err
}

func (a accountStore) changePassword(ctx context.Context, userID, passwordHash, keepSessionID string, signOutOthers bool) (int, error) {
	tx, err := a.d.pool.Begin(ctx)
	if err != nil {
		return 0, mapErr(err)
	}
	defer tx.Rollback(ctx)
	u, err := lockUser(ctx, tx, userID)
	if err != nil {
		return 0, err
	}
	if u == nil {
		return 0, store.ErrNotFound
	}
	if err := exec(ctx, tx, `UPDATE app.users SET password_hash = $2 WHERE id = $1::uuid`, userID, passwordHash); err != nil {
		return 0, mapErr(err)
	}
	if err := voidLinks(ctx, tx, userID, account.PurposeReset); err != nil {
		return 0, err
	}
	n := 0
	if signOutOthers {
		if n, err = endSignIns(ctx, tx, userID, keepSessionID); err != nil {
			return 0, err
		}
	}
	return n, mapErr(tx.Commit(ctx))
}

func (a accountStore) LinkIdentity(ctx context.Context, j account.Join) (account.IdentityLink, error) {
	out := account.IdentityMoved
	refuse := func(why account.IdentityLink) (bool, error) {
		out = why
		return false, nil
	}
	ok, err := a.step(ctx, j.UserID, func(tx pgx.Tx, u *lockedUser) (bool, error) {
		if j.Email != "" && u.email != j.Email {
			return false, nil
		}
		var holder string
		err := tx.QueryRow(ctx, `
SELECT user_id::text FROM app.user_identities WHERE provider = $1 AND provider_subject = $2
`, j.Provider, j.Subject).Scan(&holder)
		switch {
		case err == nil && holder != u.id.String():
			return refuse(account.IdentityTaken)
		case err == nil:
			return true, labelIdentity(ctx, tx, j.Provider, j.Subject, j.Label)
		case !errors.Is(err, pgx.ErrNoRows):
			return false, mapErr(err)
		}
		var other bool
		if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM app.user_identities WHERE user_id = $1::uuid AND provider = $2)
`, j.UserID, j.Provider).Scan(&other); err != nil {
			return false, mapErr(err)
		}
		if other {
			return refuse(account.IdentityConflict)
		}
		if u.verified && !j.AllowProven {
			return refuse(account.IdentityProven)
		}
		err = insertIdentity(ctx, tx, u.id, j.Provider, j.Subject, j.Label, j.Email, a.h.Now())
		if isUnique(err) {
			// Another account got the identity a moment ago.
			return refuse(account.IdentityTaken)
		}
		if err != nil {
			return false, mapErr(err)
		}
		if u.verified || j.Email == "" {
			return true, nil
		}
		// The provider just proved who owns the address, so whoever
		// registered it keeps nothing.
		if err := exec(ctx, tx, `
UPDATE app.users SET password_hash = '', email_verified = true WHERE id = $1::uuid
`, j.UserID); err != nil {
			return false, mapErr(err)
		}
		u.verified = true
		if err := voidLinks(ctx, tx, j.UserID); err != nil {
			return false, err
		}
		_, err = deleteSessions(ctx, tx, j.UserID, "")
		return true, err
	})
	if err != nil || !ok {
		return out, err
	}
	return account.IdentityLinked, nil
}

func (a accountStore) Identities(ctx context.Context, userID string) ([]account.LinkedIdentity, error) {
	id, err := parseID(userID)
	if err != nil {
		return nil, err
	}
	rows, err := a.d.ListIdentities(ctx, id)
	return store.LinkedIdentities(rows), err
}

// UnlinkIdentity also ends MCP and CLI access, as a reset does: a refresh
// token would otherwise open new sessions.
func (a accountStore) UnlinkIdentity(ctx context.Context, userID, provider, keepSessionID string) (out account.IdentityUnlink, err error) {
	for range deadlockTries {
		out, err = a.unlinkIdentity(ctx, userID, provider, keepSessionID)
		if !isDeadlock(err) {
			break
		}
	}
	return out, err
}

func (a accountStore) unlinkIdentity(ctx context.Context, userID, provider, keepSessionID string) (account.IdentityUnlink, error) {
	out := account.IdentityMissing
	ok, err := a.step(ctx, userID, func(tx pgx.Tx, u *lockedUser) (bool, error) {
		var here, left bool
		if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM app.user_identities WHERE user_id = $1::uuid AND provider = $2),
       EXISTS (SELECT 1 FROM app.user_identities WHERE user_id = $1::uuid AND provider <> $2)
           OR EXISTS (SELECT 1 FROM app.users WHERE id = $1::uuid AND password_hash <> '')
`, userID, provider).Scan(&here, &left); err != nil {
			return false, mapErr(err)
		}
		if !here {
			return false, nil
		}
		if !left {
			out = account.IdentityLast
			return false, nil
		}
		if err := exec(ctx, tx, `
DELETE FROM app.user_identities WHERE user_id = $1::uuid AND provider = $2
`, userID, provider); err != nil {
			return false, mapErr(err)
		}
		_, err := endSignIns(ctx, tx, userID, keepSessionID)
		return true, err
	})
	if err != nil || !ok {
		return out, err
	}
	return account.IdentityUnlinked, nil
}

func (a accountStore) LabelIdentity(ctx context.Context, provider, subject, label string) error {
	return labelIdentity(ctx, a.d.pool, provider, subject, label)
}

func labelIdentity(ctx context.Context, q queryer, provider, subject, label string) error {
	return mapErr(exec(ctx, q, `
UPDATE app.user_identities SET label = $3
WHERE provider = $1 AND provider_subject = $2 AND label IS DISTINCT FROM $3
`, provider, subject, label))
}

// RecordSignIn implements store.AccountStore.
func (d *DB) RecordSignIn(ctx context.Context, userID uuid.UUID, id account.Identity, at time.Time) (store.User, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return store.User{}, mapErr(err)
	}
	defer tx.Rollback(ctx)
	email := strings.ToLower(id.Email)
	tag, err := tx.Exec(ctx, `
UPDATE app.user_identities
SET email = CASE WHEN email = '' OR $4 = '' THEN email ELSE $4 END,
    email_verified = CASE WHEN email = '' OR $4 = '' THEN email_verified ELSE $5 END,
    last_login_at = $6
WHERE user_id = $1::uuid AND provider = $2 AND provider_subject = $3
`, userID.String(), id.Provider, id.Subject, email, id.EmailVerified, at)
	if err != nil {
		return store.User{}, mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.User{}, store.ErrNotFound
	}
	// A row with an identity that is still unproven was made by an older API
	// after a rollback: the provider vouches for its address too.
	user, err := scanUser(tx.QueryRow(ctx, `
UPDATE app.users u
SET name = CASE WHEN $2 <> '' AND u.name_edited_at IS NULL THEN $2 ELSE u.name END,
    avatar_url = CASE WHEN $3 <> '' AND u.avatar_edited_at IS NULL THEN $3 ELSE u.avatar_url END,
    email_verified = u.email_verified OR ($5 AND u.email = $4)
WHERE u.id = $1::uuid
RETURNING `+userCols, userID.String(), id.Name, id.Picture, email, id.EmailVerified))
	if err != nil {
		return store.User{}, err
	}
	// D-8 for users from before orgs who own no project (review B16).
	if err := ensureOrg(ctx, tx, user.ID, user.Name, user.Email, at); err != nil {
		return store.User{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return store.User{}, mapErr(err)
	}
	return user, nil
}

// SweepAccounts implements store.AccountStore.
func (d *DB) SweepAccounts(ctx context.Context, before time.Time) (int, error) {
	tag, err := d.pool.Exec(ctx, `
DELETE FROM app.users u
WHERE NOT u.email_verified AND NOT u.is_owner AND u.created_at < $1
  AND NOT EXISTS (SELECT 1 FROM app.user_identities i WHERE i.user_id = u.id)
`, before)
	if err != nil {
		return 0, mapErr(err)
	}
	return int(tag.RowsAffected()), mapErr(exec(ctx, d.pool, `
DELETE FROM app.account_links WHERE expires_at < $1 OR used_at < $1
`, before))
}

// ListAccountAudit implements store.AccountStore.
func (d *DB) ListAccountAudit(ctx context.Context, userID uuid.UUID, since time.Time, limit int) ([]store.AuditEntry, error) {
	// The LIKE matches the partial index audit_log_account_actor_idx.
	return d.listActorAudit(ctx, `action LIKE 'account.%'`, userID, since, limit)
}

// listActorAudit is one person's own audit rows that match actions, a
// constant condition, newest first.
func (d *DB) listActorAudit(ctx context.Context, actions string, userID uuid.UUID, since time.Time, limit int) ([]store.AuditEntry, error) {
	rows, err := d.pool.Query(ctx, `
SELECT id, at, via, action, decision, error_code, detail
FROM app.audit_log
WHERE actor_user_id = $1::uuid AND `+actions+` AND at >= $2
ORDER BY at DESC, id DESC
LIMIT $3`, userID.String(), since, pageLimit(limit))
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []store.AuditEntry{}
	for rows.Next() {
		var e store.AuditEntry
		var id int64
		var detail []byte
		if err := rows.Scan(&id, &e.At, &e.Via, &e.Action, &e.Decision, &e.ErrorCode, &detail); err != nil {
			return nil, mapErr(err)
		}
		e.ID = strconv.FormatInt(id, 10)
		actor := userID
		e.ActorUserID = &actor
		if detail == nil {
			detail = []byte(`{}`)
		}
		e.Detail = detail
		out = append(out, e)
	}
	return out, mapErr(rows.Err())
}
