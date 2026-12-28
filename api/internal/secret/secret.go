// Package secret mints high-entropy tokens and compares only their SHA-256.
// Plaintext tokens are never stored. Token minting, hashing and comparison
// come from product-kit's token package; this package is a thin wrapper so
// its callers keep their imports. NewUserCode is Deploybot's own.
package secret

import (
	"crypto/rand"
	"crypto/sha512"

	"github.com/more-than-code/product-kit/server/token"
)

// NewToken returns a 32-byte token as unpadded base64url (43 characters)
// and the SHA-256 of that string. The error is always nil: crypto/rand
// never fails since Go 1.24. It stays so callers need not change.
func NewToken() (plain string, hash []byte, err error) {
	plain, hash = token.NewHashed("")
	return plain, hash, nil
}

// Hash is the SHA-256 of the plaintext token string the client presents.
func Hash(plain string) []byte { return token.Hash(plain) }

// ProjectViewHash is the stored digest of a project_view token (oauth-v1 v1.7).
// It is another hash function than Hash on purpose: no bearer, cookie or form
// value a client can send has this as its SHA-256, so every lookup by Hash,
// also in an older server, finds nothing.
func ProjectViewHash(plain string) []byte {
	sum := sha512.Sum512_256([]byte("project_view:" + plain))
	return sum[:]
}

// Equal compares two digests in constant time. Empty values and length
// mismatches fail.
func Equal(a, b []byte) bool { return token.Equal(a, b) }

// UserCodeAlphabet is the device-flow alphabet from the REST contract.
const UserCodeAlphabet = "BCDFGHJKLMNPQRSTVWXZ"

// NewUserCode returns an 8-character code from UserCodeAlphabet, displayed
// as XXXX-XXXX. Selection uses rejection sampling so the modulo is unbiased.
func NewUserCode() (string, error) {
	const alphabet = UserCodeAlphabet
	out := make([]byte, 8)
	buf := make([]byte, 1)
	// 20 * 12 = 240. Bytes in [240, 255] are discarded.
	const limit = 240
	for i := 0; i < len(out); {
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		if int(buf[0]) >= limit {
			continue
		}
		out[i] = alphabet[int(buf[0])%len(alphabet)]
		i++
	}
	return string(out[:4]) + "-" + string(out[4:]), nil
}
