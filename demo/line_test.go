package demo

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// fullPool is a pool whose twelve seats are taken by s0 to s11, a second apart.
func fullPool(t *testing.T) (*pool, []string) {
	t.Helper()
	p := startPool(t, newFakeBot(testConfig()))
	time.Sleep(time.Minute)
	var all []string
	for i := range seatCount {
		all = append(all, mustTake(t, p, fmt.Sprint("s", i)))
		time.Sleep(time.Second)
	}
	return p, all
}

func mustWait(t *testing.T, p *pool, address string) string {
	t.Helper()
	token, seated, err := p.enter(address)
	if err != nil || seated {
		t.Fatalf("enter(%s): seated %v, %v", address, seated, err)
	}
	return token
}

// poll keeps the pages of tokens asking for d, as open pages do.
func poll(p *pool, d time.Duration, tokens ...string) {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(3 * time.Second) {
		for _, token := range tokens {
			p.waits(token)
		}
	}
}

func TestLineIsFirstComeFirstServed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, seats := fullPool(t)
		a, b := mustWait(t, p, "a"), mustWait(t, p, "b")
		if _, _, err := p.enter("a"); err != errHasSeat {
			t.Fatalf("a second place for one address: %v", err)
		}
		if _, _, err := p.enter("s3"); err != errHasSeat {
			t.Fatalf("a place beside a seat: %v", err)
		}
		if w := p.waits(b); w.Place != 2 || w.Offer != nil {
			t.Fatalf("b waits as %+v", w)
		}
		if _, err := p.claim(a); err != errNoPlace {
			t.Fatalf("a seat before their turn: %v", err)
		}
		if _, err := p.start(a, "deploy", v1); err != errNoAccess || p.panel(a) != nil {
			t.Fatalf("a place opened a seat: %v", err)
		}
		if err := p.end(seats[4]); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		if w := p.waits(a); w.Place != 1 || w.Offer == nil || *w.Offer != 60 {
			t.Fatalf("a's turn: %+v", w)
		}
		if w := p.waits(b); w.Offer != nil {
			t.Fatal("one seat is held for two people")
		}
		// A newcomer goes to the end, though a seat is free.
		if _, free := p.open(); free {
			t.Fatal("a newcomer would jump the line")
		}
		c := mustWait(t, p, "c")
		if w := p.waits(c); w.Place != 3 {
			t.Fatalf("c waits as %+v", w)
		}
		if _, err := p.claim(b); err != errNoPlace {
			t.Fatalf("b took a's seat: %v", err)
		}
		token, err := p.claim(a)
		if err != nil || token == a || seatOf(p, token) != "demo-s05" {
			t.Fatalf("a's seat: %q, %v", seatOf(p, token), err)
		}
		if _, err := p.claim(a); err != errNoPlace {
			t.Fatalf("a place used twice: %v", err)
		}
		if w := p.waits(b); w.Place != 1 {
			t.Fatalf("b moved to %+v", w)
		}
	})
}

func TestTwoRequestsForOneHeldSeat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, seats := fullPool(t)
		a := mustWait(t, p, "a")
		_ = p.end(seats[0])
		_ = p.end(seats[1])
		time.Sleep(time.Second)
		p.waits(a)
		var wg sync.WaitGroup
		got := make(chan string, 20)
		for range 20 {
			wg.Go(func() {
				if token, err := p.claim(a); err == nil {
					got <- token
				}
			})
		}
		wg.Wait()
		if len(got) != 1 {
			t.Fatalf("%d seats for one place", len(got))
		}
	})
}

func TestOfferPassesToTheNext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, seats := fullPool(t)
		a, b := mustWait(t, p, "a"), mustWait(t, p, "b")
		_ = p.end(seats[0])
		time.Sleep(time.Second)
		poll(p, 57*time.Second, a, b)
		if p.waits(a) == nil || p.waits(b).Offer != nil {
			t.Fatal("the offer did not hold for a minute")
		}
		poll(p, 6*time.Second, a, b)
		if p.waits(a) != nil {
			t.Fatal("an offer nobody took is still held")
		}
		if w := p.waits(b); w.Place != 1 || w.Offer == nil {
			t.Fatalf("the next in line: %+v", w)
		}
	})
}

func TestClosedPageGivesItsPlaceUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _ := fullPool(t)
		gone, hidden, open := mustWait(t, p, "gone"), mustWait(t, p, "hidden"), mustWait(t, p, "open")
		for range 5 { // a browser lets a hidden tab ask once a minute
			p.waits(hidden)
			poll(p, time.Minute, open)
		}
		if p.waits(gone) != nil {
			t.Fatal("a closed page kept its place")
		}
		if w := p.waits(hidden); w == nil || w.Place != 1 {
			t.Fatalf("a hidden tab: %+v", w)
		}
		if w := p.waits(open); w.Place != 2 {
			t.Fatalf("an open page: %+v", w)
		}
		if err := p.end(hidden); err != nil || p.waits(hidden) != nil || p.waits(open).Place != 1 {
			t.Fatal("leaving the line did not work")
		}
	})
}

func TestLineLengthAndWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _ := fullPool(t) // the first seat ends 588 seconds from now
		var all []string
		for i := range maxWaiting {
			all = append(all, mustWait(t, p, fmt.Sprint("w", i)))
		}
		if _, _, err := p.enter("one more"); err != errLineFull {
			t.Fatalf("one too many: %v", err)
		}
		for i, wantMinutes := range map[int]float64{0: 10.8, 1: 10.8, 11: 11, 12: 21.8, 35: 33} {
			if got := float64(p.waits(all[i]).About) / 60; got < wantMinutes-0.2 || got > wantMinutes+0.2 {
				t.Errorf("place %d waits about %.1f minutes, want %.1f", i+1, got, wantMinutes)
			}
		}
	})
}

func TestEveryoneGetsATurnAtFullLength(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _ := fullPool(t)
		var line []string
		for i := range seatCount + 1 {
			line = append(line, mustWait(t, p, fmt.Sprint("w", i)))
		}
		begun, served := time.Now(), 0
		for served < len(line) {
			time.Sleep(3 * time.Second)
			if time.Since(begun) > 25*time.Minute {
				t.Fatalf("only %d of %d got a seat", served, len(line))
			}
			for i, token := range line {
				if w := p.waits(token); w != nil && w.Offer != nil {
					if i != served {
						t.Fatalf("visitor %d came before %d", i, served)
					}
					if _, err := p.claim(token); err != nil {
						t.Fatal(err)
					}
					served++
				}
			}
		}
	})
}

func TestSweepLeavesAHeldSeatAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bot := newFakeBot(testConfig())
		bot.readTime = 20 * time.Second // a slow host: a reset would outlast the offer
		p := newPool(bot.cfg, bot, liveTiming, quiet)
		p.ready = true
		p.seats = p.seats[:1]
		s := p.seats[0]
		s.state, s.tried, s.resetAt = free, true, time.Now().Add(time.Second)
		p.line = []*place{{address: "a", seen: time.Now()}}
		p.settle(time.Now())
		time.Sleep(2 * time.Second)
		if wait := p.step(context.Background(), s); wait <= 0 || s.state != free {
			t.Fatalf("the sweep took the held seat: state %v, wait %v", s.state, wait)
		}
		time.Sleep(time.Minute)
		p.settle(time.Now())
		p.step(context.Background(), s)
		if n := bot.called("demo-s01 remove_entry"); n != 1 {
			t.Fatalf("%d sweeps once nobody was offered it", n)
		}
	})
}

func TestLosingTheGrantEmptiesTheLine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _ := fullPool(t)
		a := mustWait(t, p, "a")
		p.setReady(false)
		p.setReady(true)
		if p.waits(a) != nil {
			t.Fatal("a place outlived the pool")
		}
	})
}

func TestLineOverHTTP(t *testing.T) {
	a := newApp(t, fastTiming, nil)
	a.ready()
	var all []*visitor
	for i := range seatCount {
		v := &visitor{a: a, address: netip.AddrFrom4([4]byte{198, 51, 100, byte(i + 1)}).String()}
		want(t, v.join(), 200, "")
		all = append(all, v)
	}
	line := func(v *visitor) map[string]any {
		l, _ := v.do("GET", "/demo/state", "", nil).body["line"].(map[string]any)
		return l
	}
	one, two := &visitor{a: a, address: "203.0.113.1"}, &visitor{a: a, address: "203.0.113.2"}
	r := one.join()
	want(t, r, 202, "")
	if l, _ := r.body["line"].(map[string]any); l["place"] != 1.0 || l["offer_seconds"] != nil {
		t.Fatalf("joined as %v", r.body)
	}
	place := one.cookie
	want(t, one.join(), 202, "") // a second tab
	if one.cookie != place {
		t.Fatal("a second tab got a new place")
	}
	want(t, two.join(), 202, "")
	want(t, (&visitor{a: a, address: "203.0.113.1"}).join(), 409, "has_seat")
	want(t, one.do("POST", "/demo/action", `{"action":"deploy","version":"v1"}`, nil), 401, "no_session")
	want(t, one.do("POST", "/demo/session", `{"turnstile":""}`, func(r *http.Request) {
		r.Header.Set("Origin", "https://s02.demo.example.com")
	}), 403, "forbidden")

	want(t, all[3].do("POST", "/demo/end", `{}`, nil), 200, "")
	a.until("the first one's turn", func() bool { return line(one)["offer_seconds"] != nil })
	want(t, (&visitor{a: a, address: "203.0.113.3"}).do("POST", "/demo/session", `{"turnstile":""}`, nil), 409, "no_place")
	a.human = errNotHuman // the check is not made again
	r = one.do("POST", "/demo/session", `{"turnstile":""}`, nil)
	want(t, r, 200, "")
	if r.body["address"] != "https://s04.demo.example.com" || one.cookie == place || line(one) != nil {
		t.Fatalf("the held seat: %v", r.body)
	}
	a.human = nil
	if l := line(two); l["place"] != 1.0 {
		t.Fatalf("the second one waits as %v", l)
	}
	want(t, two.do("POST", "/demo/end", `{}`, nil), 200, "")
	if two.cookie != "" || line(two) != nil {
		t.Fatal("the place outlived leaving")
	}
	for range testConfig().JoinsHour - 1 {
		want(t, two.join(), 202, "")
		want(t, two.do("POST", "/demo/end", `{}`, nil), 200, "")
	}
	want(t, two.join(), 429, "rate_limited")
}
