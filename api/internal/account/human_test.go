package account_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/account"
	kit "github.com/more-than-code/product-kit/server/account"
	"github.com/more-than-code/product-kit/server/humancheck/humanchecktest"
)

// asked is a checker that passes every token and keeps the forms it was asked
// about.
type asked struct{ forms []string }

func (a *asked) Check(_ context.Context, form, token string) (bool, error) {
	a.forms = append(a.forms, form)
	return token != "", nil
}

// withToken runs a request that brings a token.
func (f *fixture) withToken(run func() error) error {
	plain := f.ctx
	f.ctx = kit.WithHumanToken(plain, "token")
	defer func() { f.ctx = plain }()
	return run()
}

func wantAsked(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, kit.ErrHumanCheckNeeded) {
		t.Fatalf("got %v, want a check for a person", err)
	}
}

// Half of the day's sign-ups and resets need no check. After that every
// address is asked alike, a passed check lets it in, and the day's total still
// holds (10, 14).
func TestBusyDayAsksForAPerson(t *testing.T) {
	shares := account.SharesOf(0)
	for _, c := range []struct {
		name, form string
		total      int
		run        func(f *fixture, email, ip string) error
	}{
		{"register", "sign-up", shares.SignUps, func(f *fixture, email, ip string) error { return f.svc.Register(f.ctx, email, "", ip, "") }},
		{"resend", "sign-up", shares.SignUps, func(f *fixture, email, ip string) error { return f.svc.Resend(f.ctx, email, ip, "") }},
		{"forgot", "reset", shares.Resets, func(f *fixture, email, ip string) error { return f.svc.Forgot(f.ctx, email, ip, "") }},
	} {
		for _, last := range []string{"new", "taken", "disabled", "past its own limit"} {
			t.Run(c.name+"/"+last, func(t *testing.T) {
				check := &asked{}
				f := newCheckedFixture(t, 0, check)
				addrs := f.addresses()
				free := c.total / 2
				for i := range free - 1 {
					email := fmt.Sprintf("p%d@example.com", i)
					if i < 4 {
						email = addrs["past its own limit"]
					}
					f.must(c.run(f, email, ipOf(i)))
				}
				f.must(c.run(f, addrs[last], ipOf(100)))
				for _, email := range addrs {
					wantAsked(t, c.run(f, email, ipOf(101)))
				}
				if len(check.forms) != 0 {
					t.Fatal("Cloudflare was asked before a check was needed")
				}
				for i := range c.total - free {
					f.must(f.withToken(func() error { return c.run(f, fmt.Sprintf("q%d@example.com", i), ipOf(110+i)) }))
				}
				if len(check.forms) != c.total-free || check.forms[0] != c.form {
					t.Fatalf("asked about %v", check.forms)
				}
				wantLimited(t, f.withToken(func() error { return c.run(f, addrs["taken"], ipOf(200)) }), true)
				f.now = f.now.Add(24 * time.Hour)
				f.must(c.run(f, "late@example.com", ipOf(101)))
			})
		}
	}
}

// One network address is asked after 5 sign-ups of its own, so it cannot make
// the day busy for others; past its 10 a day Cloudflare is not asked (15).
func TestOneNetworkIsAskedFirst(t *testing.T) {
	check := &asked{}
	f := newCheckedFixture(t, 0, check)
	for i := range 5 {
		f.must(f.svc.Register(f.ctx, fmt.Sprintf("p%d@example.com", i), "", ip, ""))
	}
	wantAsked(t, f.svc.Register(f.ctx, "x@example.com", "", ip, ""))
	f.must(f.svc.Register(f.ctx, "x@example.com", "", ipOf(1), ""))
	register := func() error { return f.svc.Register(f.ctx, "y@example.com", "", ip, "") }
	f.now = f.now.Add(time.Hour)
	for range 5 {
		f.must(f.withToken(register))
	}
	f.now = f.now.Add(time.Hour)
	wantLimited(t, f.withToken(register), false)
	for i := range 3 {
		f.must(f.svc.Forgot(f.ctx, fmt.Sprintf("p%d@example.com", i), ip, ""))
	}
	wantLimited(t, f.withToken(func() error { return f.svc.Forgot(f.ctx, "x@example.com", ip, "") }), false)
	if len(check.forms) != 5 {
		t.Fatalf("Cloudflare was asked %d times, want 5", len(check.forms))
	}
}

// A check that says no, or cannot be asked, lets nobody in.
func TestHumanCheckRefuses(t *testing.T) {
	f := newCheckedFixture(t, 0, humanchecktest.Fails())
	register := func() error { return f.svc.Register(f.ctx, "x@example.com", "", ip, "") }
	if err := f.withToken(register); !errors.Is(err, kit.ErrHumanCheckFailed) {
		t.Fatalf("failed: %v", err)
	}
	f = newCheckedFixture(t, 0, humanchecktest.Unavailable())
	if err := f.withToken(register); !errors.Is(err, kit.ErrHumanCheckUnavailable) {
		t.Fatalf("unavailable: %v", err)
	}
	if f.svc.Wait(); f.unproven("x@example.com") || f.sent() != 0 {
		t.Fatal("a refused request stored an account or sent a mail")
	}
}

// The threshold keeps its proportion when the day's total changes, so the
// kit's rule that it stays under the total holds for every total.
func TestThresholdFollowsTheTotal(t *testing.T) {
	for _, daily := range []int{0, 100, 109, 1000, 100000} {
		if s := account.SharesOf(daily); s.SignUps/2 < 1 || s.SignUps/2 >= s.SignUps || s.Resets/2 < 1 || s.Resets/2 >= s.Resets {
			t.Errorf("%d a day: %+v", daily, s)
		}
	}
}
