package relay

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/relay/wire"
)

// One approved command on the server that runs Deploybot itself
// (docs/spec-ssh-own-server.md). The relay's login there starts only
// `deploybot-relay run-approved`, which gets the approval as it came, checks
// it itself and runs the command once.

// hostRefusals are the reasons that server may give. In all of them the
// command never started.
var hostRefusals = []string{wire.ReasonRefused, wire.ReasonBusy, wire.ReasonNotSaved, wire.ReasonUsed, wire.ReasonHostFile, wire.ReasonNoStart}

// errLost says that the host's answer never came, so nobody knows whether the
// command ran.
var errLost = errors.New("the host's answer did not come")

// handOver logs in and passes the approval on. answers then gives the host's
// answers one by one. A failure means that the approval was not passed on.
func handOver(ctx context.Context, ca signer, id uuid.UUID, host *Host, from string, in wire.Open, ends time.Time) (l *login, answer func() (wire.HostAnswer, error), failed *failure) {
	ctx, cancel := context.WithTimeout(ctx, loginWait)
	defer cancel()
	text, err := json.Marshal(in)
	if err != nil {
		return nil, nil, &failure{wire.ReasonRefused, err}
	}
	client, failed := dial(ctx, ca, id, host, from)
	if failed != nil {
		return nil, nil, failed
	}
	defer context.AfterFunc(ctx, func() { _ = client.Close() })()
	l = &login{client: client, ends: ends, gone: make(chan struct{})}
	out, err := l.startApproved()
	if err != nil {
		l.close()
		return nil, nil, &failure{wire.ReasonLogin, err}
	}
	go l.watch()
	// From here on the host may have it, whatever goes wrong.
	if _, err := l.stdin.Write(append(text, '\n')); err != nil {
		l.close()
	}
	lines := json.NewDecoder(io.LimitReader(out, wire.MaxMessage))
	return l, func() (a wire.HostAnswer, err error) {
		if err = lines.Decode(&a); err != nil {
			return a, errors.Join(errLost, err)
		}
		if a.Refused != "" && !slices.Contains(hostRefusals, a.Refused) {
			a.Refused = wire.ReasonRefused
		}
		return a, nil
	}, nil
}

// startApproved starts the program that takes the approval. The host names it
// itself, whatever is asked for here.
func (l *login) startApproved() (out io.Reader, err error) {
	if l.guard, err = l.client.NewSession(); err != nil {
		return nil, err
	}
	if l.stdin, err = l.guard.StdinPipe(); err != nil {
		return nil, err
	}
	if out, err = l.guard.StdoutPipe(); err != nil {
		return nil, err
	}
	return out, l.guard.Start("run-approved")
}

// carry hands the command over and brings its result back.
func (r *Relay) carry(ctx context.Context, c *current, in wire.Open) {
	defer c.cancel()
	r.note(c, "command handed over", "")
	reason, err := r.carryOver(ctx, c, in)
	r.mu.Lock()
	if c.why != "" && err != nil {
		reason = c.why
	}
	r.cur, r.used = nil, time.Now()
	r.mu.Unlock()
	switch {
	case err == nil:
		r.note(c, "command ended", "")
	case errors.Is(err, errLost):
		// It may have run.
		r.log.Warn("command without an answer", "request", c.id, "reason", reason, "err", err)
		r.note(c, "command ended without an answer", reason)
		r.say(wire.Message{Type: wire.TypeEnded, Session: c.id, Reason: reason})
	default:
		r.note(c, "command never started", reason)
		r.refuse(c.id, reason, err)
	}
}

// carryOver returns nil once the result is with the API, or as good as. Its
// error wraps errLost when the command may have run.
func (r *Relay) carryOver(ctx context.Context, c *current, in wire.Open) (reason string, err error) {
	l, answer, failed := handOver(ctx, r.ca, c.id, c.host, r.file.Address, in, c.ends)
	if failed != nil {
		return failed.reason, failed.cause
	}
	defer l.close()
	// However it ends, the host hears it and stops the command.
	defer context.AfterFunc(ctx, l.close)()
	late := time.AfterFunc(time.Until(c.ends), l.close)
	defer late.Stop()
	got, err := answer()
	if err == nil && got.Started {
		r.mu.Lock()
		c.login = l
		r.mu.Unlock()
		r.say(c.opened())
		got, err = answer()
	}
	switch {
	case err != nil:
		return wire.ReasonLost, err
	case got.Refused != "":
		return got.Refused, errors.New("the host refused")
	case got.Result == nil:
		return wire.ReasonLost, errLost
	}
	r.mu.Lock()
	c.last, c.changed = got.Result, got.Changed
	m := c.result()
	r.mu.Unlock()
	r.say(m)
	// hello repeats it after a short loss of the API, until the API has it.
	select {
	case <-ctx.Done():
	case <-time.After(lostAfter):
	}
	return "", nil
}
