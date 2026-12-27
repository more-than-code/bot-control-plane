package demo

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// startPool runs a pool over bot in a synctest bubble, past its first sweep.
func startPool(t *testing.T, bot *fakeBot) *pool {
	t.Helper()
	p := newPool(bot.cfg, bot, liveTiming, quiet)
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		p.run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-stopped
	})
	p.setReady(true)
	return p
}

var errNoSeat = errors.New("no seat")

// take is enter for a test about seats: it does not wait in line.
func (p *pool) take(address string) (string, error) {
	token, seated, err := p.enter(address)
	if err == nil && !seated {
		_ = p.end(token)
		return "", errNoSeat
	}
	return token, err
}

func mustTake(t *testing.T, p *pool, address string) string {
	t.Helper()
	token, err := p.take(address)
	if err != nil {
		t.Fatalf("take(%s): %v", address, err)
	}
	return token
}

func seatOf(p *pool, token string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if s := p.find(token); s != nil {
		return s.slug
	}
	return ""
}

// act starts an action and waits d.
func act(t *testing.T, p *pool, token, name string, v version, d time.Duration) *panel {
	t.Helper()
	if _, err := p.start(token, name, v); err != nil {
		t.Fatalf("%s %s: %v", name, v, err)
	}
	time.Sleep(d)
	out := p.panel(token)
	if out == nil {
		t.Fatalf("%s %s: the seat is gone", name, v)
	}
	return out
}

func TestSweepAtStartComesBeforeTheFirstSeat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bot := newFakeBot(testConfig())
		bot.readTime = time.Second
		bot.failRemove["demo-s05"] = 1
		p := startPool(t, bot)
		time.Sleep(time.Second + time.Millisecond) // three of twelve are clean
		if _, err := p.take("a"); err != errNoSeat {
			t.Fatalf("a seat was given out during the sweep: %v", err)
		}
		time.Sleep(10 * time.Second)
		for n := 1; n <= seatCount; n++ {
			slug := seatSlug(n)
			b := bot.box(slug)
			if n == 5 {
				if b.container == "" {
					t.Fatal("seat 5 was reset although its remove failed")
				}
				continue
			}
			if b.container != "" || b.image != bot.cfg.Digests[v1] {
				t.Errorf("%s was not reset: %+v", slug, b)
			}
			remove := slices.Index(bot.calls, slug+" remove_entry")
			if set := slices.Index(bot.calls, slug+" set_entry_image v1"); remove < 0 || set < remove {
				t.Errorf("%s: remove at %d, set image at %d", slug, remove, set)
			}
		}
		for i := range seatCount - 1 {
			if slug := seatOf(p, mustTake(t, p, fmt.Sprint(i))); slug == "demo-s05" {
				t.Fatal("a seat that could not be reset was given out")
			}
		}
		if _, err := p.take("one more"); err != errNoSeat {
			t.Fatalf("the twelfth seat: %v", err)
		}
		time.Sleep(time.Minute) // the second try works
		mustTake(t, p, "one more")
		if _, err := p.take("thirteen"); err != errNoSeat {
			t.Fatalf("a thirteenth visitor: %v", err)
		}
	})
}

func TestResetRetriesGrowToHalfAnHour(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bot := newFakeBot(testConfig())
		bot.failRemove["demo-s01"] = 1000
		startPool(t, bot)
		// 0, +1, +2, +4, +8, +16, +30, +30 minutes.
		for _, step := range []struct {
			at    time.Duration
			tries int
		}{{30 * time.Second, 1}, {61 * time.Second, 2}, {30 * time.Minute, 5}, {32 * time.Minute, 6}, {62 * time.Minute, 7}, {92 * time.Minute, 8}} {
			time.Sleep(step.at - time.Since(start(t)))
			if got := bot.called("demo-s01 remove_entry"); got != step.tries {
				t.Errorf("after %s: %d tries, want %d", step.at, got, step.tries)
			}
		}
	})
}

// start is the synctest bubble's first instant.
func start(*testing.T) time.Time { return time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC) }

func TestHourlySweepOfSeatsNobodyUses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bot := newFakeBot(testConfig())
		startPool(t, bot)
		time.Sleep(59 * time.Minute)
		if got := bot.called("demo-s03 remove_entry"); got != 1 {
			t.Fatalf("%d resets in the first hour", got)
		}
		time.Sleep(20 * time.Minute)
		for n := 1; n <= seatCount; n++ {
			if got := bot.called(seatSlug(n) + " remove_entry"); got != 2 {
				t.Errorf("%s: %d resets after the hourly sweep, want 2", seatSlug(n), got)
			}
		}
	})
}

