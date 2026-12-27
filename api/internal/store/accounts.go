package store

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/product-kit/server/account"
)

// AccountHooks is what the kit's account.Store cannot say or be told.
type AccountHooks struct {
	// Now is the time a personal org created by a step gets; nil is time.Now.
	Now func() time.Time
	// Verified runs after the commit of a step that turned an existing
	// account from unproven to proven. Nil is allowed.
	Verified func(ctx context.Context, userID uuid.UUID)
}

// AccountStore is what email sign-in and the provider sign-ins need (api-v1
// v1.84 and v1.97, migrations 0051 and 0060).
type AccountStore interface {
	// Accounts is the kit's account.Store over the same users, sessions and
	// app.account_links. Beyond the kit's rules: a step that makes an account
	// proven creates its personal org (D-8) when it is in none, and
	// ResetPassword, UnlinkIdentity and a ChangePassword that signs the others
	// out also delete the user's OAuth grants,
	// codes and requests and the device codes they approved that are not
	// redeemed yet.
	Accounts(h AccountHooks) account.Store
	// RecordSignIn stores what a provider said at a sign-in with id, at at, on
	// the user's identity (time, and address unless it holds none, see
	// Identity.Email) and the user (name, picture), creates a personal org
	// when the user is in none, and returns the user. It never changes
	// users.email; an unproven account whose address is the one the provider
	// verified becomes proven (an older API makes such rows after a
	// rollback). No such identity is ErrNotFound.
	RecordSignIn(ctx context.Context, userID uuid.UUID, id account.Identity, at time.Time) (User, error)
	// SweepAccounts deletes the accounts created before before that were
	// never proven and have no identity, with their links, and every link
	// that was used or expired before before. It returns the accounts deleted.
	SweepAccounts(ctx context.Context, before time.Time) (int, error)
	// ListAccountAudit is the user's own audit rows whose action starts with
	// "account." at or after since, newest first, at most limit.
	ListAccountAudit(ctx context.Context, userID uuid.UUID, since time.Time, limit int) ([]AuditEntry, error)
}

// LinkedIdentities is what the kit's list of sign-in methods holds of rows.
func LinkedIdentities(rows []Identity) []account.LinkedIdentity {
	out := make([]account.LinkedIdentity, len(rows))
	for i, r := range rows {
		out[i] = account.LinkedIdentity{Provider: r.Provider, Label: r.Label}
	}
	return out
}
