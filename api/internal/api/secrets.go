package api

import (
	"context"
	"errors"

	"github.com/more-than-code/bot-control-plane/api/internal/agentws"
	"github.com/more-than-code/bot-control-plane/api/internal/kms"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// What sealing and opening answer (docs/spec-keys-in-kms.md, "Errors"). A
// reason of the server's keys says nothing about the value; errDecrypt says that
// the value itself does not open.
var (
	errSecretsKey = seal.ErrNoKey
	errDecrypt    = seal.ErrOpen
	// errGone: an entry names a saved value that is no longer there. Masking
	// can't take it out, and nothing is wrong with the values that are there.
	errGone = errors.New("a saved value is gone")
	// errNotRead: the database gave no answer, so nothing is known of the value.
	errNotRead = errors.New("a saved value was not read")
	// errNoneOpens: values are there and none opens, so the server has another key.
	errNoneOpens = errors.New("no saved value opens")
)

// In these texts a comma or a semicolon follows the word "secrets": masking reads
// a word after it as a value (ingest.RedactCmdline).
const (
	msgKeysUnreachable = "AWS does not answer, so Deploybot can't open or save secrets; try again in a minute"
	msgKeysRefused     = "AWS doesn't let Deploybot open or save secrets; its key is switched off or its login was revoked, so tell the owner of this Deploybot server"
	msgKeysOther       = "a saved value of this app was locked with another AWS key than the one this server has now, so tell the owner of this Deploybot server"
	msgKeysNoneOpens   = "none of the saved values opens with the keys of this server, so tell the owner of this Deploybot server"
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
	case errors.Is(err, seal.ErrOtherKey):
		return msgKeysOther
	case errors.Is(err, errNoneOpens):
		return msgKeysNoneOpens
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

// notOpened reports whether err says that a saved secret that is there was not
// opened, for either reason, so that masking misses it.
func notOpened(err error) bool {
	return errors.Is(err, errDecrypt) && !errors.Is(err, errGone) || keysDown(err) != ""
}

// msgLogHidden is why a person gets no log: a value that masking needs does not
// open.
const msgLogHidden = "a saved value of this app can't be opened, so its log stays hidden; save the app's values, files and registry login again, then deploy"

// msgLogNotRead is the same for values that the database did not give.
const msgLogNotRead = "the saved values of this app can't be read right now, so its log stays hidden; try again in a minute"

// unread is err as a failure of masking: nil for something that is not there, and
// errDecrypt with errNotRead when the value could not be read at all.
func unread(err error) error {
	switch {
	case err == nil || errors.Is(err, store.ErrNotFound):
		return nil
	case notOpened(err):
		return err
	}
	return errors.Join(errDecrypt, errNotRead)
}

// worse is the one of two failures of masking that counts: the server's keys
// come before a value that does not open, and that before one that is gone.
func worse(a, b error) error {
	rank := func(err error) int {
		switch {
		case err == nil:
			return 0
		case errors.Is(err, errGone):
			return 1
		case keysDown(err) == "":
			return 2
		}
		return 3
	}
	if rank(b) > rank(a) {
		return b
	}
	return a
}

// logRefusal is the answer to a person who asks for a log that can't be masked.
func (s *Server) logRefusal(failed error) error {
	if keysDown(failed) != "" {
		s.logKeysDown(failed)
		return &agentws.CallError{Code: "unavailable", Msg: keysDown(failed)}
	}
	if errors.Is(failed, errNotRead) {
		return &agentws.CallError{Code: "error", Msg: msgLogNotRead}
	}
	return &agentws.CallError{Code: "error", Msg: msgLogHidden}
}

// openText opens a saved value that is a text.
func (s *Server) openText(ctx context.Context, ref seal.Ref, nonce, ciphertext []byte, version int) (string, error) {
	plain, err := s.Secrets.Open(ctx, ref, seal.Sealed{Nonce: nonce, Ciphertext: ciphertext, KeyVersion: version})
	return string(plain), err
}