func TestStory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bot := newFakeBot(testConfig())
		bot.deployTime = 8 * time.Second
		p := startPool(t, bot)
		time.Sleep(time.Minute)
		me := mustTake(t, p, "a")
		slug := seatOf(p, me)
		time.Sleep(time.Second)
		if got := p.panel(me); got.Container != "missing" || got.Address != "https://s01.demo.example.com" || got.Action != nil {
			t.Fatalf("a fresh seat: %+v", got)
		}
		if _, err := p.start(me, "restart", ""); err != errNothing {
			t.Fatalf("restart of nothing: %v", err)
		}
		if _, err := p.start(me, "rollback", ""); err != errNoOlder {
			t.Fatalf("rollback of nothing: %v", err)
		}

		if _, err := p.start(me, "deploy", v1); err != nil {
			t.Fatal(err)
		}
		time.Sleep(3 * time.Second)
		if got := p.panel(me); got.Action.State != running {
			t.Fatalf("during the deploy: %+v", got.Action)
		}
		if _, err := p.start(me, "stop", ""); err != errBusy {
			t.Fatalf("a second action during a deploy: %v", err)
		}
		time.Sleep(6 * time.Second)
		got := p.panel(me)
		if got.Action.State != done || got.Version != v1 || got.Container != "running" || got.Health != "up" || !slices.Equal(got.Lines, []string{"serving v1"}) {
			t.Fatalf("after v1: %+v %+v", got, got.Action)
		}
		if got = act(t, p, me, "deploy", v2, 10*time.Second); got.Version != v2 || got.Previous != v1 {
			t.Fatalf("after v2: %+v", got)
		}
		// The broken version is replaced by the one before it, by itself.
		got = act(t, p, me, "deploy", broken, 10*time.Second)
		if got.Action.State != rolledBack || got.Version != v2 || got.Previous != v1 || got.Container != "running" || got.Health != "up" {
			t.Fatalf("after broken: %+v %+v", got, got.Action)
		}
		if got = act(t, p, me, "rollback", "", 10*time.Second); got.Version != v1 || got.Previous != v2 {
			t.Fatalf("after the rollback: %+v", got)
		}
		if got = act(t, p, me, "stop", "", 6*time.Second); got.Container != "exited" || got.Health != "" {
			t.Fatalf("after stop: %+v", got)
		}
		if got = act(t, p, me, "restart", "", 6*time.Second); got.Container != "running" || got.Health != "checking" {
			t.Fatalf("after restart: %+v", got)
		}
		if got = act(t, p, me, "remove", "", 6*time.Second); got.Container != "missing" || got.Version != "" || got.Previous != "" || len(got.Lines) != 0 {
			t.Fatalf("after remove: %+v", got)
		}
		if got = act(t, p, me, "deploy", broken, 10*time.Second); got.Action.State != failed {
			t.Fatalf("broken with nothing before it: %+v", got.Action)
		}

		if err := p.end(me); err != nil {
			t.Fatal(err)
		}
		if p.panel(me) != nil || p.end(me) != errNoAccess {
			t.Fatal("the session still opens the seat after End")
		}
		time.Sleep(time.Second)
		if b := bot.box(slug); b.container != "" || b.image != bot.cfg.Digests[v1] {
			t.Fatalf("after End the seat is %+v", b)
		}
	})
}

func TestActionsAreFiveSecondsApart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := startPool(t, newFakeBot(testConfig()))
		time.Sleep(time.Minute)
		me := mustTake(t, p, "a")
		act(t, p, me, "deploy", v1, 2*time.Second)
		if wait, err := p.start(me, "stop", ""); err != errTooSoon || wait != 3*time.Second {
			t.Fatalf("2 seconds later: %v %v", wait, err)
		}
		time.Sleep(3 * time.Second)
		if _, err := p.start(me, "stop", ""); err != nil {
			t.Fatal(err)
		}
	})
}

func TestSeatEndsAfterTenMinutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bot := newFakeBot(testConfig())
		p := startPool(t, bot)
		time.Sleep(time.Minute)
		me := mustTake(t, p, "a")
		slug := seatOf(p, me)
		act(t, p, me, "deploy", v2, time.Second)
		if _, err := p.take("a"); err != errHasSeat {
			t.Fatalf("a second seat for one address: %v", err)
		}
		time.Sleep(9*time.Minute + 58*time.Second)
		if p.panel(me) == nil {
			t.Fatal("the seat ended early")
		}
		time.Sleep(2 * time.Second)
		if p.panel(me) != nil {
			t.Fatal("the seat did not end")
		}
		if b := bot.box(slug); b.container != "" || b.image != bot.cfg.Digests[v1] {
			t.Fatalf("an expired seat is %+v", b)
		}
		mustTake(t, p, "a")
	})
}

