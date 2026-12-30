package seal

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync/atomic"
	"time"

	"filippo.io/age"

	"github.com/more-than-code/bot-control-plane/api/internal/kms"
)

// ErrUnconfirmed: the server has a KMS key, may not write the old form, and no
// recovery key is confirmed, so it can save nothing.
var ErrUnconfirmed = errors.New("no recovery key is confirmed")

// ErrOtherKey: the value was locked with another KMS key than the server's.
var ErrOtherKey = errors.New("the value is locked with another KMS key")

// Keeper seals and opens the server's stored values. A nil Keeper is a server
// without any key. Safe for concurrent use.
type Keeper struct {
	box    *Box   // the old form's key, or nil
	kms    Locker // the new form's key, or nil
	memory *memory
	// to is the recovery key in use. Without one nothing is written in the new
	// form.
	to atomic.Pointer[recovery]
	// envHash is the locked key of EnvHash. Without one the key comes from box.
	envHash atomic.Pointer[Sealed]
	// newOnly: nothing is written in the old form any more.
	newOnly atomic.Bool
}

type recovery struct {
	recipient age.Recipient
	prefix    []byte
}

// NewKeeper is the keeper of a server with an old key, a KMS key or both, and
// nil for one with neither. keep is how long an opened small key stays in memory.
func NewKeeper(box *Box, kms Locker, keep time.Duration) *Keeper {
	if box == nil && kms == nil {
		return nil
	}
	return &Keeper{box: box, kms: kms, memory: newMemory(keep)}
}

// NewFormOnly has the keeper refuse to seal while no recovery key is in use, also
// with an old key: some values are in the new form already.
func (k *Keeper) NewFormOnly() { k.newOnly.Store(true) }

// OldFormAllowed reports whether a value may still be written in an old form.
func (k *Keeper) OldFormAllowed() bool {
	return k == nil || k.to.Load() == nil && !k.newOnly.Load()
}

// UseRecovery has the values sealed from now on locked to recipient (age1…), the
// recovery key that the server's owner confirmed.
func (k *Keeper) UseRecovery(recipient string) error {
	to, err := k.recovery(recipient)
	if err != nil {
		return err
	}
	k.to.Store(to)
	return nil
}

func (k *Keeper) recovery(recipient string) (*recovery, error) {
	if k == nil || k.kms == nil {
		return nil, ErrNoKey
	}
	r, err := age.ParseX25519Recipient(recipient)
	if err != nil {
		return nil, errors.New("not a recovery key")
	}
	return &recovery{recipient: r, prefix: prefix(k.kms.Key(), recipient)}, nil
}

// SealTo seals plain in the new form, locked to recipient instead of the
// recovery key in use.
func (k *Keeper) SealTo(ctx context.Context, recipient string, ref Ref, plain []byte) (Sealed, error) {
	to, err := k.recovery(recipient)
	if err != nil {
		return Sealed{}, err
	}
	return sealEnvelope(ctx, k.kms, to, ref, plain)
}

// HasKMS reports whether the keeper has a KMS key.
func (k *Keeper) HasKMS() bool { return k != nil && k.kms != nil }

// Mark is how every ciphertext begins that is locked for the keys in use, or nil
// while nothing is written in the new form.
func (k *Keeper) Mark() []byte {
	if k == nil {
		return nil
	}
	if to := k.to.Load(); to != nil {
		return bytes.Clone(to.prefix)
	}
	return nil
}

// Seal seals plain for one record: in the new form when the server is set up for
// it, and in the old one before that.
func (k *Keeper) Seal(ctx context.Context, ref Ref, plain []byte) (Sealed, error) {
	if k == nil {
		return Sealed{}, ErrNoKey
	}
	if to := k.to.Load(); to != nil {
		return sealEnvelope(ctx, k.kms, to, ref, plain)
	}
	if k.box == nil || !k.OldFormAllowed() {
		return Sealed{}, ErrUnconfirmed
	}
	nonce, ciphertext, err := k.box.Seal(ref, plain)
	if err != nil {
		return Sealed{}, err
	}
	return Sealed{Nonce: nonce, Ciphertext: ciphertext, KeyVersion: KeyVersion}, nil
}

