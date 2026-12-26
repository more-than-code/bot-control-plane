package memstore

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/account"
)

// accountSecret is what app.users holds beside store.User (migration 0051).
type accountSecret struct {
	passwordHash string
	verified     bool
}

// accountLinkRec is a row of app.account_links, keyed by hashKey(token hash).
type accountLinkRec struct {
	account.NewLink
	usedAt *time.Time
}

// accountStore is the kit's account.Store over Mem (api-v1 v1.84).
type accountStore struct {
	m *Mem
	h store.AccountHooks
}

var _ account.Store = accountStore{}

// Accounts implements store.AccountStore.
func (m *Mem) Accounts(h store.AccountHooks) account.Store {
	if h.Now == nil {
		h.Now = func() time.Time { return time.Now().UTC() }
	}
	return accountStore{m: m, h: h}
}

func (m *Mem) accountUserLocked(id uuid.UUID) *account.User {
	u, ok := m.users[id]
	if !ok {
		return nil
	}
	sec := m.secrets[id]
	return &account.User{ID: id.String(), Email: u.Email, PasswordHash: sec.passwordHash, Verified: sec.verified}
}

func (a accountStore) UserByEmail(_ context.Context, email string) (*account.User, error) {
	a.m.mu.Lock()
	defer a.m.mu.Unlock()
	id, ok := a.m.byEmail[email]
	if !ok {
		return nil, nil
	}
	return a.m.accountUserLocked(id), nil
}

func (a accountStore) UserByID(_ context.Context, id string) (*account.User, error) {
	uid, err := uuid.Parse(id)
	if err != nil {
		return nil, store.ErrInvalid
	}
	a.m.mu.Lock()
	defer a.m.mu.Unlock()
	return a.m.accountUserLocked(uid), nil
}

func (a accountStore) UserByIdentity(_ context.Context, provider, subject string) (*account.User, error) {
	a.m.mu.Lock()
	defer a.m.mu.Unlock()
	id, ok := a.m.bySubject[subjectKey(provider, subject)]
	if !ok {
		return nil, nil
	}
	return a.m.accountUserLocked(a.m.idents[id].UserID), nil
}

func (a accountStore) CreateUser(_ context.Context, n account.NewUser) (string, bool, error) {
	m := a.m
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, taken := m.byEmail[n.Email]; taken {
		return "", false, nil
	}
	if n.Identity != nil {
		if _, taken := m.bySubject[subjectKey(n.Identity.Provider, n.Identity.Subject)]; taken {
			return "", false, nil
		}
	}
	at := a.h.Now()
	u := store.User{ID: uuid.New(), Email: n.Email, Name: n.Name, AvatarURL: n.Picture, CreatedAt: at}
	m.users[u.ID] = u
	m.byEmail[u.Email] = u.ID
	m.secrets[u.ID] = accountSecret{passwordHash: n.PasswordHash, verified: n.Verified}
	if n.Identity != nil {
		m.addIdentityLocked(u.ID, n.Identity.Provider, n.Identity.Subject, n.Email, at)
	}
	if n.Verified {
		if err := m.ensureOrgLocked(u.ID, at); err != nil {
			return "", false, err
		}
	}
	return u.ID.String(), true, nil
}

func (m *Mem) addIdentityLocked(userID uuid.UUID, provider, subject, email string, at time.Time) {
	ident := store.Identity{
		ID: uuid.New(), UserID: userID, Provider: provider, ProviderSubject: subject,
		Email: email, EmailVerified: true, CreatedAt: at, LastLoginAt: at,
	}
	m.idents[ident.ID] = ident
	m.bySubject[subjectKey(provider, subject)] = ident.ID
}

// ensureOrgLocked gives the user a personal org when they are in none (D-8).
func (m *Mem) ensureOrgLocked(userID uuid.UUID, at time.Time) error {
	if m.inAnyOrgLocked(userID) {
		return nil
	}
	u := m.users[userID]
	_, err := m.createOrgLocked(userID, store.PersonalOrgName(u.Name, u.Email), store.PersonalOrgSlug(userID), "", at)
	return err
}

func (a accountStore) IssueLink(_ context.Context, l account.NewLink) error {
	m := a.m
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, dup := m.accountLinks[hashKey(l.TokenHash)]; dup {
		return store.ErrConflict
	}
	if l.Purpose != account.PurposeVerify {
		m.voidLinksLocked(l.UserID, l.Purpose)
	}
	l.TokenHash = cloneBytes(l.TokenHash)
	if l.Pending != nil {
		p := *l.Pending
		l.Pending = &p
	}
	m.accountLinks[hashKey(l.TokenHash)] = accountLinkRec{NewLink: l}
	return nil
}

func (m *Mem) voidLinksLocked(userID string, purposes ...account.Purpose) {
	for key, l := range m.accountLinks {
		if l.UserID == userID && l.usedAt == nil && (len(purposes) == 0 || slices.Contains(purposes, l.Purpose)) {
			delete(m.accountLinks, key)
		}
	}
}

