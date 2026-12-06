package secret

import (
	"encoding/hex"
	"testing"
)

// Stored hashes must stay valid after the move to product-kit: Hash is still
// the raw SHA-256 of the token string.
func TestHashUnchanged(t *testing.T) {
	const want = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" // SHA-256("abc")
	if got := hex.EncodeToString(Hash("abc")); got != want {
		t.Fatalf("Hash(abc) = %s, want %s", got, want)
	}
}

func TestNewTokenShape(t *testing.T) {
	plain, hash, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if len(plain) != 43 {
		t.Fatalf("len(plain) = %d, want 43", len(plain))
	}
	if !Equal(hash, Hash(plain)) {
		t.Fatal("hash does not match Hash(plain)")
	}
}

func TestEqualEmpty(t *testing.T) {
	if Equal(nil, nil) || Equal([]byte{}, []byte{}) {
		t.Fatal("empty digests must not be equal")
	}
	if Equal([]byte{1}, []byte{1, 2}) {
		t.Fatal("different lengths must not be equal")
	}
}
