package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/kms"
)

func TestCheckKeys(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		log := slog.New(slog.NewTextHandler(&out, nil))
		answers := []error{kms.ErrUnreachable, fmt.Errorf("x: %w", kms.ErrUnreachable), nil}
		calls := 0
		check := func(context.Context) error { calls++; return answers[calls-1] }
		if err := checkKeys(t.Context(), check, kmsWait, log); err != nil || calls != 3 || strings.Count(out.String(), "does not answer") != 2 {
			t.Fatalf("%v after %d calls: %s", err, calls, out.String())
		}
		answers, calls = []error{kms.ErrRefused}, 0
		if err := checkKeys(t.Context(), check, kmsWait, log); !errors.Is(err, kms.ErrRefused) || calls != 1 {
			t.Fatalf("a wrong setting: %v after %d calls", err, calls)
		}
		ctx, stop := context.WithCancel(t.Context())
		stop()
		answers, calls = []error{kms.ErrUnreachable}, 0
		if err := checkKeys(ctx, check, kmsWait, log); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	})
}

// A server with no key for its secrets starts, as before.
func TestSecretsKeeperWithoutKeys(t *testing.T) {
	if k, err := secretsKeeper(t.Context(), config.Config{}, slog.Default()); k != nil || err != nil {
		t.Fatal(k, err)
	}
}