// liveLinkLocked is the unused, unexpired link of one of purposes.
func (m *Mem) liveLinkLocked(hash []byte, purposes []account.Purpose, now time.Time) (accountLinkRec, bool) {
	l, ok := m.accountLinks[hashKey(hash)]
	return l, ok && l.usedAt == nil && l.ExpiresAt.After(now) && slices.Contains(purposes, l.Purpose)
}

func linkOut(l accountLinkRec) *account.Link {
	out := &account.Link{UserID: l.UserID, Purpose: l.Purpose, Email: l.Email}
	if l.Pending != nil {
		p := *l.Pending
		out.Pending = &p
	}
	return out
}

func (a accountStore) ConsumeLink(_ context.Context, hash []byte, purposes []account.Purpose, now time.Time) (*account.Link, error) {
	a.m.mu.Lock()
	defer a.m.mu.Unlock()
	l, ok := a.m.liveLinkLocked(hash, purposes, now)
	if !ok {
		return nil, nil
	}
	l.usedAt = &now
	a.m.accountLinks[hashKey(hash)] = l
	return linkOut(l), nil
}

func (a accountStore) PeekLink(_ context.Context, hash []byte, purpose account.Purpose, now time.Time) (*account.Link, error) {
	a.m.mu.Lock()
	defer a.m.mu.Unlock()
	l, ok := a.m.liveLinkLocked(hash, []account.Purpose{purpose}, now)
	if !ok {
		return nil, nil
	}
	return linkOut(l), nil
}

func (a accountStore) VoidLinks(_ context.Context, userID string, purposes ...account.Purpose) error {
	a.m.mu.Lock()
	defer a.m.mu.Unlock()
	a.m.voidLinksLocked(userID, purposes...)
	return nil
}

func (m *Mem) deleteSessionsLocked(userID uuid.UUID, keep string) int {
	n := 0
	for id, rec := range m.sessions {
		if rec.UserID != userID || id.String() == keep {
			continue
		}
		delete(m.sessionByHash, hashKey(rec.hash))
		delete(m.sessions, id)
		n++
	}
	return n
}

// step runs fn under the lock on an existing user. When fn returns true and
// the account was unproven, the step has just proven it: the personal org is
// created and the hook runs after the lock is released.
func (a accountStore) step(ctx context.Context, userID string, fn func(u *store.User, sec *accountSecret) bool) (bool, error) {
	id, err := uuid.Parse(userID)
	if err != nil {
		return false, store.ErrInvalid
	}
	proven, ok, err := func() (bool, bool, error) {
		a.m.mu.Lock()
		defer a.m.mu.Unlock()
		u, found := a.m.users[id]
		if !found {
			return false, false, nil
		}
		sec := a.m.secrets[id]
		was, oldEmail := sec.verified, u.Email
		if !fn(&u, &sec) {
			return false, false, nil
		}
		delete(a.m.byEmail, oldEmail)
		a.m.users[id], a.m.secrets[id], a.m.byEmail[u.Email] = u, sec, id
		if was {
			return false, true, nil
		}
		return true, true, a.m.ensureOrgLocked(id, a.h.Now())
	}()
	if err != nil {
		return false, err
	}
	if proven && a.h.Verified != nil {
		a.h.Verified(ctx, id)
	}
	return ok, nil
}

func (a accountStore) ConfirmRegistration(ctx context.Context, userID, email string, pending *account.Pending) (bool, error) {
	return a.step(ctx, userID, func(u *store.User, sec *accountSecret) bool {
		if sec.verified || u.Email != email {
			return false
		}
		*sec = accountSecret{verified: true}
		if pending != nil {
			sec.passwordHash, u.Name = pending.PasswordHash, pending.Name
		}
		a.m.voidLinksLocked(userID, account.PurposeVerify)
		a.m.deleteSessionsLocked(u.ID, "")
		return true
	})
}

