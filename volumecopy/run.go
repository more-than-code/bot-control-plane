package volumecopy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	askEvery   = 2 * time.Second
	askTimeout = 20 * time.Second
	// askPatience is how long the API may be away, for example during its own
	// deploy, before a run gives up.
	askPatience = 5 * time.Minute
	maxAnswer   = 64 << 10
	endPatience = 20 * time.Second // to tell the API about a failure
	// lostPatience is for work that no longer needs the connection, or that
	// notices its loss, to hand over its result. It only bridges goroutines.
	lostPatience = 2 * time.Second
)

// quiet drops what the HTTP server would print about strangers.
var quiet = log.New(io.Discard, "", 0)

// job is a checked run.
type job struct {
	side, id, path string
	api            *url.URL
	token          string
	timeout        time.Duration
	heartbeat      time.Duration
	maxItems       int64
	reservePct     int64

	// Fixed outside tests.
	dir    string
	listen func() (net.Listener, error)
	https  *http.Client
	ask    time.Duration
	step   func(string)
}

// noRedirects calls the address it was given and no other: a redirect would
// take the token along. The WebSocket uses it as well.
var noRedirects = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func parseJob(getenv func(string) string) (job, error) {
	bad := fail(ReasonConfig, nil)
	j := job{side: getenv(EnvSide), id: getenv(EnvID), path: getenv(EnvPath), token: getenv(EnvAPIToken), dir: VolumeDir,
		https: noRedirects, ask: askEvery,
		listen: func() (net.Listener, error) { return net.Listen("tcp", ":"+strconv.Itoa(ListenPort)) }}
	number := func(name string, low, high int64) int64 {
		n, err := strconv.ParseInt(getenv(name), 10, 64)
		if err != nil || n < low || n > high {
			bad = fail(ReasonConfig, errors.New(name))
			return -1
		}
		return n
	}
	j.timeout = time.Duration(number(EnvTimeoutSec, 1, 3600)) * time.Second // the agent's limit for a job
	j.heartbeat = time.Duration(number(EnvHeartbeatSec, 1, 3600)) * time.Second
	j.maxItems = number(EnvMaxItems, 1, 1<<40)
	j.reservePct = number(EnvReservePct, 0, 1000)
	u, err := url.Parse(getenv(EnvAPILink))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		j.side != SideOld && j.side != SideNew || !validID.MatchString(j.id) || j.token == "" ||
		j.path != "" && !validPath.MatchString(j.path) ||
		j.timeout < 0 || j.heartbeat < 0 || j.maxItems < 0 || j.reservePct < 0 {
		return job{}, bad
	}
	j.api = u
	return j, nil
}

// resultPrefix starts the last output line, from which the API reads a result
// that did not reach it.
const resultPrefix = "result "

// Run does one side of a copy from its environment and prints a line per step
// and the result line, a Report. It returns the exit code. ctx ends when the
// container is told to stop.
func Run(ctx context.Context, getenv func(string) string, stdout io.Writer) int {
	j, err := parseJob(getenv)
	if err != nil {
		return finishRun(stdout, Report{}, err)
	}
	j.step = func(s string) { fmt.Fprintln(stdout, "step", s) }
	rep, err := j.run(ctx)
	return finishRun(stdout, rep, err)
}

func finishRun(stdout io.Writer, rep Report, err error) int {
	code := 0
	if err != nil {
		rep.State, rep.Reason, code = StateFailed, reasonOf(err), 1
	}
	b, _ := json.Marshal(rep) // strings and numbers only
	fmt.Fprintln(stdout, resultPrefix+string(b))
	return code
}

// ParseResult is the Report in a run's output. ok is false without one: the
// run did not get to its end.
func ParseResult(lines []string) (rep Report, ok bool) {
	for i := len(lines) - 1; i >= 0; i-- {
		if line, found := strings.CutPrefix(lines[i], resultPrefix); found {
			err := json.Unmarshal([]byte(line), &rep)
			return rep, err == nil && rep.Valid() && (rep.State == StateDone || rep.State == StateFailed)
		}
	}
	return Report{}, false
}

func reasonOf(err error) Reason {
	var f failure
	if errors.As(err, &f) {
		return f.reason
	}
	return ReasonRead
}

// run does the copy and, if it fails, says so to the API.
func (j job) run(ctx context.Context) (Report, error) {
	limited, cancel := context.WithTimeout(ctx, j.timeout)
	defer cancel()
	key, err := newKey()
	if err != nil {
		return Report{}, fail(ReasonConfig, err)
	}
	rep := Report{State: StateStarted, Key: authorizedKey(key.PublicKey())}
	r := &runner{job: j, key: key, rep: &rep}
	err = r.do(limited)
	if err == nil {
		rep.State = StateDone
	} else {
		switch {
		case ctx.Err() != nil:
			err = fail(ReasonStopped, err)
		case errors.Is(limited.Err(), context.DeadlineExceeded):
			err = fail(ReasonTimeout, err)
		}
		rep.State, rep.Reason = StateFailed, reasonOf(err)
	}
	// Best effort: the result line says the same.
	last, done := context.WithTimeout(context.WithoutCancel(ctx), endPatience)
	defer done()
	if reasonOf(err) != ReasonAPIRefused || err == nil {
		_, _ = j.report(last, rep)
	}
	return rep, err
}

