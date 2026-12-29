package demo

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/more-than-code/product-kit/server/visitorchat"
)

const seatCount = 12

func seatSlug(n int) string { return fmt.Sprintf("demo-s%02d", n) }

// timing is every wait of the pool. Tests shorten it.
type timing struct {
	session     time.Duration // how long a visitor holds a seat
	offer       time.Duration // how long a free seat is held for the first in line
	lapse       time.Duration // a place whose page asked nothing this long is given up
	cleanup     time.Duration // counted for a reset when guessing a wait
	status      time.Duration // between status reads of a seat in use
	logs        time.Duration // between log and health reads
	betweenActs time.Duration // between two actions of one seat
	sweep       time.Duration // between resets of a seat nobody uses
	sweepStep   time.Duration // added per seat, so sweeps do not come at once
	retryFirst  time.Duration // after a failed reset, doubled each time
	retryMost   time.Duration
	slowPoll    time.Duration // while a deploy runs longer than a confirm waits
	slowMost    time.Duration
}

var liveTiming = timing{
	session: 10 * time.Minute, offer: time.Minute, lapse: 90 * time.Second, cleanup: time.Minute,
	status: 5 * time.Second, logs: 10 * time.Second, betweenActs: 5 * time.Second,
	sweep: time.Hour, sweepStep: time.Minute, retryFirst: time.Minute, retryMost: 30 * time.Minute,
	slowPoll: 5 * time.Second, slowMost: 10 * time.Minute,
}

const (
	// The agent runs 4 tasks at a time, and a deploy holds its place through
	// the health wait. One place stays free, so the panels keep moving while
	// others deploy.
	maxChanges = 3
	maxReads   = 4
)

// host is what a seat asks of Deploybot (deploybot implements it).
type host interface {
	setImage(ctx context.Context, slug string, v version) error
	onHost(ctx context.Context, slug, tool string, more map[string]any) (confirmed, error)
	status(ctx context.Context, slug string) (entryStatus, error)
	logs(ctx context.Context, slug string) ([]string, error)
	health(ctx context.Context, slug string) (string, time.Time, error)
}

type seatState int

const (
	dirty    seatState = iota // needs a reset before anyone gets it
	cleaning                  // being reset
	free
	taken
)

// seat is one project on the demo host. One goroutine makes all of its calls
// to Deploybot, one after another, so a reset always waits for a running
// deploy. The fields are guarded by pool.mu.
type seat struct {
	n    int
	slug string
	wake chan struct{}

	state   seatState
	tried   bool          // reset at least once since the start, with any result
	resetAt time.Time     // when the next reset is due
	retry   time.Duration // the last wait after a failed reset

	key     sessionKey
	address string // the visitor's, as a limit counts it
	ends    time.Time

	talk  *visitorchat.Conversation // the visitor's chat
	visit *visit                    // what the console keeps for the visitor; nil without the console

	act     *action
	lastAct time.Time
	seen
}

// seen is what the panel shows of a seat. A reset clears it.
type seen struct {
	image             version // stored in the catalog entry, "" when not known
	current, previous version // the version that runs or is stopped, and the good one before it
	container         string  // the container's state, "" before the first read
	last              entryStatus
	health            string
	healthAt          time.Time
	changedAt         time.Time // when the last change of the container ended
	proven            bool      // that change waited for a passed health check
	lines             []string
	checkedAt         time.Time
	logsAt            time.Time
	statusAt          time.Time
}

type actionState string

const (
	waiting    actionState = "waiting"
	running    actionState = "running"
	done       actionState = "done"
	rolledBack actionState = "rolled_back"
	failed     actionState = "failed"
)

type action struct {
	Name    string      `json:"action"`
	Version version     `json:"version,omitempty"`
	State   actionState `json:"state"`
	Slow    bool        `json:"slow,omitempty"`
}

func (a *action) busy() bool { return a != nil && (a.State == waiting || a.State == running) }

type sessionKey [sha256.Size]byte

type pool struct {
	host host
	cfg  config
	time timing
	log  *slog.Logger

	// project is the id of a seat's project. Nil turns the console off.
	project func(slug string) string

	changes, reads chan struct{}

	mu    sync.Mutex
	ready bool // the demo account is signed in and checked
	seats []*seat
	line  []*place
}

func newPool(cfg config, h host, t timing, log *slog.Logger) *pool {
	p := &pool{host: h, cfg: cfg, time: t, log: log, changes: make(chan struct{}, maxChanges), reads: make(chan struct{}, maxReads)}
	for n := 1; n <= seatCount; n++ {
		p.seats = append(p.seats, &seat{n: n, slug: seatSlug(n), wake: make(chan struct{}, 1)})
	}
	return p
}