func (a accountStore) ConfirmEmailChange(ctx context.Context, userID, newEmail, keepSessionID string) (account.EmailChange, error) {
	taken := false
	ok, err := a.step(ctx, userID, func(u *store.User, sec *accountSecret) bool {
		if holder, held := a.m.byEmail[newEmail]; held && holder != u.ID {
			if a.m.secrets[holder].verified || holder == a.m.serverOwner {
				taken = true
				return false
			}
			a.m.deleteAccountLocked(holder)
		}
		u.Email, sec.verified = newEmail, true
		a.m.voidLinksLocked(userID, account.PurposeChangeEmail, account.PurposeVerify)
		a.m.deleteSessionsLocked(u.ID, keepSessionID)
		return true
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

// deleteAccountLocked deletes an unproven account, which nothing but its
// links refers to.
func (m *Mem) deleteAccountLocked(id uuid.UUID) {
	delete(m.byEmail, m.users[id].Email)
	delete(m.users, id)
	delete(m.secrets, id)
	for key, l := range m.accountLinks {
		if l.UserID == id.String() {
			delete(m.accountLinks, key)
		}
	}
}

func (a accountStore) ResetPassword(ctx context.Context, userID, email, passwordHash string) (bool, error) {
	return a.step(ctx, userID, func(u *store.User, sec *accountSecret) bool {
		if u.Email != email {
			return false
		}
		*sec = accountSecret{passwordHash: passwordHash, verified: true}
		m := a.m
		for id, g := range m.oauthGrants {
			if g.UserID == u.ID {
				delete(m.oauthGrants, id)
			}
		}
		for id, c := range m.oauthCodes {
			if c.UserID == u.ID {
				delete(m.codeByHash, hashKey(c.hash))
				delete(m.oauthCodes, id)
			}
		}
		for id, r := range m.oauthRequests {
			if r.UserID != nil && *r.UserID == u.ID {
				delete(m.oauthRequests, id)
			}
		}
		for id, d := range m.devices {
			if d.ApprovedBy != nil && *d.ApprovedBy == u.ID && d.ConsumedAt == nil {
				delete(m.deviceByHash, hashKey(d.Hash))
				delete(m.deviceByCode, d.UserCode)
				delete(m.devices, id)
			}
		}
		m.deleteSessionsLocked(u.ID, "")
		m.voidLinksLocked(userID)
		return true
	})
}

func (a accountStore) ChangePassword(_ context.Context, userID, passwordHash, keepSessionID string, signOutOthers bool) (int, error) {
	id, err := uuid.Parse(userID)
	if err != nil {
		return 0, store.ErrInvalid
	}
	a.m.mu.Lock()
	defer a.m.mu.Unlock()
	sec, ok := a.m.secrets[id]
	if !ok {
		return 0, store.ErrNotFound
	}
	sec.passwordHash = passwordHash
	a.m.secrets[id] = sec
	a.m.voidLinksLocked(userID, account.PurposeReset)
	if !signOutOthers {
		return 0, nil
	}
	return a.m.deleteSessionsLocked(id, keepSessionID), nil
}

func (a accountStore) LinkIdentity(ctx context.Context, userID, provider, subject string) (account.IdentityLink, error) {
	conflict := false
	ok, err := a.step(ctx, userID, func(u *store.User, sec *accountSecret) bool {
		m := a.m
		if id, known := m.bySubject[subjectKey(provider, subject)]; known {
			if conflict = m.idents[id].UserID != u.ID; conflict {
				return false
			}
		} else {
			for _, ident := range m.idents {
				if ident.UserID == u.ID && ident.Provider == provider {
					conflict = true
					return false
				}
			}
			m.addIdentityLocked(u.ID, provider, subject, u.Email, a.h.Now())
		}
		if !sec.verified {
			*sec = accountSecret{verified: true}
			m.voidLinksLocked(userID)
			m.deleteSessionsLocked(u.ID, "")
		}
		return true
	})
	switch {
	case err != nil:
		return account.IdentityConflict, err
	case conflict:
		return account.IdentityConflict, nil
	case !ok:
		return account.IdentityConflict, store.ErrNotFound
	}
	return account.IdentityLinked, nil
}

// RecordGoogleSignIn implements store.AccountStore.
func (m *Mem) RecordGoogleSignIn(_ context.Context, userID uuid.UUID, in store.GoogleSignIn) (store.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.bySubject[subjectKey("google", in.Subject)]
	if !ok || m.idents[id].UserID != userID {
		return store.User{}, store.ErrNotFound
	}
	ident := m.idents[id]
	ident.Email, ident.EmailVerified, ident.LastLoginAt = strings.ToLower(in.Email), true, in.At
	m.idents[id] = ident
	user := m.users[userID]
	if in.Name != "" {
		user.Name = in.Name
	}
	if in.AvatarURL != "" {
		user.AvatarURL = in.AvatarURL
	}
	m.users[userID] = user
	if sec := m.secrets[userID]; user.Email == ident.Email {
		sec.verified = true
		m.secrets[userID] = sec
	}
	// D-8 for users from before orgs who own no project (review B16).
	return user, m.ensureOrgLocked(userID, in.At)
}

// SweepAccounts implements store.AccountStore.
func (m *Mem) SweepAccounts(_ context.Context, before time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	linked := map[uuid.UUID]bool{}
	for _, ident := range m.idents {
		linked[ident.UserID] = true
	}
	n := 0
	for id, u := range m.users {
		if !m.secrets[id].verified && !linked[id] && id != m.serverOwner && u.CreatedAt.Before(before) {
			m.deleteAccountLocked(id)
			n++
		}
	}
	for key, l := range m.accountLinks {
		if l.ExpiresAt.Before(before) || (l.usedAt != nil && l.usedAt.Before(before)) {
			delete(m.accountLinks, key)
		}
	}
	return n, nil
}

// ListAccountAudit implements store.AccountStore.
func (m *Mem) ListAccountAudit(_ context.Context, userID uuid.UUID, since time.Time, limit int) ([]store.AuditEntry, error) {
	items, _, err := m.listAudit(func(a store.AuditEntry) bool {
		return a.ActorUserID != nil && *a.ActorUserID == userID &&
			strings.HasPrefix(a.Action, "account.") && !a.At.Before(since)
	}, limit, nil)
	return items, err
}
