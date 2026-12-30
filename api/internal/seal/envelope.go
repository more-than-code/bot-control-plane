package seal

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"strings"

	"filippo.io/age"
)

// The new form of a sealed value (docs/spec-keys-in-kms.md, "How a secret is
// stored"). Each value has a small key of its own, made for it and used once.
// The small key stands beside the value, locked twice: by the KMS key and to the
// recovery key. The ciphertext column holds
//
//	format | which KMS key | which recovery key | length, KMS's lock | length, recovery lock | encrypted value
//
// All of it but the last part is the head. The two "which" are the first bytes of
// a SHA-256, so that the database can count the values that are locked for other
// keys than today's. The head is part of what the value is bound to, so a value
// with a changed or exchanged lock does not open.

// EnvelopeVersion is the key version of the new form.
const EnvelopeVersion = 2

const (
	smallKeyLen = 32
	markLen     = 8
	// PrefixLen is the length of the format and the two marks.
	PrefixLen = 1 + 2*markLen
	// maxLock is the longest lock. KMS's is about 185 bytes and age's about
	// 200; the database's checks count on this limit.
	maxLock = 1024
	// MaxEnvelope is what a value can grow by, without its 16-byte tag.
	MaxEnvelope = PrefixLen + 2*(2+maxLock)
	tagLen      = 16
	nonceLen    = 12
)

// Locker locks and opens small keys: *kms.Client.
type Locker interface {
	Encrypt(ctx context.Context, small []byte, about map[string]string) ([]byte, error)
	Decrypt(ctx context.Context, lock []byte, about map[string]string) ([]byte, error)
	// Key names the key.
	Key() string
}

// Sealed is one stored value.
type Sealed struct {
	Nonce, Ciphertext []byte
	KeyVersion        int
}

// Join is v for a column that keeps the nonce in front of the ciphertext.
func (v Sealed) Join() []byte { return append(bytes.Clone(v.Nonce), v.Ciphertext...) }

// Joined is the value that Join made raw of. One that is too short does not open.
func Joined(raw []byte, keyVersion int) Sealed {
	n := min(nonceLen, len(raw))
	return Sealed{Nonce: raw[:n:n], Ciphertext: raw[n:], KeyVersion: keyVersion}
}

// TextPrefix begins a value of the new form that is written as text.
const TextPrefix = "locked:v1:"

// Text is v as text, for a text column or the settings file. Only the new form
// has one.
func (v Sealed) Text() string {
	return TextPrefix + base64.StdEncoding.EncodeToString(v.Join())
}

