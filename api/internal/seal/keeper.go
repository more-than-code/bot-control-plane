package seal

import (
	"bytes"
	"context"
	"errors"
	"sync/atomic"
	"time"

	"filippo.io/age"

	"github.com/more-than-code/bot-control-plane/api/internal/kms"
)

// ErrUnconfirmed: the server has a KMS key and no old key, and its owner has not
// confirmed a recovery key yet, so it can save nothing.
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

// UseRecovery has the values sealed from now on locked to recipient (age1…), the
// recovery key that the server's owner confirmed.
func (k *Keeper) UseRecovery(recipient string) error {
	if k == nil || k.kms == nil {
		return ErrNoKey
	}
	r, err := age.ParseX25519Recipient(recipient)
	if err != nil {
		return errors.New("not a recovery key")
	}
	k.to.Store(&recovery{recipient: r, prefix: prefix(k.kms.Key(), recipient)})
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
	if k.box == nil {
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

// EnvHash is the env_hash of a resolved env.
func (k *Keeper) EnvHash(_ context.Context, env map[string]string) (string, error) {
	if k == nil {
		return "", ErrNoKey
	}
	return k.box.EnvHash(env)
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
