package kms_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/kms"
	"github.com/more-than-code/bot-control-plane/api/internal/kms/kmstest"
)

var about = map[string]string{"app": "deploybot", "kind": "env", "owner": "p1", "ref": "r1"}

func TestLockAndOpen(t *testing.T) {
	aws := kmstest.New(t)
	c := aws.Client(t)
	lock, err := c.Encrypt(t.Context(), []byte("small"), about)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := c.Decrypt(t.Context(), lock, about); err != nil || string(got) != "small" {
		t.Fatalf("%q %v", got, err)
	}
	// Bound to the record: AWS refuses another context, and none.
	for _, other := range []map[string]string{nil, {"app": "deploybot", "kind": "env", "owner": "p2", "ref": "r1"}} {
		if _, err := c.Decrypt(t.Context(), lock, other); !errors.Is(err, kms.ErrLock) || kms.Down(err) {
			t.Fatalf("%v: %v", other, err)
		}
	}
	calls := aws.Calls()
	if len(calls) != 4 || calls[0].Op != "TrentService.Encrypt" || calls[0].Agent != "deploybot-test" || calls[0].About["owner"] != "p1" {
		t.Fatalf("%+v", calls)
	}
	aws.OtherKey()
	if _, err := c.Decrypt(t.Context(), lock, about); !errors.Is(err, kms.ErrLock) {
		t.Fatalf("an answer for another key: %v", err)
	}
	aws.NoKey()
	if _, err := c.Decrypt(t.Context(), lock, about); !errors.Is(err, kms.ErrUnreachable) {
		t.Fatalf("an answer that names no key: %v", err)
	}
}

func TestErrors(t *testing.T) {
	for kind, want := range map[string]struct {
		err   error
		tries int
		names string
	}{
		"DisabledException":           {kms.ErrRefused, 1, "BOT_KMS_KEY"},
		"KMSInvalidStateException":    {kms.ErrRefused, 1, "BOT_KMS_KEY"},
		"NotFoundException":           {kms.ErrRefused, 1, "BOT_KMS_KEY"},
		"AccessDeniedException":       {kms.ErrRefused, 1, "BOT_KMS_ACCESS_KEY_ID"},
		"UnrecognizedClientException": {kms.ErrRefused, 1, "BOT_KMS_ACCESS_KEY_ID"},
		"InvalidSignatureException":   {kms.ErrRefused, 1, "BOT_KMS_SECRET_ACCESS_KEY"},
		"SomethingNew":                {kms.ErrRefused, 1, ""},
		"InvalidCiphertextException":  {kms.ErrLock, 1, ""},
		"IncorrectKeyException":       {kms.ErrLock, 1, ""},
		"ThrottlingException":         {kms.ErrUnreachable, 3, ""},
		"KMSInternalException":        {kms.ErrUnreachable, 3, ""},
	} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			aws := kmstest.New(t)
			aws.Fail(kind)
			_, err := aws.Client(t).Decrypt(t.Context(), []byte("lock"), about)
			if !errors.Is(err, want.err) || len(aws.Calls()) != want.tries || !strings.Contains(err.Error(), want.names) {
				t.Fatalf("%v after %d calls", err, len(aws.Calls()))
			}
			if strings.Contains(err.Error(), "marker") {
				t.Fatalf("AWS's own text: %v", err)
			}
			if kms.Down(err) != (want.err != kms.ErrLock) {
				t.Fatalf("Down(%v) = %v", err, kms.Down(err))
			}
		})
	}
}

// A silent AWS holds one call for 5 seconds, and the next ones not at all.
func TestSilent(t *testing.T) {
	t.Parallel()
	aws := kmstest.New(t)
	c := aws.Client(t)
	aws.Silent()
	start := time.Now()
	if _, err := c.Decrypt(t.Context(), []byte("lock"), about); !errors.Is(err, kms.ErrUnreachable) {
		t.Fatal(err)
	}
	if took := time.Since(start); took < 4*time.Second || took > 8*time.Second {
		t.Fatalf("the first call took %s", took)
	}
	start = time.Now()
	for range 100 {
		if _, err := c.Decrypt(t.Context(), []byte("lock"), about); !errors.Is(err, kms.ErrUnreachable) {
			t.Fatal(err)
		}
	}
	if took := time.Since(start); took > time.Second || len(aws.Calls()) != 1 {
		t.Fatalf("100 more took %s and %d calls", took, len(aws.Calls()))
	}
}

// A caller that goes away does not make the client stop asking for the others.
func TestCallerGone(t *testing.T) {
	aws := kmstest.New(t)
	c := aws.Client(t)
	lock, err := c.Encrypt(t.Context(), []byte("small"), about)
	if err != nil {
		t.Fatal(err)
	}
	aws.Silent()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.Decrypt(ctx, lock, about); !errors.Is(err, kms.ErrUnreachable) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	aws.Answer()
	if got, err := c.Decrypt(t.Context(), lock, about); err != nil || string(got) != "small" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestSettings(t *testing.T) {
	good := kms.Options{Key: kmstest.Key, AccessKeyID: kmstest.AccessKeyID, Secret: "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"}
	for name, change := range map[string]func(*kms.Options){
		"BOT_KMS_KEY":               func(o *kms.Options) { o.Key = "alias/deploybot" },
		"BOT_KMS_KEY ":              func(o *kms.Options) { o.Key = "arn:aws:kms:evil.example/:111122223333:key/x" },
		"BOT_KMS_ACCESS_KEY_ID":     func(o *kms.Options) { o.AccessKeyID = "akid" },
		"BOT_KMS_SECRET_ACCESS_KEY": func(o *kms.Options) { o.Secret = "marker secret with spaces" },
	} {
		o := good
		change(&o)
		_, err := kms.New(o)
		if err == nil || err.Error() != strings.TrimSpace(name)+" is invalid" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := kms.New(good); err != nil {
		t.Fatal(err)
	}
}
