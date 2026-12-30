package api

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/kms/kmstest"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/oauth/connect/connecttest"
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
	t.Run("the seal key", func(t *testing.T) { connecttest.RunLock(t, lock) })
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
	t.Run("the KMS key", func(t *testing.T) { connecttest.RunLock(t, lock) })
	t.Run("the KMS key alone", func(t *testing.T) { connecttest.RunLock(t, feedbackLock{keys: keys}) })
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

func TestConnectionMovesToTheNewKeys(t *testing.T) {
	rw := newReportWorld(t)
	aws := kmstest.New(t)
	_, recipient := newRecoveryKey(t)
	const base = "/v1/feedback-connection"
	// start is a start of the server with a key in AWS.
	start := func(sealKey string) {
		t.Helper()
		box := firstBox(t)
		if sealKey == "" {
			box = nil
		}
		rw.srv.Secrets = seal.NewKeeper(box, aws.Client(t), 0)
		var err error
		if rw.srv.Locks, err = OpenLocks(t.Context(), LocksOptions{Store: rw.mem, Secrets: rw.srv.Secrets, Recipient: recipient, SealKey: sealKey, Log: slog.New(slog.DiscardHandler), Now: rw.srv.now}); err != nil {
			t.Fatal(err)
		}
		if rw.srv.Feedback, err = NewFeedback(FeedbackOptions{URL: rw.service.URL, intake: rw.dd.URL, SealKey: sealKey, Secrets: rw.srv.Secrets, DraftKey: rw.srv.Locks.DraftKey, ConsoleOrigin: testConsoleOrigin,
			Limits: func() ReportLimits { return testReportLimits }, Log: slog.New(slog.DiscardHandler), Now: func() time.Time { return rw.at }}, rw.mem.FeedbackReports(), rw.mem.FeedbackConnection()); err != nil {
			t.Fatal(err)
		}
	}
	works := func(when string) {
		t.Helper()
		if got := rw.call(t, rw.tok, http.MethodGet, base, "", 200, "ok"); got["status"] != "connected" {
			t.Fatalf("%s: %v", when, got)
		}
		id := uuid.NewString()
		rw.call(t, rw.tok, http.MethodPost, "/v1/reports", reportJSON(id, when, "b"), 201, "ok")
	}
	saved := func() string {
		t.Helper()
		c, err := rw.mem.FeedbackConnection().Connection(t.Context())
		if err != nil || c == nil {
			t.Fatal(c, err)
		}
		return c.SealedToken
	}

	rw.connect(t) // as before there was a key in AWS
	start(testSealKey)
	works("before the owner confirmed")
	old := saved()
	if err := rw.srv.convertSealed(t.Context()); err != nil || saved() != old {
		t.Fatalf("moved before the owner confirmed: %v", err)
	}
	if err := rw.srv.Locks.confirm(t.Context(), rw.owner.ID, store.AuditRow{}); err != nil {
		t.Fatal(err)
	}
	works("after the confirmation")

	// AWS away while it moves: it stays as it is, and the next round goes on.
	aws.Fail("DisabledException")
	if err := rw.srv.convertSealed(t.Context()); keysDown(err) == "" || saved() != old {
		t.Fatalf("without AWS: %v", err)
	}
	aws.Fail("")
	// Without BOT_FEEDBACK_URL nothing opens it: it is left, and the round ends.
	feedback := rw.srv.Feedback
	rw.srv.Feedback = nil
	if err := rw.srv.convertSealed(t.Context()); err != nil || saved() != old {
		t.Fatalf("without the reports: %v", err)
	}
	rw.srv.Feedback = feedback
	if n, err := rw.mem.CountSealed(t.Context(), rw.srv.Secrets.Mark()); err != nil || n.Old != 1 {
		t.Fatalf("%+v %v", n, err)
	}
	if err := rw.srv.convertSealed(t.Context()); err != nil || !strings.HasPrefix(saved(), seal.TextPrefix) {
		t.Fatalf("not moved: %v", err)
	}
	if n, err := rw.mem.CountSealed(t.Context(), rw.srv.Secrets.Mark()); err != nil || n.Old != 0 {
		t.Fatalf("%+v %v", n, err)
	}
	works("after the move")

	// Without the old keys, and with a new recovery key.
	start("")
	works("without the old keys")
	second, key := newRecoveryKey(t)
	recipient = key
	start("")
	if err := rw.srv.Locks.confirm(t.Context(), rw.owner.ID, store.AuditRow{}); err != nil {
		t.Fatal(err)
	}
	if err := rw.srv.convertSealed(t.Context()); err != nil {
		t.Fatal(err)
	}
	rows, err := rw.mem.ListOldSealed(t.Context(), store.SealedConnection, []byte{}, nil, 9)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if _, err := openCell(t.Context(), nil, RecoveryOpener{Key: second}, rows[0], 0, sealedRefs(rows[0])[0]); err != nil {
		t.Fatalf("the new recovery key: %v", err)
	}
	works("after a new recovery key")

	// AWS away: neither connected nor ended, and nobody is offered to send.
	aws.Fail("DisabledException")
	rw.call(t, rw.tok, http.MethodGet, base, "", 503, "unavailable")
	rw.call(t, rw.tok, http.MethodPost, "/v1/reports", reportJSON(uuid.NewString(), "a", "b"), 503, "unavailable")
	if me := rw.call(t, rw.tok, http.MethodGet, "/v1/me", "", 200, "ok"); me["reports"] != nil {
		t.Fatalf("reports %v", me["reports"])
	}
	aws.Fail("")
	aws.Silent()
	at := time.Now()
	if me := rw.call(t, rw.tok, http.MethodGet, "/v1/me", "", 200, "ok"); me["reports"] != nil || time.Since(at) > 3*feedbackStatusWait {
		t.Fatalf("%s for %v", time.Since(at), me["reports"])
	}
	aws.Answer()
	works("with AWS back")

	// Connected anew: in the new form at once.
	rw.connect(t)
	if !strings.HasPrefix(saved(), seal.TextPrefix) {
		t.Fatal("a new connection in the old form")
	}
	if token := rw.dd.Token; strings.Contains(fmt.Sprint(saved()), token) {
		t.Fatal("the token is in the row")
	}
}