func TestEndWaitsForARunningDeploy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bot := newFakeBot(testConfig())
		bot.deployTime = 30 * time.Second
		p := startPool(t, bot)
		time.Sleep(time.Minute)
		me := mustTake(t, p, "a")
		slug := seatOf(p, me)
		act(t, p, me, "deploy", v2, 5*time.Second)
		if err := p.end(me); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Second)
		if got := bot.called(slug + " remove_entry"); got != 1 {
			t.Fatalf("%d removes while the deploy ran, want only the first sweep's", got)
		}
		time.Sleep(10 * time.Second)
		if b := bot.box(slug); b.container != "" || bot.called(slug+" remove_entry") != 2 {
			t.Fatalf("after the deploy ended: %+v", b)
		}
	})
}

func TestDeployThatOutlastsItsConfirm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bot := newFakeBot(testConfig())
		p := startPool(t, bot)
		time.Sleep(time.Minute)
		me := mustTake(t, p, "a")
		act(t, p, me, "deploy", v1, 6*time.Second)
		bot.mu.Lock()
		bot.slow = true
		bot.mu.Unlock()
		if got := act(t, p, me, "deploy", v2, 4*time.Second); got.Action.State != running || !got.Action.Slow {
			t.Fatalf("while it runs on: %+v", got.Action)
		}
		time.Sleep(10 * time.Second)
		if got := p.panel(me); got.Action.State != done || got.Action.Slow || got.Version != v2 || got.Previous != v1 {
			t.Fatalf("once it ended: %+v %+v", got, got.Action)
		}
		if got := act(t, p, me, "deploy", broken, 10*time.Second); got.Action.State != rolledBack || got.Version != v2 {
			t.Fatalf("a slow broken deploy: %+v %+v", got, got.Action)
		}
	})
}

// Twelve seats in use and four of them deploying slowly: the agent takes 4
// tasks at a time and queues 16, and refuses the rest as busy.
func TestTwelveSeatsWithFourSlowDeploys(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bot := newFakeBot(testConfig())
		bot.readTime = 300 * time.Millisecond
		bot.deployTime = 45 * time.Second
		p := startPool(t, bot)
		time.Sleep(time.Minute)
		var all []string
		for i := range seatCount {
			all = append(all, mustTake(t, p, fmt.Sprint(i)))
		}
		time.Sleep(10 * time.Second)
		for _, token := range all[:4] {
			if _, err := p.start(token, "deploy", v2); err != nil {
				t.Fatal(err)
			}
		}
		for range 12 {
			time.Sleep(5 * time.Second)
			for i, token := range all[4:] {
				if age := time.Since(*p.panel(token).CheckedAt); age > 15*time.Second {
					t.Fatalf("seat %d of those not deploying was last read %s ago", i+5, age)
				}
			}
		}
		time.Sleep(40 * time.Second)
		for i, token := range all[:4] {
			if got := p.panel(token); got.Action.State != done || got.Version != v2 {
				t.Errorf("slow deploy %d: %+v", i+1, got.Action)
			}
		}
		if bot.most > maxChanges+maxReads {
			t.Errorf("%d tasks were on the host at once", bot.most)
		}
	})
}

func TestGrantLostClosesThePool(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := startPool(t, newFakeBot(testConfig()))
		time.Sleep(time.Minute)
		me := mustTake(t, p, "a")
		p.setReady(false)
		if open, _ := p.open(); open || p.panel(me) != nil {
			t.Fatal("the pool is still open")
		}
		if _, err := p.take("b"); err != errClosed {
			t.Fatalf("take: %v", err)
		}
		p.setReady(true)
		time.Sleep(time.Second)
		mustTake(t, p, "b")
	})
}

func TestOneSessionCannotReachAnotherSeat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bot := newFakeBot(testConfig())
		p := startPool(t, bot)
		time.Sleep(time.Minute)
		a, b := mustTake(t, p, "a"), mustTake(t, p, "b")
		if a == b || seatOf(p, a) == seatOf(p, b) {
			t.Fatal("two visitors share a seat")
		}
		act(t, p, a, "deploy", v2, 6*time.Second)
		if got := p.panel(b); got.Container != "missing" || got.Action != nil {
			t.Fatalf("the other seat changed: %+v", got)
		}
		if _, err := p.start(strings.ToLower(a), "stop", ""); err != errNoAccess {
			t.Fatalf("a wrong token: %v", err)
		}
	})
}
