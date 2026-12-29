package account

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	kit "github.com/more-than-code/product-kit/server/account"
)

// A second email with a password, as one more way in to an account that has
// no password (api-v1 v1.112, docs/spec-second-sign-in-email.md).

// AddEmailSignIn asks for a second email on userID's account. The answer is
// the same for every address: the mails go out after it. The account's own
// address is told at once. The refusals are the kit's.
func (s *Service) AddEmailSignIn(ctx context.Context, userID uuid.UUID, email string, p kit.Proof) error {
	req, err := s.live().kit.AddEmailSignIn(ctx, userID.String(), email, p)
	if err != nil {
		return err
	}
	if req.NoticeTo != "" {
		s.notify(ctx, userID, req.NoticeTo, noticeEmailAsked, kit.EmailProvider)
	}
	s.send(ctx, true, func(ctx context.Context) (*letter, error) {
		m, err := req.Later(ctx)
		if m == nil || err != nil {
			return nil, err
		}
		reader := userID
		if m.Kind == kit.MailAddressTaken {
			// It goes to the owner of another account.
			holder, err := s.holder(ctx, m.To)
			if err != nil || holder == nil {
				return nil, err
			}
			if reader, err = uuid.Parse(holder.ID); err != nil {
				return nil, err
			}
		}
		return newLetter(s.mail.Origin, s.language(ctx, reader), *m)
	})
	return nil
}

// InspectEmailSignIn is the address of a link that adds one, without using
// the link up.
func (s *Service) InspectEmailSignIn(ctx context.Context, userID uuid.UUID, tok, ip string) (string, error) {
	return s.live().kit.InspectEmailSignIn(ctx, userID.String(), tok, ip)
}

// ConfirmEmailSignIn adds the link's address, sets the account's password and
// signs out every session but keep, MCP and CLI access included.
func (s *Service) ConfirmEmailSignIn(ctx context.Context, userID, keep uuid.UUID, tok, plain, ip string) error {
	added, err := s.live().kit.ConfirmEmailSignIn(ctx, userID.String(), keep.String(), tok, plain, ip)
	if added != nil {
		// Also when only the password could not be stored: the address is on.
		s.record(ctx, userID, audit.ActionAccountIdentityLinked, map[string]any{
			"provider": kit.EmailProvider, "label": added.Email, "how": addedByMethods, "notice": true,
		})
		// The request took this notice's place in the share.
		s.notify(ctx, userID, added.NoticeTo, noticeEmailAdded, kit.EmailProvider)
	}
	return err
}

// CancelSecondEmail voids the link of a request that waits.
func (s *Service) CancelSecondEmail(ctx context.Context, userID uuid.UUID) error {
	return s.live().kit.CancelEmailChange(ctx, userID.String())
}

// tellReset mails the owner of an account whose password was reset through
// another address than its own. A link to the own address needs no notice.
func (s *Service) tellReset(ctx context.Context, userID uuid.UUID, through string) {
	u, err := s.st.GetUser(context.WithoutCancel(ctx), userID)
	if err != nil {
		s.log.Error("account mail not sent", "step", "lookup")
		return
	}
	if !strings.EqualFold(u.Email, through) && s.noticeShare(ctx, userID, true) {
		s.notify(ctx, userID, u.Email, noticeEmailReset, kit.EmailProvider)
	}
}

// holder is the account that signs in with email, or nil, in the kit's order:
// the one that proved it as its own, the one it was added to, or the one that
// registered it and never confirmed.
func (s *Service) holder(ctx context.Context, email string) (*kit.User, error) {
	own, err := s.users.UserByEmail(ctx, email)
	if err != nil || own != nil && own.Verified {
		return own, err
	}
	added, err := s.users.UserByIdentity(ctx, kit.EmailProvider, email)
	if err != nil || added != nil {
		return added, err
	}
	return own, nil
}