// runner is one side at work.
type runner struct {
	job
	key ssh.Signer
	rep *Report
	// whole ends with the run, not with the connection.
	whole context.Context
}

func (r *runner) do(ctx context.Context) error {
	root, err := os.OpenRoot(r.dir)
	if err != nil {
		return fail(ReasonRead, err)
	}
	defer root.Close()
	r.step("start")
	a, err := r.next(ctx, DoConnect)
	if err != nil {
		return err
	}
	t := &target{root: root, id: r.id, max: r.maxItems, reservePct: r.reservePct}
	if a.Do != DoConnect {
		return r.end(t, a.Do) // a later run that only finishes, empties or stops
	}
	r.step("connect")
	l, err := during(ctx, r, &progress{}, func() (*link, error) { return r.connect(ctx, a) })
	if err != nil {
		return err
	}
	defer l.close()
	// Until both sides are through, whatever waits ends with the connection,
	// and the connection ends with the run.
	r.whole = ctx
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go func() {
		_ = l.conn.Wait()
		cancel(fail(ReasonLost, nil))
	}()
	defer context.AfterFunc(ctx, l.close)()
	go l.heartbeat(ctx, r.heartbeat)

	if r.side == SideOld {
		return r.old(ctx, &source{root: root, max: r.maxItems}, l)
	}
	return r.new(ctx, t, l)
}

// old reads the volume and never writes to it: the container has it read-only.
func (r *runner) old(ctx context.Context, s *source, l *link) error {
	r.step("check")
	need, counts, err := s.survey()
	if err != nil {
		return err
	}
	r.rep.Counts = counts
	if err := writeJSON(l, frameSurvey, need); err != nil {
		return fail(ReasonLost, err)
	}
	if err := peerVerdict(l); err != nil {
		return err
	}
	r.rep.State = StateChecked
	if a, err := r.next(ctx, DoCopy); err != nil || a.Do != DoCopy {
		return err
	}
	var ready struct{}
	if err := readJSON(l, frameGo, &ready); err != nil {
		return err
	}
	r.step("copy")
	r.rep.State = StateCopying
	var p progress
	counts, err = during(ctx, r, &p, func() (Counts, error) {
		c, err := s.send(l, &p)
		if err != nil {
			return c, err
		}
		return c, peerVerdict(l)
	})
	if err != nil {
		return err
	}
	r.step("look again")
	if counts.Changed, err = s.lookAgain(); err != nil {
		return err
	}
	r.rep.State, r.rep.Counts = StateCopied, counts
	_, err = r.next(r.whole, DoStop)
	return err
}

// new fills the volume.
func (r *runner) new(ctx context.Context, t *target, l *link) error {
	r.step("check")
	var need survey
	if err := readJSON(l, frameSurvey, &need); err != nil {
		return err
	}
	if err := r.verdict(l, t.check(need)); err != nil {
		return err
	}
	r.rep.State = StateChecked
	a, err := r.next(ctx, DoCopy)
	if err != nil {
		return err
	}
	if a.Do != DoCopy {
		return r.end(t, a.Do)
	}
	r.step("copy")
	r.rep.State = StateCopying
	var p progress
	counts, err := during(ctx, r, &p, func() (Counts, error) {
		if err := t.mark(); err != nil {
			return Counts{}, err
		}
		if err := writeJSON(l, frameGo, struct{}{}); err != nil {
			return Counts{}, fail(ReasonLost, err)
		}
		sent, err := t.receive(l, &p)
		if err != nil {
			return Counts{}, r.verdict(l, err)
		}
		r.step("compare")
		c, err := t.compare(sent)
		return c, r.verdict(l, err)
	})
	if err != nil {
		return err
	}
	r.rep.State, r.rep.Counts = StateCopied, counts
	// The old side may end first, once it has looked again.
	if a, err = r.next(r.whole, DoFinish, DoEmpty); err != nil {
		return err
	}
	return r.end(t, a.Do)
}

// end does the last thing the API asks for. Without its word nothing is
// removed: an unfinished copy keeps its marker, and the API starts another
// run to clean up.
func (r *runner) end(t *target, do Do) error {
	r.step(string(do))
	if r.side != SideNew {
		return nil
	}
	switch do {
	case DoFinish:
		return t.finish()
	case DoEmpty:
		return t.empty()
	}
	return nil
}

// verdict tells the old side how a step went, and returns err.
func (r *runner) verdict(l *link, err error) error {
	v := verdict{}
	if err != nil {
		v.Reason = reasonOf(err)
	}
	if sent := writeJSON(l, frameVerdict, v); sent != nil && err == nil {
		return fail(ReasonLost, sent)
	}
	return err
}

