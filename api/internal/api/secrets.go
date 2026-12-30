package api

import (
	"context"
	"errors"

	"github.com/more-than-code/bot-control-plane/api/internal/kms"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
)

// What sealing and opening answer (docs/spec-keys-in-kms.md, "Errors"). A
// reason of the server's keys says nothing about the value; errDecrypt says that
// the value itself does not open.
var (
	errSecretsKey = seal.ErrNoKey
	errDecrypt    = seal.ErrOpen
)

// In these texts a comma or a semicolon follows the word "secrets": masking reads
// a word after it as a value (ingest.RedactCmdline).
const (
	msgKeysUnreachable = "AWS does not answer, so Deploybot can't open or save secrets; try again in a minute"
	msgKeysRefused     = "AWS doesn't let Deploybot open or save secrets; its key is switched off or its login was revoked, so tell the owner of this Deploybot server"
	msgKeysUnconfirmed = "this server can't save secrets, because no recovery key is confirmed yet; its owner confirms one on Server settings"
)

// keysDown is what a person reads (code "unavailable") when the server's keys
// are why err happened, or "".
func keysDown(err error) string {
	switch {
	case errors.Is(err, errSecretsKey):
		return errSecretsKey.Error()
	case errors.Is(err, kms.ErrUnreachable):
		return msgKeysUnreachable
	case errors.Is(err, kms.ErrRefused):
		return msgKeysRefused
	case errors.Is(err, seal.ErrUnconfirmed):
		return msgKeysUnconfirmed
	}
	return ""
}

// logKeysDown is the server's log line for a keysDown error.
func (s *Server) logKeysDown(err error) {
	if errors.Is(err, errSecretsKey) {
		s.logger().Error("no encryption key configured (BOT_SECRETS_KEY_FILE)")
		return
	}
	s.logger().Error("the key service is not available", "reason", keysDown(err))
}

// notOpened reports whether err says that a saved secret was not opened, for
// either reason, so that masking misses it.
func notOpened(err error) bool { return errors.Is(err, errDecrypt) || keysDown(err) != "" }

// worse is the one of two failures of masking that counts: the server's keys
// come before a value that does not open.
func worse(a, b error) error {
	if a == nil || keysDown(a) == "" && keysDown(b) != "" {
		return b
	}
	return a
}

// openText opens a saved value that is a text.
func (s *Server) openText(ctx context.Context, ref seal.Ref, nonce, ciphertext []byte, version int) (string, error) {
	plain, err := s.Secrets.Open(ctx, ref, seal.Sealed{Nonce: nonce, Ciphertext: ciphertext, KeyVersion: version})
	return string(plain), err
}