// ParseText reads what Text wrote. ok is false for any other text.
func ParseText(text string) (v Sealed, ok bool) {
	body, ok := strings.CutPrefix(text, TextPrefix)
	if !ok {
		return Sealed{}, false
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(body)
	return Joined(raw, EnvelopeVersion), err == nil
}

// PlainLen is the length of the value inside, or -1 when it cannot be told.
func (v Sealed) PlainLen() int {
	n := len(v.Ciphertext)
	if v.KeyVersion == EnvelopeVersion {
		h, err := parseHead(v.Ciphertext)
		if err != nil {
			return -1
		}
		n -= len(h.raw)
	}
	return max(n-tagLen, -1)
}

type head struct {
	raw, kms, recovery []byte
}

func mark(name string) []byte {
	sum := sha256.Sum256([]byte(name))
	return sum[:markLen]
}

// prefix is how every value begins that is locked for this pair of keys.
func prefix(key, recipient string) []byte {
	return append(append([]byte{EnvelopeVersion}, mark(key)...), mark(recipient)...)
}

func newHead(prefix, kmsLock, recoveryLock []byte) (head, error) {
	if len(kmsLock) == 0 || len(kmsLock) > maxLock || len(recoveryLock) == 0 || len(recoveryLock) > maxLock {
		return head{}, errEncrypt
	}
	raw := bytes.Clone(prefix)
	for _, lock := range [][]byte{kmsLock, recoveryLock} {
		raw = binary.BigEndian.AppendUint16(raw, uint16(len(lock)))
		raw = append(raw, lock...)
	}
	return head{raw: raw, kms: kmsLock, recovery: recoveryLock}, nil
}

func parseHead(ciphertext []byte) (head, error) {
	var h head
	if len(ciphertext) < PrefixLen || ciphertext[0] != EnvelopeVersion {
		return h, ErrOpen
	}
	rest := ciphertext[PrefixLen:]
	for _, lock := range []*[]byte{&h.kms, &h.recovery} {
		if len(rest) < 2 {
			return h, ErrOpen
		}
		n := int(binary.BigEndian.Uint16(rest))
		if n == 0 || n > maxLock || len(rest) < 2+n {
			return h, ErrOpen
		}
		*lock, rest = rest[2:2+n], rest[2+n:]
	}
	h.raw = ciphertext[:len(ciphertext)-len(rest)]
	return h, nil
}

// bound is what the value is tied to: its record and the whole head. The length
// in front keeps the two apart.
func (h head) bound(ref Ref) []byte {
	out := binary.BigEndian.AppendUint32(nil, uint32(len(ref.Text)))
	return append(append(out, ref.Text...), h.raw...)
}

// about is what AWS binds the lock to and writes in its log.
func (r Ref) about() map[string]string {
	sum := sha256.Sum256([]byte(r.Text))
	return map[string]string{"app": "deploybot", "kind": r.Kind, "owner": r.Owner, "ref": hex.EncodeToString(sum[:])}
}

// lockTo locks a small key to a recovery key.
func lockTo(recipient age.Recipient, small []byte) ([]byte, error) {
	var out bytes.Buffer
	w, err := age.Encrypt(&out, recipient)
	if err != nil {
		return nil, errEncrypt
	}
	if _, err := w.Write(small); err != nil {
		return nil, errEncrypt
	}
	if err := w.Close(); err != nil {
		return nil, errEncrypt
	}
	return out.Bytes(), nil
}

// sealEnvelope seals plain with a new small key, locked for both keys.
func sealEnvelope(ctx context.Context, kms Locker, to *recovery, ref Ref, plain []byte) (Sealed, error) {
	small := make([]byte, smallKeyLen)
	defer clear(small)
	if _, err := io.ReadFull(rand.Reader, small); err != nil {
		return Sealed{}, errEncrypt
	}
	recoveryLock, err := lockTo(to.recipient, small)
	if err != nil {
		return Sealed{}, err
	}
	kmsLock, err := kms.Encrypt(ctx, small, ref.about())
	if err != nil {
		return Sealed{}, err
	}
	h, err := newHead(to.prefix, kmsLock, recoveryLock)
	if err != nil {
		return Sealed{}, err
	}
	nonce, body, err := sealWith(small, h.bound(ref), plain)
	if err != nil {
		return Sealed{}, err
	}
	return Sealed{Nonce: nonce, Ciphertext: append(h.raw, body...), KeyVersion: EnvelopeVersion}, nil
}

// openEnvelope opens v with its small key, which get reads from the head.
func openEnvelope(v Sealed, ref Ref, get func(head) ([]byte, error)) ([]byte, error) {
	h, err := parseHead(v.Ciphertext)
	if err != nil {
		return nil, err
	}
	small, err := get(h)
	if err != nil {
		return nil, err
	}
	defer clear(small)
	if len(small) != smallKeyLen {
		return nil, ErrOpen
	}
	return openWith(small, h.bound(ref), v.Nonce, v.Ciphertext[len(h.raw):])
}

// OpenWithRecovery opens a value of the new form without AWS.
func OpenWithRecovery(key age.Identity, ref Ref, v Sealed) ([]byte, error) {
	if v.KeyVersion != EnvelopeVersion {
		return nil, errors.New("the value is not locked to a recovery key")
	}
	return openEnvelope(v, ref, func(h head) ([]byte, error) {
		r, err := age.Decrypt(bytes.NewReader(h.recovery), key)
		if err != nil {
			return nil, ErrOpen
		}
		small, err := io.ReadAll(io.LimitReader(r, smallKeyLen+1))
		if err != nil {
			return nil, ErrOpen
		}
		return small, nil
	})
}