// peerVerdict waits for the new side's verdict. The new side reports its own
// reason, so this side only says that the other one ended.
func peerVerdict(l io.Reader) error {
	var v verdict
	if err := readJSON(l, frameVerdict, &v); err != nil {
		return err
	}
	if v.Reason != "" {
		return fail(ReasonPeer, nil)
	}
	return nil
}

func (r *runner) connect(ctx context.Context, a Answer) (*link, error) {
	if r.path != "" {
		ca, err := parseKey(a.SigningKey)
		if err != nil {
			return nil, err
		}
		ln, err := r.listen()
		if err != nil {
			return nil, fail(ReasonConnect, err)
		}
		return newListener(r.path, r.id, r.key, ca).accept(ctx, ln)
	}
	peer, err := parseKey(a.PeerKey)
	if err != nil {
		return nil, err
	}
	signer, err := certSigner(a.Certificate, r.key)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(a.URL)
	if err != nil || u.Scheme != "https" || !validPath.MatchString(u.Path) {
		return nil, fail(ReasonAPI, err)
	}
	return dialer{url: a.URL, id: r.id, key: signer, peer: peer, https: r.https}.dial(ctx)
}

// next reports the state until the API says one of want, or to end.
func (r *runner) next(ctx context.Context, want ...Do) (Answer, error) {
	for {
		a, err := r.report(ctx, *r.rep)
		if err != nil {
			return a, cause(ctx, err)
		}
		if a.Do == DoStop || a.Do == DoFinish || a.Do == DoEmpty {
			return a, nil
		}
		for _, w := range want {
			if a.Do == w {
				return a, nil
			}
		}
		select {
		case <-ctx.Done():
			return Answer{}, cause(ctx, ctx.Err())
		case <-time.After(r.ask):
		}
	}
}

// cause prefers why the run's context ended over the error that it led to.
func cause(ctx context.Context, err error) error {
	if f := (failure{}); errors.As(context.Cause(ctx), &f) {
		return f
	}
	return err
}

// during runs work and keeps telling the API how far it is. When the API or
// the connection ends the run, it does not wait for unfinished work: the
// program is about to exit, and the API cleans up only once the container is
// gone. Work that ended well stands when only the connection is lost: the
// other side may close it as soon as it has this side's verdict.
func during[T any](ctx context.Context, r *runner, p *progress, work func() (T, error)) (T, error) {
	type result struct {
		v   T
		err error
	}
	done := make(chan result, 1)
	go func() {
		v, err := work()
		done <- result{v, err}
	}()
	tick := time.NewTicker(r.ask)
	defer tick.Stop()
	var none T
	ended := func(got result) (T, error) {
		if got.err != nil {
			return none, cause(ctx, got.err)
		}
		return got.v, nil
	}
	for {
		select {
		case got := <-done:
			return ended(got)
		case <-tick.C:
		}
		rep := *r.rep
		if rep.State == StateCopying {
			rep.Counts = p.counts()
		}
		a, err := r.report(ctx, rep)
		told := err == nil && (a.Do == DoStop || a.Do == DoEmpty || a.Do == DoFinish)
		if told {
			err = fail(ReasonStopped, nil)
		}
		if err == nil {
			continue
		}
		err = cause(ctx, err)
		if !told && reasonOf(err) == ReasonLost {
			select {
			case got := <-done:
				return ended(got)
			case <-time.After(lostPatience):
				return none, err
			}
		}
		// Work that has just failed has the better reason.
		select {
		case got := <-done:
			if got.err != nil {
				return ended(got)
			}
		default:
		}
		return none, err
	}
}

// report sends rep and returns the answer. It tries again while the API is
// away, up to askPatience.
func (j job) report(ctx context.Context, rep Report) (Answer, error) {
	body, err := json.Marshal(rep)
	if err != nil {
		return Answer{}, fail(ReasonAPI, err)
	}
	ctx, cancel := context.WithTimeout(ctx, askPatience)
	defer cancel()
	for {
		a, err := j.reportOnce(ctx, body)
		if err == nil || reasonOf(err) == ReasonAPIRefused {
			return a, err
		}
		select {
		case <-ctx.Done():
			return a, err
		case <-time.After(j.ask):
		}
	}
}

func (j job) reportOnce(ctx context.Context, body []byte) (Answer, error) {
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, j.api.String(), bytes.NewReader(body))
	if err != nil {
		return Answer{}, fail(ReasonAPI, err)
	}
	req.Header.Set(TokenHeader, j.token)
	req.Header.Set("Content-Type", "application/json")
	res, err := j.https.Do(req)
	if err != nil {
		return Answer{}, fail(ReasonAPI, err)
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusOK:
	case res.StatusCode >= 500 || res.StatusCode == http.StatusTooManyRequests:
		return Answer{}, fail(ReasonAPI, nil)
	default:
		return Answer{}, fail(ReasonAPIRefused, nil)
	}
	var a Answer
	if json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(&a) != nil {
		return Answer{}, fail(ReasonAPI, nil)
	}
	return a, nil
}
