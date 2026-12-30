package api

import (
	"strings"
	"testing"

	"github.com/more-than-code/bot-control-plane/api/internal/kms/kmstest"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	kitseal "github.com/more-than-code/product-kit/server/seal"
)

// The connection to Defect Drainer on the server's keys (api-v1 v1.144).

func TestFeedbackLock(t *testing.T) {
	box, err := kitseal.Parse(testSealKey)
	if err != nil {
		t.Fatal(err)
	}
	keys := seal.NewKeeper(firstBox(t), kmstest.New(t).Client(t), 0)
	lock := feedbackLock{box: box, keys: keys}
	old, err := lock.Seal(t.Context(), "old", "b")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (feedbackLock{keys: keys}).Seal(t.Context(), "s", "b"); keysDown(err) == "" {
		t.Fatalf("sealed without any key: %v", err)
	}
	id, key := newRecoveryKey(t)
	if err := keys.UseRecovery(key); err != nil {
		t.Fatal(err)
	}
	if got, err := lock.Open(t.Context(), old, "b"); err != nil || got != "old" {
		t.Fatalf("the old form: %q %v", got, err)
	}
	text, err := lock.Seal(t.Context(), "new", "b\x00")
	if err != nil {
		t.Fatal(err)
	}
	v, _ := seal.ParseText(text)
	if got, err := openBound(t.Context(), RecoveryOpener{Key: id}, v); err != nil || string(got.Secret) != "new" || string(got.Binding) != "b\x00" {
		t.Fatalf("the recovery key: %+v %v", got, err)
	}
	// Another key in AWS: the owner connects again.
	other := feedbackLock{keys: seal.NewKeeper(nil, kmstest.NewNamed(t, strings.Replace(kmstest.Key, "key/", "key/9", 1)).Client(t), 0)}
	if _, err := other.Open(t.Context(), text, "b\x00"); err != kitseal.ErrOpen {
		t.Fatalf("another KMS key: %v", err)
	}
}