// run works every seat until ctx ends.
func (p *pool) run(ctx context.Context) {
	var wg sync.WaitGroup
	for _, s := range p.seats {
		wg.Go(func() {
			for ctx.Err() == nil {
				wait := p.step(ctx, s)
				if wait <= 0 {
					continue
				}
				t := time.NewTimer(wait)
				select {
				case <-ctx.Done():
				case <-s.wake:
				case <-t.C:
				}
				t.Stop()
			}
		})
	}
	wg.Wait()
}

func (s *seat) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// setReady opens or shuts the pool. Shut, every seat is due for a reset again.
func (p *pool) setReady(ready bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ready == ready {
		return
	}
	p.ready = ready
	p.settle(time.Now())
	for _, s := range p.seats {
		if !ready {
			s.release(time.Now())
			s.tried = false
		}
		s.poke()
	}
}

// release takes the seat from its visitor. The seat's goroutine resets it
// once the call it is in has ended.
func (s *seat) release(now time.Time) {
	s.state, s.resetAt, s.retry = dirty, now, 0
	if s.talk != nil {
		s.talk.End()
	}
	s.key, s.address, s.ends, s.talk, s.visit = sessionKey{}, "", time.Time{}, nil, nil
}

// step does the most urgent thing a seat needs and returns how long the seat
// can rest; zero means look again now.
func (p *pool) step(ctx context.Context, s *seat) time.Duration {
	p.mu.Lock()
	now := time.Now()
	if s.state == taken && !now.Before(s.ends) {
		s.release(now)
	}
	switch {
	case !p.ready:
		p.mu.Unlock()
		return time.Hour // setReady wakes the seat
	case s.state != taken:
		wait := s.resetAt.Sub(now)
		if wait > 0 {
			p.mu.Unlock()
			return wait
		}
		if s.state == free && p.offered(now) {
			p.mu.Unlock()
			return p.time.offer // the sweep must not take a seat held for someone in line
		}
		s.state = cleaning
		p.mu.Unlock()
		p.reset(ctx, s)
		return 0
	case s.act.busy():
		a := *s.act
		p.mu.Unlock()
		p.perform(ctx, s, a)
		return 0
	}
	statusIn := s.statusAt.Add(p.time.status).Sub(now)
	endsIn := s.ends.Sub(now)
	p.mu.Unlock()
	if statusIn > 0 {
		return min(statusIn, endsIn)
	}
	p.look(ctx, s)
	return 0
}