// Open opens a value of either form. Its error is kms.ErrUnreachable or
// kms.ErrRefused when AWS is the reason, ErrOtherKey when the server has another
// KMS key now, and otherwise says that the value does not open.
func (k *Keeper) Open(ctx context.Context, ref Ref, v Sealed) ([]byte, error) {
	switch {
	case k == nil:
		return nil, ErrNoKey
	case v.KeyVersion != EnvelopeVersion:
		return k.box.Open(ref, v.Nonce, v.Ciphertext)
	case k.kms == nil:
		return nil, ErrNoKey
	}
	return openEnvelope(v, ref, func(h head) ([]byte, error) {
		if !bytes.HasPrefix(h.raw[1:], mark(k.kms.Key())) {
			return nil, ErrOtherKey
		}
		id := memoryID(h.kms, ref)
		if small, ok := k.memory.get(id); ok {
			return small, nil
		}
		small, err := k.kms.Decrypt(ctx, h.kms, ref.about())
		if errors.Is(err, kms.ErrLock) {
			return nil, ErrOpen
		}
		if err != nil {
			return nil, err
		}
		k.memory.put(id, small)
		return small, nil
	})
}

// Current reports whether v is in the form and for the keys that Seal uses now.
func (k *Keeper) Current(v Sealed) bool {
	to := k.to.Load()
	if to == nil {
		return v.KeyVersion == KeyVersion
	}
	return v.KeyVersion == EnvelopeVersion && bytes.HasPrefix(v.Ciphertext, to.prefix)
}

// EnvHashKeyLen is the length of the key of EnvHash.
const EnvHashKeyLen = sha256.Size

// EnvHashKeyName is the record of that key among the server's settings.
const EnvHashKeyName = "internal.env-hash-key"

var envHashRef = ServerSettingAAD(EnvHashKeyName)

// SealEnvHashKey is the key that EnvHash uses now, sealed for recipient: the one
// of the old key, so that no hash changes, or a new one without an old key.
func (k *Keeper) SealEnvHashKey(ctx context.Context, recipient string) (Sealed, error) {
	key := make([]byte, EnvHashKeyLen)
	if _, err := rand.Read(key); err != nil {
		return Sealed{}, errEncrypt
	}
	if k != nil && k.box != nil {
		var err error
		if key, err = k.box.envHashKey(); err != nil {
			return Sealed{}, err
		}
	}
	defer clear(key)
	return k.SealTo(ctx, recipient, envHashRef, key)
}

// UseEnvHashKey has EnvHash open its key from v.
func (k *Keeper) UseEnvHashKey(v Sealed) { k.envHash.Store(&v) }

// EnvHash is the env_hash of a resolved env.
func (k *Keeper) EnvHash(ctx context.Context, env map[string]string) (string, error) {
	if k == nil {
		return "", ErrNoKey
	}
	v := k.envHash.Load()
	switch {
	case v == nil && k.box == nil:
		return "", ErrUnconfirmed
	case v == nil:
		return k.box.EnvHash(env)
	}
	key, err := k.Open(ctx, envHashRef, *v)
	if err != nil {
		return "", err
	}
	defer clear(key)
	if len(key) != EnvHashKeyLen {
		return "", ErrOpen
	}
	return envHash(key, env), nil
}

// Fingerprint names a recovery key by its public half: the first 32 digits of
// its SHA-256, in groups of four.
func Fingerprint(recipient string) string {
	sum := sha256.Sum256([]byte(recipient))
	text := hex.EncodeToString(sum[:16])
	var groups []string
	for ; text != ""; text = text[4:] {
		groups = append(groups, text[:4])
	}
	return strings.Join(groups, " ")
}

// checkRef is the record of the value that Check locks and opens.
var checkRef = Ref{Text: "start-check", Kind: "check", Owner: ownerServer}

// Check has KMS lock and open a test value. A server without a KMS key passes.
func (k *Keeper) Check(ctx context.Context) error {
	if k == nil || k.kms == nil {
		return nil
	}
	want := []byte("deploybot start check")
	lock, err := k.kms.Encrypt(ctx, want, checkRef.about())
	if err != nil {
		return err
	}
	got, err := k.kms.Decrypt(ctx, lock, checkRef.about())
	if err != nil {
		return err
	}
	if !bytes.Equal(got, want) {
		return ErrOpen
	}
	return nil
}
