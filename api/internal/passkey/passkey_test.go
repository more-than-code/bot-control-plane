package passkey

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/passkey/passkeytest"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

const origin = "https://console.example.test"

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newService(t *testing.T) (*Service, *clock) {
	t.Helper()
	c := &clock{t: time.Now().UTC()}
	s, err := New(origin, c.now)
	if err != nil {
		t.Fatal(err)
	}
	return s, c
}

// register adds a passkey through the service and returns it with an id.
func register(t *testing.T, s *Service, sess uuid.UUID, u *User, a *passkeytest.Authenticator) store.Passkey {
	t.Helper()
	opts, err := s.BeginRegistration(sess, *u, "Phone", len(u.Passkeys) > 0)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.FinishRegistration(sess, *u, a.Register(opts))
	if err != nil {
		t.Fatalf("finish registration: %v", err)
	}
	p.ID = uuid.New()
	u.Passkeys = append(u.Passkeys, p)
	return p
}

func reason(err error) string {
	var f *Failed
	if errors.As(err, &f) {
		return f.Reason
	}
	return ""
}

func TestRegisterAndCheck(t *testing.T) {
	s, _ := newService(t)
	sess := uuid.New()
	u := User{ID: uuid.New(), Email: "a@example.test"}
	a := passkeytest.New(origin)
	p := register(t, s, sess, &u, a)
	if p.Name != "Phone" || len(p.PublicKey) == 0 || string(p.CredentialID) != string(a.CredentialID) {
		t.Fatalf("passkey %+v", p)
	}
	if !s.CheckedUntil(sess, u.ID).IsZero() {
		t.Fatal("registration alone marked the session checked")
	}
	opts, err := s.BeginCheck(sess, u)
	if err != nil {
		t.Fatal(err)
	}
	used, until, err := s.FinishCheck(sess, u, a.Assert(opts))
	if err != nil {
		t.Fatalf("finish check: %v", err)
	}
	if used.PasskeyID != p.ID || used.SignCount != 2 {
		t.Fatalf("used %+v", used)
	}
	if got := s.CheckedUntil(sess, u.ID); !got.Equal(until) || got.IsZero() {
		t.Fatalf("checked until %v, want %v", got, until)
	}
	if !s.CheckedUntil(uuid.New(), u.ID).IsZero() {
		t.Fatal("check leaked to another session")
	}
	if !s.CheckedUntil(sess, uuid.New()).IsZero() {
		t.Fatal("check leaked to another user")
	}
}

func TestCheckExpires(t *testing.T) {
	s, c := newService(t)
	sess := uuid.New()
	u := User{ID: uuid.New()}
	until := s.MarkChecked(sess, u.ID, uuid.New())
	if !until.Equal(c.t.Add(CheckTTL)) {
		t.Fatalf("until %v", until)
	}
	c.t = c.t.Add(CheckTTL - time.Second)
	if s.CheckedUntil(sess, u.ID).IsZero() {
		t.Fatal("check gone before 5 minutes")
	}
	c.t = c.t.Add(time.Second)
	if !s.CheckedUntil(sess, u.ID).IsZero() {
		t.Fatal("check still live at 5 minutes")
	}
	s.MarkChecked(sess, u.ID, uuid.New())
	s.Forget(sess)
	if !s.CheckedUntil(sess, u.ID).IsZero() {
		t.Fatal("Forget kept the check")
	}
	s.MarkChecked(sess, u.ID, uuid.New())
	s.ForgetUser(u.ID)
	if !s.CheckedUntil(sess, u.ID).IsZero() {
		t.Fatal("ForgetUser kept the check")
	}
}