func acquire(ctx context.Context, slots chan struct{}) (release func(), err error) {
	select {
	case slots <- struct{}{}:
		return func() { <-slots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// reset takes the seat's containers off the host and puts the entry back on
// version 1. Removing first matters: until then the old visitor's app answers
// at the address the next one gets.
func (p *pool) reset(ctx context.Context, s *seat) {
	err := p.clean(ctx, s.slug)
	if ctx.Err() != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	s.tried, s.act, s.lastAct, s.seen = true, nil, time.Time{}, seen{image: v1}
	if err == nil {
		s.state, s.retry = free, 0
		s.resetAt = now.Add(p.time.sweep + time.Duration(s.n)*p.time.sweepStep)
		return
	}
	s.retry = min(max(2*s.retry, p.time.retryFirst), p.time.retryMost)
	s.state, s.resetAt = dirty, now.Add(s.retry)
	s.image = ""
	p.log.Warn("a seat could not be reset", "seat", s.slug, "err", err, "again_in", s.retry)
}

func (p *pool) clean(ctx context.Context, slug string) error {
	done, err := acquire(ctx, p.changes)
	if err != nil {
		return err
	}
	defer done()
	if _, err := p.host.onHost(ctx, slug, "remove_entry", nil); err != nil {
		return err
	}
	return p.host.setImage(ctx, slug, v1)
}

// perform runs the visitor's action and records how it ended.
func (p *pool) perform(ctx context.Context, s *seat, a action) {
	free, err := acquire(ctx, p.changes)
	if err != nil {
		return
	}
	defer free()
	p.update(s, func() { s.act.State = running })
	state := failed
	switch a.Name {
	case "deploy":
		state, err = p.deploy(ctx, s, a.Version)
	case "rollback":
		state, err = p.rollBack(ctx, s)
	default:
		_, err = p.host.onHost(ctx, s.slug, a.Name+"_entry", nil)
		if err == nil {
			state = done
		}
	}
	if err != nil {
		p.log.Warn("an action failed", "seat", s.slug, "action", a.Name, "version", a.Version, "err", err)
	}
	p.update(s, func() {
		s.act.State, s.act.Slow = state, false
		s.changedAt = time.Now()
		s.proven = state != failed && (a.Name == "deploy" || a.Name == "rollback")
		if a.Name == "remove" && state == done {
			s.current, s.previous, s.container, s.lines = "", "", "missing", nil
		}
		s.statusAt, s.logsAt = time.Time{}, time.Time{} // read both again now
	})
}

func (p *pool) update(s *seat, f func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f()
}

func (p *pool) deploy(ctx context.Context, s *seat, v version) (actionState, error) {
	p.mu.Lock()
	stored := s.image
	p.mu.Unlock()
	if stored != v {
		// Unknown until the change is confirmed: a failed one is made again.
		p.update(s, func() { s.image = "" })
		if err := p.host.setImage(ctx, s.slug, v); err != nil {
			return failed, err
		}
		p.update(s, func() { s.image = v })
	}
	return p.change(ctx, s, v, "deploy_entry", nil)
}

func (p *pool) rollBack(ctx context.Context, s *seat) (actionState, error) {
	p.mu.Lock()
	v := s.previous
	p.mu.Unlock()
	return p.change(ctx, s, v, "rollback_entry", map[string]any{"digest": p.cfg.Digests[v]})
}

// change replaces the seat's container by version v and waits for the result.
func (p *pool) change(ctx context.Context, s *seat, v version, tool string, more map[string]any) (actionState, error) {
	out, err := p.host.onHost(ctx, s.slug, tool, more)
	if err != nil {
		return failed, err
	}
	outcome := ""
	if out.Deploy != nil {
		outcome = out.Deploy.Outcome
	} else if outcome, err = p.outwait(ctx, s, v, out.EndsBy); err != nil {
		return failed, err
	}
	switch outcome {
	case "succeeded", "unchanged":
		p.update(s, func() {
			if s.current != v {
				s.previous, s.current = s.current, v
			}
		})
		return done, nil
	case "rolled_back":
		return rolledBack, nil
	}
	// A version that fails its health check with nothing to go back to is the
	// demo working as told, so this is not logged as an error.
	return failed, nil
}

// outwait follows a deploy that runs longer than a confirm waits. A status
// read answers only when the host is done with the entry.
func (p *pool) outwait(ctx context.Context, s *seat, v version, endsBy *string) (string, error) {
	p.update(s, func() { s.act.Slow = true })
	last := time.Now().Add(p.time.slowMost)
	if endsBy != nil {
		if t, err := time.Parse(time.RFC3339, *endsBy); err == nil && t.Before(last) {
			last = t.Add(p.time.slowPoll)
		}
	}
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(p.time.slowPoll):
		}
		st, err := p.host.status(ctx, s.slug)
		if err == nil {
			switch p.cfg.versionOf(st.Digest) {
			case v:
				if st.State == "running" {
					return "succeeded", nil
				}
				return "failed", nil
			case "":
				return "failed", nil
			}
			return "rolled_back", nil
		}
		if !time.Now().Before(last) {
			return "", errors.New("the deploy did not end in time")
		}
	}
}

// look reads what the panel shows. A failed read keeps the last answer.
func (p *pool) look(ctx context.Context, s *seat) {
	free, err := acquire(ctx, p.reads)
	if err != nil {
		return
	}
	defer free()
	st, err := p.host.status(ctx, s.slug)
	now := time.Now()
	p.mu.Lock()
	s.statusAt = now
	if err == nil {
		s.container, s.last, s.checkedAt = st.State, st, now
		if v := p.cfg.versionOf(st.Digest); v != "" && st.State != "missing" {
			s.current = v
		} else {
			s.current = ""
		}
	}
	there := s.container != "" && s.container != "missing"
	logsDue := now.Sub(s.logsAt) >= p.time.logs
	p.mu.Unlock()
	if err != nil {
		p.log.Warn("a seat's status could not be read", "seat", s.slug, "err", err)
		return
	}
	if !logsDue {
		return
	}
	var lines []string
	var health string
	var healthAt time.Time
	if there {
		if lines, err = p.host.logs(ctx, s.slug); err == nil {
			health, healthAt, err = p.host.health(ctx, s.slug)
		}
		if err != nil {
			p.log.Warn("a seat's logs or health could not be read", "seat", s.slug, "err", err)
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	s.logsAt = time.Now()
	if err == nil {
		s.lines, s.health, s.healthAt = lines, health, healthAt
	}
}

// Refusals of the pool; server.go gives each its answer.
var (
	errClosed   = errors.New("closed")
	errLineFull = errors.New("line_full")
	errNoPlace  = errors.New("no_place")
	errHasSeat  = errors.New("has_seat")
	errBusy     = errors.New("busy")
	errTooSoon  = errors.New("too_soon")
	errNothing  = errors.New("nothing_deployed")
	errNoOlder  = errors.New("nothing_to_roll_back")
	errNoAccess = errors.New("no_session")
)

// open reports whether seats can be given out at all, and whether a visitor
// who comes now gets one without waiting.
func (p *pool) open() (open, anyFree bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.settle(time.Now())
	return p.cfg.Open && p.ready, p.freeSeat() != nil && len(p.line) == 0
}

// visited reports whether Deploybot can be asked, and whether anyone has a
// seat now.
func (p *pool) visited() (ready, visited bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ready, slices.ContainsFunc(p.seats, func(s *seat) bool { return s.state == taken && time.Now().Before(s.ends) })
}

// freeSeat waits until every seat was reset once after a start, so nobody
// gets a seat while leftovers of the last run may still use the host.
func (p *pool) freeSeat() *seat {
	var found *seat
	for _, s := range p.seats {
		if !s.tried {
			return nil
		}
		if found == nil && s.state == free {
			found = s
		}
	}
	return found
}

// holds reports whether address has a seat or a place in line now.
func (p *pool) holds(address string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.settle(time.Now())
	return p.holder(address)
}

func (p *pool) holder(address string) bool {
	for _, s := range p.seats {
		if s.state == taken && s.address == address && time.Now().Before(s.ends) {
			return true
		}
	}
	return slices.ContainsFunc(p.line, func(w *place) bool { return w.address == address })
}

// find is the seat a session's secret opens, or nil. It is the only way from a
// request to a seat. The caller holds mu.
func (p *pool) find(token string) *seat {
	if token == "" {
		return nil
	}
	key := sha256.Sum256([]byte(token))
	for _, s := range p.seats {
		if s.state == taken && s.key == key && time.Now().Before(s.ends) {
			return s
		}
	}
	return nil
}

// end gives the seat back, or the place in line.
func (p *pool) end(token string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if i := p.placeOf(token); i >= 0 {
		p.line = slices.Delete(p.line, i, i+1)
		return nil
	}
	s := p.find(token)
	if s == nil {
		return errNoAccess
	}
	s.release(time.Now())
	s.poke()
	return nil
}

// start queues an action for the session's own seat.
func (p *pool) start(token, name string, v version) (retry time.Duration, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.find(token)
	if s == nil {
		return 0, errNoAccess
	}
	if s.act.busy() {
		return 0, errBusy
	}
	if wait := time.Until(s.lastAct.Add(p.time.betweenActs)); wait > 0 {
		return wait, errTooSoon
	}
	switch {
	case name == "rollback" && s.previous == "":
		return 0, errNoOlder
	case name != "deploy" && (s.container == "" || s.container == "missing"):
		return 0, errNothing
	}
	s.act, s.lastAct = &action{Name: name, Version: v, State: waiting}, time.Now()
	s.poke()
	return 0, nil
}

// panel is what the page shows of the visitor's own seat.
type panel struct {
	Address   string     `json:"address"`
	EndsAt    time.Time  `json:"ends_at"`
	Seconds   int        `json:"seconds_left"` // for a page whose clock is wrong
	Container string     `json:"container"`    // running, exited, missing …; "" before the first read
	Version   version    `json:"version,omitempty"`
	Previous  version    `json:"previous,omitempty"`
	Health    string     `json:"health,omitempty"` // up, down or checking, while it runs
	Action    *action    `json:"action"`
	Lines     []string   `json:"lines"`
	CheckedAt *time.Time `json:"checked_at"`
	Console   string     `json:"console,omitempty"` // the seat's project in the console, when it is on
}

func (p *pool) panel(token string) *panel {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.find(token)
	if s == nil {
		return nil
	}
	out := &panel{
		Address: fmt.Sprintf("https://s%02d.%s", s.n, p.cfg.SeatDomain), EndsAt: s.ends.UTC(), Seconds: int(time.Until(s.ends).Seconds()),
		Container: s.container, Version: s.current, Previous: s.previous, Lines: append([]string{}, s.lines...),
	}
	if s.container == "running" {
		out.Health = s.healthNow()
	}
	if s.visit != nil {
		out.Console = consolePrefix + s.visit.project
	}
	if s.act != nil {
		a := *s.act
		out.Action = &a
	}
	if !s.checkedAt.IsZero() {
		at := s.checkedAt.UTC()
		out.CheckedAt = &at
	}
	return out
}

// healthNow prefers a report made after the last change. Before one arrives, a
// finished deploy has itself waited for a passed health check.
func (s *seat) healthNow() string {
	switch {
	case s.healthAt.After(s.changedAt) && (s.health == "up" || s.health == "down"):
		return s.health
	case s.proven:
		return "up"
	}
	return "checking"
}
