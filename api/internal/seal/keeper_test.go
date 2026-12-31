package seal_test

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/more-than-code/bot-control-plane/api/internal/kms"
	"github.com/more-than-code/bot-control-plane/api/internal/kms/kmstest"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
)

func recovery(t *testing.T) *age.X25519Identity {
	t.Helper()
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func oldBox(t *testing.T) *seal.Box {
	t.Helper()
	box, err := seal.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return box
}

// newForm is a keeper that writes the new form, with its AWS and recovery key.
func newForm(t *testing.T, keep time.Duration) (*seal.Keeper, *kmstest.Server, *age.X25519Identity) {
	t.Helper()
	aws, id := kmstest.New(t), recovery(t)
	k := seal.NewKeeper(nil, aws.Client(t), keep)
	if err := k.UseRecovery(id.Recipient().String()); err != nil {
		t.Fatal(err)
	}
	return k, aws, id
}

func mustSeal(t *testing.T, k *seal.Keeper, ref seal.Ref, plain string) seal.Sealed {
	t.Helper()
	v, err := k.Seal(t.Context(), ref, []byte(plain))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestEveryKindOpensWithEitherKey(t *testing.T) {
	k, aws, id := newForm(t, 0)
	for _, ref := range []seal.Ref{
		seal.EnvAAD("p", "set", "KEY"), seal.FileAAD("p", "f"), seal.RegistryAAD("p", "ghcr.io"), seal.RegistryRefreshAAD("p", "ghcr.io"),
		seal.HostFileAAD("h", "f", 3), seal.BackupStorageAAD("o", "s"), seal.DatabaseKeyAAD("p", "d"), seal.SQLResultAAD("r"), seal.HostCommandAAD("c"), seal.ServerSettingAAD("N"),
	} {
		for _, plain := range []string{"", "marker-value"} {
			v := mustSeal(t, k, ref, plain)
			if v.KeyVersion != seal.EnvelopeVersion || v.PlainLen() != len(plain) || len(v.Ciphertext) > len(plain)+16+seal.MaxEnvelope {
				t.Fatalf("%s: version %d, length %d of %d", ref.Kind, v.KeyVersion, v.PlainLen(), len(v.Ciphertext))
			}
			if bytes.Contains(v.Ciphertext, []byte("marker")) {
				t.Fatalf("%s: plain", ref.Kind)
			}
			if got, err := k.Open(t.Context(), ref, v); err != nil || string(got) != plain {
				t.Fatalf("%s: %q %v", ref.Kind, got, err)
			}
			if got, err := seal.OpenWithRecovery(id, ref, v); err != nil || string(got) != plain {
				t.Fatalf("%s with the recovery key: %q %v", ref.Kind, got, err)
			}
			if got, err := k.Open(t.Context(), ref, seal.Joined(v.Join(), v.KeyVersion)); err != nil || string(got) != plain {
				t.Fatalf("%s joined: %q %v", ref.Kind, got, err)
			}
			if _, err := seal.OpenWithRecovery(recovery(t), ref, v); !errors.Is(err, seal.ErrOpen) {
				t.Fatalf("%s with another recovery key: %v", ref.Kind, err)
			}
		}
	}
	// AWS's log tells which record, and never a name or a value.
	for _, c := range aws.Calls() {
		if c.About["app"] != "deploybot" || c.About["kind"] == "" || c.About["owner"] == "" || len(c.About["ref"]) != 64 || len(c.About) != 4 {
			t.Fatalf("%+v", c)
		}
	}
}

// Each value has a key of its own, also when the value is the same.
func TestSealIsFresh(t *testing.T) {
	k, _, _ := newForm(t, 0)
	ref := seal.EnvAAD("p", "s", "K")
	a, b := mustSeal(t, k, ref, "x"), mustSeal(t, k, ref, "x")
	if bytes.Equal(a.Nonce, b.Nonce) || bytes.Equal(a.Ciphertext[seal.PrefixLen:], b.Ciphertext[seal.PrefixLen:]) {
		t.Fatal("the same twice")
	}
}

// A value on another record, also while its small key is in memory, and one with
// any changed byte open for nobody.
func TestBinding(t *testing.T) {
	for _, keep := range []time.Duration{0, time.Hour} {
		k, _, id := newForm(t, keep)
		ref := seal.EnvAAD("p", "s", "K")
		v := mustSeal(t, k, ref, "secret")
		if _, err := k.Open(t.Context(), ref, v); err != nil {
			t.Fatal(err)
		}
		for _, other := range []seal.Ref{
			seal.EnvAAD("p", "s", "OTHER"), seal.EnvAAD("p2", "s", "K"), seal.FileAAD("p", "s"),
			{Text: ref.Text, Kind: "file", Owner: ref.Owner}, {Text: ref.Text, Kind: ref.Kind, Owner: "p2"},
		} {
			if _, err := k.Open(t.Context(), other, v); !errors.Is(err, seal.ErrOpen) {
				t.Fatalf("keep %s, %+v: %v", keep, other, err)
			}
		}
		if _, err := seal.OpenWithRecovery(id, seal.EnvAAD("p", "s", "OTHER"), v); !errors.Is(err, seal.ErrOpen) {
			t.Fatalf("Deploybot's own check: %v", err)
		}
		for i := range v.Ciphertext {
			bad := v
			bad.Ciphertext = slices.Clone(v.Ciphertext)
			bad.Ciphertext[i] ^= 1
			want := seal.ErrOpen
			if i >= 1 && i <= 8 { // which KMS key locked it
				want = seal.ErrOtherKey
			}
			if _, err := k.Open(t.Context(), ref, bad); !errors.Is(err, want) {
				t.Fatalf("keep %s, byte %d: %v", keep, i, err)
			}
		}
		for n := range v.Ciphertext {
			if _, err := k.Open(t.Context(), ref, seal.Sealed{Nonce: v.Nonce, Ciphertext: v.Ciphertext[:n], KeyVersion: v.KeyVersion}); !errors.Is(err, seal.ErrOpen) {
				t.Fatalf("cut to %d: %v", n, err)
			}
		}
		if _, err := k.Open(t.Context(), ref, seal.Sealed{Ciphertext: v.Ciphertext, KeyVersion: v.KeyVersion}); !errors.Is(err, seal.ErrOpen) {
			t.Fatalf("no nonce: %v", err)
		}
	}
}

// One value's lock beside another value's text.
func TestExchangedLocks(t *testing.T) {
	k, _, id := newForm(t, time.Hour)
	ref := seal.EnvAAD("p", "s", "K")
	a, b := mustSeal(t, k, ref, "a"), mustSeal(t, k, ref, "b")
	head := len(a.Ciphertext) - 17
	if len(b.Ciphertext)-17 != head {
		t.Fatal("heads differ in length")
	}
	mixed := seal.Sealed{Nonce: b.Nonce, Ciphertext: append(slices.Clone(a.Ciphertext[:head]), b.Ciphertext[head:]...), KeyVersion: 2}
	if _, err := k.Open(t.Context(), ref, mixed); !errors.Is(err, seal.ErrOpen) {
		t.Fatal(err)
	}
	if _, err := seal.OpenWithRecovery(id, ref, mixed); !errors.Is(err, seal.ErrOpen) {
		t.Fatal(err)
	}
}

func TestErrorsStayApart(t *testing.T) {
	k, aws, _ := newForm(t, 0)
	ref := seal.EnvAAD("p", "s", "K")
	v := mustSeal(t, k, ref, "secret")
	for kind, want := range map[string]error{"DisabledException": kms.ErrRefused, "KMSInternalException": kms.ErrUnreachable} {
		aws.Fail(kind)
		if _, err := k.Open(t.Context(), ref, v); !errors.Is(err, want) || errors.Is(err, seal.ErrOpen) {
			t.Fatalf("%s: open %v", kind, err)
		}
		if _, err := k.Seal(t.Context(), ref, []byte("x")); !errors.Is(err, want) {
			t.Fatalf("%s: seal %v", kind, err)
		}
		if err := k.Check(t.Context()); !errors.Is(err, want) {
			t.Fatalf("%s: check %v", kind, err)
		}
	}
	aws.Fail("")
	if err := k.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := seal.NewKeeper(oldBox(t), nil, 0).Open(t.Context(), ref, v); !errors.Is(err, seal.ErrNoKey) {
		t.Fatalf("the new form without a KMS key: %v", err)
	}
}

// Before the recovery key is confirmed the old form goes on; without an old key
// nothing can be saved.
func TestOldAndNew(t *testing.T) {
	aws, id := kmstest.New(t), recovery(t)
	ref := seal.EnvAAD("p", "s", "K")
	k := seal.NewKeeper(oldBox(t), aws.Client(t), 0)
	old := mustSeal(t, k, ref, "before")
	if old.KeyVersion != seal.KeyVersion || old.PlainLen() != 6 || !k.Current(old) || len(aws.Calls()) != 0 {
		t.Fatalf("version %d, %d calls", old.KeyVersion, len(aws.Calls()))
	}
	if _, err := seal.NewKeeper(nil, aws.Client(t), 0).Seal(t.Context(), ref, nil); !errors.Is(err, seal.ErrUnconfirmed) {
		t.Fatal(err)
	}
	if err := k.UseRecovery("age1nothing"); err == nil {
		t.Fatal("a wrong recovery key")
	}
	if err := k.UseRecovery(id.Recipient().String()); err != nil {
		t.Fatal(err)
	}
	now := mustSeal(t, k, ref, "after")
	if now.KeyVersion != seal.EnvelopeVersion || !k.Current(now) || k.Current(old) {
		t.Fatal("the new form is not in use")
	}
	for want, v := range map[string]seal.Sealed{"before": old, "after": now} {
		if got, err := k.Open(t.Context(), ref, v); err != nil || string(got) != want {
			t.Fatalf("%q %v", got, err)
		}
	}
	// A new recovery key: values for the one before open, and count as old.
	if err := k.UseRecovery(recovery(t).Recipient().String()); err != nil {
		t.Fatal(err)
	}
	if got, err := k.Open(t.Context(), ref, now); err != nil || string(got) != "after" || k.Current(now) {
		t.Fatalf("%q %v", got, err)
	}
}

func TestNoKeeper(t *testing.T) {
	k := seal.NewKeeper(nil, nil, 0)
	if k != nil {
		t.Fatal("a keeper without a key")
	}
	if _, err := k.Seal(t.Context(), seal.Ref{}, nil); !errors.Is(err, seal.ErrNoKey) {
		t.Fatal(err)
	}
	if _, err := k.Open(t.Context(), seal.Ref{}, seal.Sealed{}); !errors.Is(err, seal.ErrNoKey) {
		t.Fatal(err)
	}
	if err := k.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// The memory: one call for many reads, and with the key disabled nothing opens
// after its time.
func TestMemory(t *testing.T) {
	ref := seal.EnvAAD("p", "s", "K")
	k, aws, _ := newForm(t, 200*time.Millisecond)
	v := mustSeal(t, k, ref, "secret")
	before := len(aws.Calls())
	for range 50 {
		if got, err := k.Open(t.Context(), ref, v); err != nil || string(got) != "secret" {
			t.Fatalf("%q %v", got, err)
		}
	}
	if n := len(aws.Calls()) - before; n > 2 {
		t.Fatalf("%d calls for 50 reads", n)
	}
	aws.Fail("DisabledException")
	time.Sleep(250 * time.Millisecond)
	if _, err := k.Open(t.Context(), ref, v); !errors.Is(err, kms.ErrRefused) {
		t.Fatal(err)
	}

	k, aws, _ = newForm(t, 0)
	v = mustSeal(t, k, ref, "secret")
	before = len(aws.Calls())
	for range 3 {
		if _, err := k.Open(t.Context(), ref, v); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(aws.Calls()) - before; n != 3 {
		t.Fatalf("%d calls without a memory", n)
	}
}

func TestErrorsHoldNothing(t *testing.T) {
	k, _, _ := newForm(t, 0)
	v := mustSeal(t, k, seal.EnvAAD("marker-p", "s", "K"), "marker-value")
	_, err := k.Open(t.Context(), seal.EnvAAD("marker-q", "s", "K"), v)
	if err == nil || strings.Contains(err.Error(), "marker") {
		t.Fatal(err)
	}
}
