package seal_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/more-than-code/bot-control-plane/api/internal/kms/kmstest"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
)

func TestFingerprint(t *testing.T) {
	// printf %s age1example | sha256sum
	if got := seal.Fingerprint("age1example"); got != "e374 2525 5c92 f8d2 d11c 70d1 ffd4 ec54" {
		t.Fatal(got)
	}
}

func TestText(t *testing.T) {
	k, _, _ := newForm(t, 0)
	ref := seal.ServerSettingAAD("N")
	v := mustSeal(t, k, ref, "x")
	text := v.Text()
	back, ok := seal.ParseText(text)
	if !ok || !strings.HasPrefix(text, seal.TextPrefix) {
		t.Fatal(text)
	}
	if plain, err := k.Open(t.Context(), ref, back); err != nil || string(plain) != "x" {
		t.Fatal(string(plain), err)
	}
	for _, text := range []string{"", "x", "locked:v2:AAAA", seal.TextPrefix + "%"} {
		if _, ok := seal.ParseText(text); ok {
			t.Errorf("%q was read", text)
		}
	}
	for _, text := range []string{seal.TextPrefix, seal.TextPrefix + "AAAA"} {
		if v, ok := seal.ParseText(text); ok {
			if _, err := k.Open(t.Context(), ref, v); !errors.Is(err, seal.ErrOpen) {
				t.Errorf("%q: %v", text, err)
			}
		}
	}
}

// TestSealTo: a value for a recovery key that is not in use yet opens with that
// one, and does not start its use.
func TestSealTo(t *testing.T) {
	k, id, ref := seal.NewKeeper(oldBox(t), kmstest.New(t).Client(t), 0), recovery(t), seal.ServerSettingAAD("N")
	v, err := k.SealTo(t.Context(), id.Recipient().String(), ref, []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := seal.OpenWithRecovery(id, ref, v); err != nil || string(plain) != "x" {
		t.Fatal(err)
	}
	if k.Mark() != nil || mustSeal(t, k, ref, "y").KeyVersion != seal.KeyVersion {
		t.Fatal("the recovery key is in use")
	}
}

// TestEnvHashStays: with the old key the hash is the same before and after its own
// key is a locked value, also once the old key is gone; without it there is a new one.
func TestEnvHashStays(t *testing.T) {
	env := map[string]string{"A": "1", "B": "2"}
	aws, id := kmstest.New(t), recovery(t).Recipient().String()
	k := seal.NewKeeper(oldBox(t), aws.Client(t), 0)
	hash := func(k *seal.Keeper) string {
		t.Helper()
		h, err := k.EnvHash(t.Context(), env)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	before := hash(k)
	own, err := k.SealEnvHashKey(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	k.UseEnvHashKey(own)
	alone := seal.NewKeeper(nil, aws.Client(t), 0)
	if _, err := alone.EnvHash(t.Context(), env); !errors.Is(err, seal.ErrUnconfirmed) {
		t.Fatal(err)
	}
	alone.UseEnvHashKey(own)
	if hash(k) != before || hash(alone) != before {
		t.Fatal("the hash changed")
	}
	fresh, err := seal.NewKeeper(nil, aws.Client(t), 0).SealEnvHashKey(t.Context(), id)
	if err != nil || bytes.Equal(fresh.Ciphertext, own.Ciphertext) {
		t.Fatal(err)
	}
	alone.UseEnvHashKey(fresh)
	if hash(alone) == before {
		t.Fatal("a new key gives the old hash")
	}
}
