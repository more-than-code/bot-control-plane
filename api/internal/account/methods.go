package account

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	kit "github.com/more-than-code/product-kit/server/account"
)

// How an identity came to an account, in the detail of its audit row.
const (
	addedAtSignIn  = "sign_in"
	addedByMethods = "methods"
)

// SignInWithIdentity finds, joins or creates the account of a person a
// provider identified. It returns the kit's refusals (kit.ErrSignInFirst,
// kit.ErrIdentityUnverified, kit.ErrIdentityConflict, kit.ErrInvalid), and a
// disabled user is store.ErrUnauthorized.
func (s *Service) SignInWithIdentity(ctx context.Context, id kit.Identity) (store.User, error) {
	out, err := s.live().kit.SignInWithIdentity(ctx, id, true)
	if err != nil {
		return store.User{}, err
	}
	uid, err := uuid.Parse(out.UserID)
	if err != nil {
		return store.User{}, err
	}
	if out.Linked {
		// NoticeTo is empty for an account nobody had confirmed: the person
		// who signed in now is its first owner, so there is no one to tell.
		s.identityAdded(ctx, uid, id, addedAtSignIn, out.NoticeTo)
	}
	if firstOwner := out.Linked && out.NoticeTo == ""; id.Provider == "github" && !firstOwner {
		// GitHub gives a login, not a name: it does not replace the account's
		// name, except one that somebody who never confirmed the address chose.
		id.Name = ""
	}
	u, err := s.st.RecordSignIn(ctx, uid, id, s.now())
	if err != nil {
		return store.User{}, err
	}
	if u.DisabledAt != nil {
		return store.User{}, store.ErrUnauthorized
	}
	if id.Provider == gitHub {
		s.takeUsername(ctx, u, id.Label)
	}
	return u, nil
}

// Methods lists the ways to sign in to userID's account. signedInAt is when
// the session doing the asking was opened.
func (s *Service) Methods(ctx context.Context, userID uuid.UUID, signedInAt time.Time) (*kit.Methods, error) {
	return s.live().kit.Methods(ctx, userID.String(), signedInAt)
}

// ProveOwner checks the proof a change to the ways in needs (D5).
func (s *Service) ProveOwner(ctx context.Context, userID uuid.UUID, p kit.Proof) error {
	return s.live().kit.ProveOwner(ctx, userID.String(), p)
}

// AddIdentity finishes a handshake that adds a method. userID is the user
// signed in on this browser now, uuid.Nil for none, and data the handshake's
// note. The refusals are the kit's.
func (s *Service) AddIdentity(ctx context.Context, userID uuid.UUID, data string, id kit.Identity) error {
	asked := ""
	if userID != uuid.Nil {
		asked = userID.String()
	}
	noticeTo, err := s.live().kit.AddIdentity(ctx, asked, data, id)
	if err != nil || noticeTo == "" {
		return err
	}
	s.identityAdded(ctx, userID, id, addedByMethods, noticeTo)
	return nil
}

// RemoveIdentity takes provider off userID's account after the proof, and
// signs out every session but keep, MCP and CLI access included. It reports
// whether the account had that method.
func (s *Service) RemoveIdentity(ctx context.Context, userID uuid.UUID, provider string, keep uuid.UUID, p kit.Proof) (bool, error) {
	label := ""
	idents, err := s.st.ListIdentities(ctx, userID)
	if err != nil {
		return false, err
	}
	for _, i := range idents {
		if i.Provider == provider {
			label = i.Label
		}
	}
	noticeTo, err := s.live().kit.RemoveIdentity(ctx, userID.String(), provider, keep.String(), p)
	if err != nil || noticeTo == "" {
		return false, err
	}
	s.record(ctx, userID, audit.ActionAccountIdentityRemoved, map[string]any{"provider": provider, "label": label})
	n := noticeRemoved
	if provider == kit.EmailProvider {
		n = noticeEmailRemoved
	}
	if s.noticeShare(ctx, userID, true) {
		s.notify(ctx, userID, noticeTo, n, provider)
	}
	return true, nil
}

// identityAdded audits a new way in, which the bell shows when "notice" is
// true, and mails noticeTo unless it is empty or the day's notices are used up.
func (s *Service) identityAdded(ctx context.Context, userID uuid.UUID, id kit.Identity, how, noticeTo string) {
	label := id.Label
	if label == "" {
		label = id.Email
	}
	s.record(ctx, userID, audit.ActionAccountIdentityLinked, map[string]any{
		"provider": id.Provider, "label": label, "how": how, "notice": noticeTo != "",
	})
	// The kit took an added method's place in the share before it stored it.
	if noticeTo != "" && (how == addedByMethods || s.noticeShare(ctx, userID, false)) {
		s.notify(ctx, userID, noticeTo, noticeAdded, id.Provider)
	}
}

// notify mails the account's owner about a change to the ways in, when the
// server sends email, in the account's language. A flood of other account
// mails must not silence it, so the hour's cap does not hold it back.
func (s *Service) notify(ctx context.Context, userID uuid.UUID, to string, n notice, provider string) {
	if s.mail == nil {
		return
	}
	s.send(ctx, false, func(ctx context.Context) (*letter, error) {
		msg, err := noticeMessage(s.mail.Origin, s.language(ctx, userID), to, n, provider)
		if err != nil {
			return nil, err
		}
		return &letter{Message: msg}, nil
	})
}

// language is the language of the mails to a person. One that cannot be read
// is English: the mail matters more.
func (s *Service) language(ctx context.Context, userID uuid.UUID) string {
	language, err := s.st.UserLanguage(ctx, userID)
	if err != nil {
		s.log.Error("account mail language not read")
	}
	return language
}
