package demo

import (
	"crypto/rand"
	"crypto/sha256"
	"slices"
	"time"

	"github.com/more-than-code/product-kit/server/visitorchat"
)

// maxWaiting is how many visitors can wait, about half an hour's worth.
const maxWaiting = 36

// place is one visitor waiting for a seat. The pool's line holds the places
// in the order people came, guarded by pool.mu.
type place struct {
	key     sessionKey
	address string    // the visitor's, as a limit counts it
	seen    time.Time // the last request of the visitor's page
	offer   time.Time // until when a free seat is held for this visitor; zero while it is not their turn
}

// settle brings the line up to date: a visitor whose page is gone, or who let
// an offer pass, loses the place, and the first in line are offered the free
// seats. Everything that reads or changes the line calls it first, so no
// timer is needed. The caller holds mu.
func (p *pool) settle(now time.Time) {
	if !p.cfg.Open || !p.ready {
		p.line = nil
		return
	}
	p.line = slices.DeleteFunc(p.line, func(w *place) bool {
		if w.offer.IsZero() {
			return now.Sub(w.seen) >= p.time.lapse
		}
		return !now.Before(w.offer)
	})
	open := p.freeSeats()
	for i, w := range p.line {
		if i < open && w.offer.IsZero() {
			w.offer = now.Add(p.time.offer)
		}
	}
}

// freeSeats is how many seats can be given out now.
func (p *pool) freeSeats() int {
	if p.freeSeat() == nil {
		return 0
	}
	n := 0
	for _, s := range p.seats {
		if s.state == free {
			n++
		}
	}
	return n
}

// newToken is a visitor's secret and the digest the pool keeps of it.
func newToken() (string, sessionKey) {
	token := rand.Text() + rand.Text()
	return token, sha256.Sum256([]byte(token))
}

// enter gives address a seat, or the last place in line when none is free or
// others wait already. The secret returned opens either.
func (p *pool) enter(address string) (token string, seated bool, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	p.settle(now)
	switch {
	case !p.cfg.Open || !p.ready:
		return "", false, errClosed
	case p.holder(address):
		return "", false, errHasSeat
	}
	if s := p.freeSeat(); s != nil && len(p.line) == 0 {
		return p.seatFor(s, address, now), true, nil
	}
	if len(p.line) >= maxWaiting {
		return "", false, errLineFull
	}
	token, key := newToken()
	p.line = append(p.line, &place{key: key, address: address, seen: now})
	return token, false, nil
}

// claim takes the seat held for the place token opens and returns the
// session's own, new secret. The place is gone with it, so of two requests
// only the first gets a seat.
func (p *pool) claim(token string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	p.settle(now)
	i := p.placeOf(token)
	if i < 0 || p.line[i].offer.IsZero() {
		return "", errNoPlace
	}
	s := p.freeSeat()
	if s == nil { // not expected: a free seat is not swept while it is offered
		return "", errNoPlace
	}
	address := p.line[i].address
	p.line = slices.Delete(p.line, i, i+1)
	return p.seatFor(s, address, now), nil
}

func (p *pool) seatFor(s *seat, address string, now time.Time) (token string) {
	token, key := newToken()
	s.state, s.key, s.address, s.ends = taken, key, address, now.Add(p.time.session)
	s.talk = visitorchat.NewConversation()
	if p.project != nil {
		s.visit = &visit{slug: s.slug, project: p.project(s.slug), began: now, kept: map[string]keptAnswer{}}
	}
	s.poke()
	return token
}

// placeOf is the index in line of the place token opens, or -1.
func (p *pool) placeOf(token string) int {
	if token == "" {
		return -1
	}
	key := sha256.Sum256([]byte(token))
	return slices.IndexFunc(p.line, func(w *place) bool { return w.key == key })
}

// offered reports whether a free seat is held for someone in line.
func (p *pool) offered(now time.Time) bool {
	return slices.ContainsFunc(p.line, func(w *place) bool { return now.Before(w.offer) })
}

// waitingFor is what the page shows a visitor in line.
type waitingFor struct {
	Place int  `json:"place"`
	About int  `json:"about_seconds"` // a rough guide: people may leave early
	Offer *int `json:"offer_seconds"` // left to take the held seat; null until it is this visitor's turn
}

// waits answers for the visitor's own place, or nil, and notes that their
// page is still there.
func (p *pool) waits(token string) *waitingFor {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	p.settle(now)
	i := p.placeOf(token)
	if i < 0 {
		return nil
	}
	w := p.line[i]
	w.seen = now
	out := &waitingFor{Place: i + 1}
	if !w.offer.IsZero() {
		left := int(w.offer.Sub(now).Seconds())
		out.Offer = &left
		return out
	}
	out.About = int(p.about(i, now).Seconds())
	return out
}

// about guesses how long the visitor with i people ahead waits, as if every
// visitor used the whole time and a seat took p.time.cleanup to clean.
func (p *pool) about(i int, now time.Time) time.Duration {
	ready := make([]time.Time, 0, seatCount)
	for _, s := range p.seats {
		switch s.state {
		case free:
			ready = append(ready, now)
		case taken:
			ready = append(ready, s.ends.Add(p.time.cleanup))
		case cleaning:
			ready = append(ready, now.Add(p.time.cleanup))
		default: // dirty: a failed reset waits for its next try
			ready = append(ready, later(s.resetAt, now).Add(p.time.cleanup))
		}
	}
	for ; ; i-- {
		slices.SortFunc(ready, time.Time.Compare)
		if i == 0 {
			return later(ready[0], now).Sub(now)
		}
		ready[0] = later(ready[0], now).Add(p.time.session + p.time.cleanup)
	}
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
