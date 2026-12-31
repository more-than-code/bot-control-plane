package api

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	kitseal "github.com/more-than-code/product-kit/server/seal"
)

// feedbackLock seals the connection to Defect Drainer for the kit
// (connect.Lock): in the new form when the server writes it, and with the seal
// key before that. It opens both.
type feedbackLock struct {
	box  *kitseal.Box // the seal key, or nil
	keys *seal.Keeper
}

// boundSecret is what the new form holds: the secret with what the kit binds it
// to. Inside, so that the recovery key opens it without the kit's settings.
type boundSecret struct{ Binding, Secret []byte }

// Seal opens what it sealed once and compares it, so that every way a connection
// is saved or moved has this check.
func (l feedbackLock) Seal(ctx context.Context, secret, binding string) (string, error) {
	text, err := l.seal(ctx, secret, binding)
	if err != nil {
		return "", err
	}
	again, err := l.Open(ctx, text, binding)
	if errors.Is(err, kitseal.ErrOpen) || err == nil && again != secret {
		return "", errDecrypt
	}
	return text, err
}

func (l feedbackLock) seal(ctx context.Context, secret, binding string) (string, error) {
	if l.keys.OldFormAllowed() {
		if l.box == nil {
			return "", errSecretsKey
		}
		return l.box.Seal(secret, binding), nil
	}
	plain, err := json.Marshal(boundSecret{[]byte(binding), []byte(secret)})
	if err != nil {
		return "", err
	}
	defer clear(plain)
	v, err := l.keys.Seal(ctx, seal.FeedbackConnectionAAD(), plain)
	if err != nil {
		return "", err
	}
	return v.Text(), nil
}

func (l feedbackLock) Open(ctx context.Context, sealed, binding string) (string, error) {
	v, ok := seal.ParseText(sealed)
	if !ok {
		if l.box == nil {
			return "", kitseal.ErrOpen
		}
		return l.box.Open(sealed, binding)
	}
	got, err := openBound(ctx, l.keys, v)
	if errors.Is(err, errDecrypt) || errors.Is(err, seal.ErrOtherKey) || err == nil && string(got.Binding) != binding {
		return "", kitseal.ErrOpen
	}
	return string(got.Secret), err
}

func openBound(ctx context.Context, from sealedOpener, v seal.Sealed) (boundSecret, error) {
	plain, err := from.Open(ctx, seal.FeedbackConnectionAAD(), v)
	if err != nil {
		return boundSecret{}, err
	}
	defer clear(plain)
	var out boundSecret
	if json.Unmarshal(plain, &out) != nil {
		return boundSecret{}, errDecrypt
	}
	return out, nil
}

// connection is row, the connection to Defect Drainer in the new form, sealed
// again. In the old form only the kit opens it (Feedback.reseal).
func (r resealer) connection(ctx context.Context, row store.SealedRow) (store.SealedRow, error) {
	v, ok := seal.ParseText(string(row.Cells[0].Ciphertext))
	if !ok {
		return row, errDecrypt
	}
	bound, err := openBound(ctx, r.from, v)
	if err != nil {
		return row, err
	}
	text, err := feedbackLock{box: r.box, keys: r.to}.Seal(ctx, string(bound.Secret), string(bound.Binding))
	if err != nil {
		return row, err
	}
	next := row
	next.Cells = []store.SealedCell{{Ciphertext: []byte(text)}}
	return next, nil
}
