package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// missHash is compared when a digest lookup misses so the compare always runs.
var missHash = secret.Hash("deploybot-miss")

func parseID(s string) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.UUID{}, fmt.Errorf("database: bad id")
	}
	return id, nil
}

func parseOptID(s *string) (*uuid.UUID, error) {
	if s == nil {
		return nil, nil
	}
	id, err := parseID(*s)
	if err != nil {
		return nil, err
	}
	return &id, nil
}

func optUUID(id *uuid.UUID) any {
	if id == nil {
		return nil
	}
	return id.String()
}

func pageLimit(limit int) int {
	if limit <= 0 {
		return 50
	}
	return limit
}

func (d *DB) GetUser(ctx context.Context, id uuid.UUID) (store.User, error) {
	return scanUser(d.pool.QueryRow(ctx, `
SELECT `+userCols+`
FROM app.users u
WHERE u.id = $1::uuid
`, id.String()))
}

func (d *DB) UserByEmail(ctx context.Context, email string) (store.User, error) {
	return scanUser(d.pool.QueryRow(ctx, `
SELECT `+userCols+`
FROM app.users u
WHERE u.email = $1 AND u.email_verified
`, email))
}

func scanUser(row pgx.Row) (store.User, error) {
	var u store.User
	var id string
	if err := row.Scan(&id, &u.Email, &u.Name, &u.AvatarURL, &u.DisabledAt, &u.CreatedAt); err != nil {
		return store.User{}, mapErr(err)
	}
	var err error
	if u.ID, err = parseID(id); err != nil {
		return store.User{}, err
	}
	return u, nil
}

func (d *DB) ListIdentities(ctx context.Context, userID uuid.UUID) ([]store.Identity, error) {
	rows, err := d.pool.Query(ctx, `
SELECT id::text, user_id::text, provider, provider_subject, COALESCE(label, email), email, email_verified, created_at, last_login_at
FROM app.user_identities
WHERE user_id = $1::uuid
ORDER BY created_at ASC, id ASC
`, userID.String())
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []store.Identity{}
	for rows.Next() {
		var ident store.Identity
		var id, uid string
		if err := rows.Scan(&id, &uid, &ident.Provider, &ident.ProviderSubject, &ident.Label, &ident.Email, &ident.EmailVerified, &ident.CreatedAt, &ident.LastLoginAt); err != nil {
			return nil, mapErr(err)
		}
		if ident.ID, err = parseID(id); err != nil {
			return nil, err
		}
		if ident.UserID, err = parseID(uid); err != nil {
			return nil, err
		}
		out = append(out, ident)
	}
	if err := rows.Err(); err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

func (d *DB) CreateSession(ctx context.Context, userID uuid.UUID, tokenHash []byte, kind string, expiresAt, at time.Time) (store.Session, error) {
	id := uuid.New()
	var got store.Session
	var idText, userText string
	err := d.pool.QueryRow(ctx, `
INSERT INTO app.sessions (id, user_id, token_hash, kind, created_at, expires_at, last_seen_at)
VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $5)
RETURNING id::text, user_id::text, kind, created_at, expires_at, last_seen_at
`, id.String(), userID.String(), tokenHash, kind, at, expiresAt).Scan(
		&idText, &userText, &got.Kind, &got.CreatedAt, &got.ExpiresAt, &got.LastSeenAt,
	)
	if err != nil {
		return store.Session{}, mapErr(err)
	}
	if got.ID, err = parseID(idText); err != nil {
		return store.Session{}, err
	}
	if got.UserID, err = parseID(userText); err != nil {
		return store.Session{}, err
	}
	return got, nil
}

func (d *DB) GetSession(ctx context.Context, tokenHash []byte, now time.Time) (store.Session, store.User, error) {
	var sess store.Session
	var user store.User
	var sessID, userID, userText string
	var stored []byte
	var audience, clientID, grantText, codeText, projectText *string
	var grantRevoked *time.Time
	err := d.pool.QueryRow(ctx, `
SELECT s.id::text, s.user_id::text, s.kind, s.created_at, s.expires_at, s.last_seen_at, s.token_hash,
       s.audience, s.client_id, s.grant_id::text, s.code_id::text, s.rotated_at, s.project_id::text, g.revoked_at,
       `+userCols+`
FROM app.sessions s
JOIN app.users u ON u.id = s.user_id
LEFT JOIN app.oauth_grants g ON g.id = s.grant_id
WHERE s.token_hash = $1
`, tokenHash).Scan(
		&sessID, &userID, &sess.Kind, &sess.CreatedAt, &sess.ExpiresAt, &sess.LastSeenAt, &stored,
		&audience, &clientID, &grantText, &codeText, &sess.RotatedAt, &projectText, &grantRevoked,
		&userText, &user.Email, &user.Name, &user.AvatarURL, &user.DisabledAt, &user.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		secret.Equal(tokenHash, missHash)
		return store.Session{}, store.User{}, store.ErrUnauthorized
	}
	if err != nil {
		return store.Session{}, store.User{}, mapErr(err)
	}
	match := secret.Equal(tokenHash, stored)
	if sess.ID, err = parseID(sessID); err != nil {
		return store.Session{}, store.User{}, err
	}
	if sess.UserID, err = parseID(userID); err != nil {
		return store.Session{}, store.User{}, err
	}
	if user.ID, err = parseID(userText); err != nil {
		return store.Session{}, store.User{}, err
	}
	if sess.GrantID, err = parseOptID(grantText); err != nil {
		return store.Session{}, store.User{}, err
	}
	if sess.CodeID, err = parseOptID(codeText); err != nil {
		return store.Session{}, store.User{}, err
	}
	if sess.ProjectID, err = parseOptID(projectText); err != nil {
		return store.Session{}, store.User{}, err
	}
	if audience != nil {
		sess.Audience = *audience
	}
	if clientID != nil {
		sess.ClientID = *clientID
	}
	if !match || !now.Before(sess.ExpiresAt) || user.DisabledAt != nil || grantRevoked != nil {
		return store.Session{}, store.User{}, store.ErrUnauthorized
	}
	return sess, user, nil
}

func (d *DB) DeleteSession(ctx context.Context, id uuid.UUID) error {
	if err := exec(ctx, d.pool, `DELETE FROM app.sessions WHERE id = $1::uuid`, id.String()); err != nil {
		return mapErr(err)
	}
	return nil
}

func (d *DB) SessionLives(ctx context.Context, id uuid.UUID, now time.Time) (lives bool, err error) {
	err = d.pool.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM app.sessions s JOIN app.users u ON u.id = s.user_id
    WHERE s.id = $1::uuid AND s.expires_at > $2 AND u.disabled_at IS NULL)`, id.String(), now).Scan(&lives)
	return lives, mapErr(err)
}

func (d *DB) TouchSession(ctx context.Context, id uuid.UUID, at time.Time) error {
	tag, err := d.pool.Exec(ctx, `
UPDATE app.sessions
SET last_seen_at = $2
WHERE id = $1::uuid AND last_seen_at <= $2 - interval '1 minute'
`, id.String(), at)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() > 0 {
		return nil
	}
	var exists bool
	if err := d.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM app.sessions WHERE id = $1::uuid)`, id.String()).Scan(&exists); err != nil {
		return mapErr(err)
	}
	if !exists {
		return store.ErrNotFound
	}
	return nil
}