func TestCheckRefusals(t *testing.T) {
	s, c := newService(t)
	sess := uuid.New()
	u := User{ID: uuid.New()}
	a := passkeytest.New(origin)
	register(t, s, sess, &u, a)

	check := func(name string, mutate func(), want string, answer func(opts []byte) []byte) {
		t.Helper()
		opts, err := s.BeginCheck(sess, u)
		if err != nil {
			t.Fatal(err)
		}
		mutate()
		if answer == nil {
			answer = a.Assert
		}
		_, _, err = s.FinishCheck(sess, u, answer(opts))
		if reason(err) != want {
			t.Fatalf("%s: got %v, want %s", name, err, want)
		}
		if !s.CheckedUntil(sess, u.ID).IsZero() {
			t.Fatalf("%s: refused check marked the session", name)
		}
	}
	reset := func() { a.Origin, a.RPID, a.UV = origin, "console.example.test", true }

	check("wrong origin", func() { a.Origin = "https://evil.example.test" }, ReasonInvalid, nil)
	reset()
	check("wrong rp id", func() { a.RPID = "evil.example.test" }, ReasonInvalid, nil)
	reset()
	check("no user verification", func() { a.UV = false }, ReasonInvalid, nil)
	reset()
	check("counter backwards", func() { a.FixedCount = true; a.Count = 1 }, ReasonCounter, nil)
	a.FixedCount = false
	a.Count = 10

	// A challenge from another session is not this session's.
	other := uuid.New()
	opts, err := s.BeginCheck(other, u)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.FinishCheck(sess, u, a.Assert(opts)); reason(err) != ReasonNoCeremony {
		t.Fatalf("cross-session: %v", err)
	}
	// Replay: the ceremony is single use.
	opts, _ = s.BeginCheck(sess, u)
	answer := a.Assert(opts)
	if _, _, err := s.FinishCheck(sess, u, answer); err != nil {
		t.Fatal(err)
	}
	s.Forget(sess)
	if _, _, err := s.FinishCheck(sess, u, answer); reason(err) != ReasonNoCeremony {
		t.Fatalf("replay: %v", err)
	}
	// Expired ceremony.
	opts, _ = s.BeginCheck(sess, u)
	c.t = c.t.Add(CeremonyTTL)
	if _, _, err := s.FinishCheck(sess, u, a.Assert(opts)); reason(err) != ReasonNoCeremony {
		t.Fatalf("expired: %v", err)
	}
	// A registration ceremony does not finish a check.
	reg, _ := s.BeginRegistration(sess, u, "x", len(u.Passkeys) > 0)
	if _, _, err := s.FinishCheck(sess, u, a.Assert(reg)); reason(err) != ReasonNoCeremony {
		t.Fatalf("kind: %v", err)
	}
	// Another user's credential.
	stranger := User{ID: uuid.New()}
	b := passkeytest.New(origin)
	register(t, s, uuid.New(), &stranger, b)
	opts, _ = s.BeginCheck(sess, u)
	if _, _, err := s.FinishCheck(sess, u, b.Assert(opts)); reason(err) != ReasonInvalid {
		t.Fatalf("stranger credential: %v", err)
	}
}

func TestRegisterRefusals(t *testing.T) {
	s, _ := newService(t)
	sess := uuid.New()
	u := User{ID: uuid.New()}
	a := passkeytest.New(origin)
	opts, _ := s.BeginRegistration(sess, u, "x", len(u.Passkeys) > 0)
	a.UV = false
	if _, err := s.FinishRegistration(sess, u, a.Register(opts)); reason(err) != ReasonInvalid {
		t.Fatalf("no uv: %v", err)
	}
	a.UV = true
	opts, _ = s.BeginRegistration(sess, u, "x", len(u.Passkeys) > 0)
	a.Origin = "https://evil.example.test"
	if _, err := s.FinishRegistration(sess, u, a.Register(opts)); reason(err) != ReasonInvalid {
		t.Fatalf("origin: %v", err)
	}
	if _, err := s.FinishRegistration(sess, u, a.Register(opts)); reason(err) != ReasonNoCeremony {
		t.Fatalf("replay: %v", err)
	}
	if _, err := s.BeginCheck(sess, u); err == nil {
		t.Fatal("check without passkeys")
	}
}

func TestNewRefusesBadOrigin(t *testing.T) {
	for _, o := range []string{"", "console.example.test", "ftp://x", "https://x/path"} {
		if _, err := New(o, nil); err == nil {
			t.Fatalf("%q accepted", o)
		}
	}
}

// A prompt confirms the step its purpose names, once, and is no check of the
// session, nor the reverse (api-v1 v1.103, D13).
func TestPrompt(t *testing.T) {
	s, c := newService(t)
	sess := uuid.New()
	u := User{ID: uuid.New(), Email: "a@example.test"}
	a := passkeytest.New(origin)
	register(t, s, sess, &u, a)
	c.t = c.t.Add(CheckTTL + time.Second)
	answer := func(purpose string) []byte {
		t.Helper()
		opts, err := s.BeginPrompt(sess, u, purpose)
		if err != nil {
			t.Fatal(err)
		}
		return a.Assert(opts)
	}
	body := answer("unlock:1")
	if used, err := s.FinishPrompt(sess, u, "unlock:1", body); err != nil || used.PasskeyID != u.Passkeys[0].ID {
		t.Fatalf("prompt %+v %v", used, err)
	}
	if !s.CheckedUntil(sess, u.ID).IsZero() {
		t.Fatal("a prompt opened a check")
	}
	if _, err := s.FinishPrompt(sess, u, "unlock:1", body); err == nil {
		t.Fatal("an answer worked twice")
	}
	if _, err := s.FinishPrompt(sess, u, "unlock:2", answer("unlock:1")); err == nil {
		t.Fatal("an answer worked for another step")
	}
	if _, _, err := s.FinishCheck(sess, u, answer("unlock:1")); err == nil {
		t.Fatal("a prompt's answer passed a check")
	}
	opts, err := s.BeginCheck(sess, u)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.FinishPrompt(sess, u, "", a.Assert(opts)); err == nil {
		t.Fatal("a check's answer passed a prompt")
	}
	late := answer("unlock:1")
	c.t = c.t.Add(PromptTTL + time.Second)
	if _, err := s.FinishPrompt(sess, u, "unlock:1", late); err == nil {
		t.Fatal("a late answer worked")
	}
	if _, err := s.BeginRegistration(sess, u, "Laptop", false); !errors.Is(err, ErrNotProved) {
		t.Fatalf("a further passkey without a prompt: %v", err)
	}
}
