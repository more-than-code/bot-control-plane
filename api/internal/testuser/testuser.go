// Package testuser makes users for tests, the way a Google sign-in does.
// Only tests import it.
package testuser

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/account"
)

// Person is who a Google sign-in says it is.
type Person struct {
	Subject, Email, Name, AvatarURL string
	At                              time.Time
}

// Google returns the user of a Google sign-in, creating the user (with a
// personal org) at the first one. An address that another user holds is
// store.ErrConflict: tests that link accounts go through the account service.
func Google(ctx context.Context, st store.AccountStore, in Person) (store.User, error) {
	in.Email = strings.ToLower(in.Email)
	who := account.Identity{Provider: "google", Subject: in.Subject, Email: in.Email, EmailVerified: true,
		Label: in.Email, Name: in.Name, Picture: in.AvatarURL}
	users := st.Accounts(store.AccountHooks{Now: func() time.Time { return in.At }})
	known, err := users.UserByIdentity(ctx, "google", in.Subject)
	if err != nil {
		return store.User{}, err
	}
	var id string
	if known != nil {
		id = known.ID
	} else {
		created := false
		id, created, err = users.CreateUser(ctx, account.NewUser{
			Email: in.Email, Name: in.Name, Picture: in.AvatarURL, Verified: true,
			Identity: &who,
		})
		if err != nil {
			return store.User{}, err
		}
		if !created {
			return store.User{}, store.ErrConflict
		}
	}
	uid, err := uuid.Parse(id)
	if err != nil {
		return store.User{}, err
	}
	return st.RecordSignIn(ctx, uid, who, in.At)
}
