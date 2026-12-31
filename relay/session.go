package relay

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/relay/wire"
	"golang.org/x/crypto/ssh"
)

const (
	loginUser = "deploybot-relay"
	dialWait  = 15 * time.Second
	loginWait = 40 * time.Second
	keepAlive = 10 * time.Second
	// certBack and certAhead are when a certificate is good: only the login
	// needs it.
	certBack  = time.Minute
	certAhead = 2 * time.Minute
	// commandGrace is how long after its limit the host may take to say that a
	// command was stopped.
	commandGrace = 15 * time.Second
	outputEvery  = time.Second
	// stopWait is how many seconds a unit has to stop when it is told to; then
	// the host kills it.
	stopWait = "2"

	guardReady = "deploybot-relay ready"
)

// failure is why a session did not open, as the API is told, and the cause for
// the relay's own log.
type failure struct {
	reason string
	cause  error
}

func (f *failure) Error() string { return f.reason + ": " + f.cause.Error() }

// signer makes the one that signs the certificate; it is called only after the
// host has shown the key the relay knows.
type signer func(context.Context) (ssh.Signer, error)

// login is a connection to one host with its guard: the unit on the host that
// every command is bound to, or on Deploybot's own server the program that was
// handed the one command. It ends with the connection and at the end time.
type login struct {
	client *ssh.Client
	unit   string
	ends   time.Time
	guard  *ssh.Session
	stdin  io.WriteCloser
	gone   chan struct{} // closed when the guard or the connection is over
	once   sync.Once
}

// certificate signs a new key for one login to the host.
func certificate(ca ssh.Signer, session uuid.UUID, host *Host, from string, now time.Time) (ssh.Signer, error) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	key, err := ssh.NewSignerFromKey(private)
	if err != nil {
		return nil, err
	}
	cert := &ssh.Certificate{
		Key: key.PublicKey(), CertType: ssh.UserCert, KeyId: session.String(),
		ValidPrincipals: []string{"deploybot-relay-" + host.ID.String()},
		ValidAfter:      uint64(now.Add(-certBack).Unix()), ValidBefore: uint64(now.Add(certAhead).Unix()),
		Permissions: ssh.Permissions{CriticalOptions: map[string]string{"source-address": from}},
	}
	if err := cert.SignCert(rand.Reader, ca); err != nil {
		return nil, err
	}
	return ssh.NewCertSigner(cert, key)
}

// open logs in to the host and starts the guard.
func open(ctx context.Context, ca signer, session uuid.UUID, host *Host, from string, ends time.Time) (*login, *failure) {
	ctx, cancel := context.WithTimeout(ctx, loginWait)
	defer cancel()
	client, failed := dial(ctx, ca, session, host, from)
	if failed != nil {
		return nil, failed
	}
	defer context.AfterFunc(ctx, func() { _ = client.Close() })()
	l := &login{client: client, unit: "deploybot-relay-" + session.String(), ends: ends, gone: make(chan struct{})}
	if err := l.startGuard(); err != nil {
		l.close()
		return nil, &failure{wire.ReasonLogin, err}
	}
	go l.watch()
	return l, nil
}

// dial logs in to the host. The host's key is compared before anything is
// signed.
func dial(ctx context.Context, ca signer, session uuid.UUID, host *Host, from string) (*ssh.Client, *failure) {
	conn, err := (&net.Dialer{Timeout: dialWait}).DialContext(ctx, "tcp", host.Address)
	if err != nil {
		return nil, &failure{wire.ReasonUnreachable, err}
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	var why *failure
	config := &ssh.ClientConfig{
		User:              loginUser,
		HostKeyAlgorithms: []string{ssh.KeyAlgoED25519},
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if err := ssh.FixedHostKey(host.key)("", nil, key); err != nil {
				why = &failure{wire.ReasonHostKey, err}
				return err
			}
			return nil
		},
		Auth: []ssh.AuthMethod{ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
			authority, err := ca(ctx)
			if err == nil {
				var key ssh.Signer
				if key, err = certificate(authority, session, host, from, time.Now()); err == nil {
					return []ssh.Signer{key}, nil
				}
			}
			why = &failure{wire.ReasonKeyService, err}
			return nil, err
		})},
	}
	secure, chans, requests, err := ssh.NewClientConn(conn, host.Address, config)
	if err != nil {
		_ = conn.Close()
		switch {
		case why != nil:
			return nil, why
		case strings.Contains(err.Error(), "no common algorithm for host key"):
			return nil, &failure{wire.ReasonHostKey, err}
		case strings.Contains(err.Error(), "unable to authenticate"):
			return nil, &failure{wire.ReasonLogin, err}
		}
		return nil, &failure{wire.ReasonUnreachable, err}
	}
	return ssh.NewClient(secure, chans, requests), nil
}

// unitCommand is the command line of a unit on the host.
func unitCommand(unit string, limit time.Duration, more, command string) string {
	return "sudo -n /usr/bin/systemd-run --quiet --pipe --wait --collect --unit=" + unit + more + " -p TimeoutStopSec=" + stopWait +
		" -p RuntimeMaxSec=" + strconv.Itoa(max(1, int(limit/time.Second))) + " -- " + command
}

// startGuard starts the guard and waits until it answers: only a unit that
// runs can hold commands.
func (l *login) startGuard() error {
	var err error
	if l.guard, err = l.client.NewSession(); err != nil {
		return err
	}
	in, err := l.guard.StdinPipe()
	if err != nil {
		return err
	}
	l.stdin = in
	out, err := l.guard.StdoutPipe()
	if err != nil {
		return err
	}
	if err := l.guard.Start(unitCommand(l.unit, time.Until(l.ends), "", "/bin/cat")); err != nil {
		return err
	}
	if _, err := io.WriteString(in, guardReady+"\n"); err != nil {
		return err
	}
	line, err := bufio.NewReader(io.LimitReader(out, 1024)).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != guardReady {
		return errors.New("the guard did not start")
	}
	return nil
}

// watch sees the end of the guard or of the connection, and keeps a silent
// connection from going unnoticed.
func (l *login) watch() {
	guard := make(chan struct{})
	go func() { _ = l.guard.Wait(); close(guard) }()
	tick := time.NewTicker(keepAlive)
	defer tick.Stop()
	defer l.close()
	for {
		answered := make(chan error, 1)
		select {
		case <-guard:
			return
		case <-l.gone:
			return
		case <-tick.C:
			go func() { _, _, err := l.client.SendRequest("keepalive@openssh.com", true, nil); answered <- err }()
		}
		select {
		case <-guard:
			return
		case <-l.gone:
			return
		case err := <-answered:
			if err != nil {
				return
			}
		case <-time.After(2 * keepAlive):
			return
		}
	}
}

// close ends the guard, and with it every command, and then the connection.
func (l *login) close() {
	l.once.Do(func() {
		if l.stdin != nil {
			_ = l.stdin.Close()
		}
		_ = l.client.Close()
		close(l.gone)
	})
}

// shellWord writes text as one word of a shell.
func shellWord(text string) string { return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'" }

// output is a Writer that a reader may look at while it is written.
type output struct {
	mu sync.Mutex
	w  wire.Writer
	n  int
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.n++
	return o.w.Write(p)
}

func (o *output) read() (wire.Output, int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.w.Output(), o.n
}

// run runs one command in a unit that is bound to the guard. so is called
// about once a second while the output grows.
func (l *login) run(cmd wire.Run, so func(wire.Result)) wire.Result {
	limit := min(time.Duration(cmd.Seconds)*time.Second, time.Until(l.ends))
	var stdout, stderr output
	result := func() wire.Result {
		out := wire.Result{Number: cmd.Number}
		out.Stdout, _ = stdout.read()
		out.Stderr, _ = stderr.read()
		return out
	}
	ended := func(stopped string, exit *int) wire.Result {
		out := result()
		out.Stopped, out.Exit = stopped, exit
		return out
	}
	session, err := l.client.NewSession()
	if err != nil {
		return ended(wire.StoppedSession, nil)
	}
	defer session.Close()
	session.Stdout, session.Stderr = &stdout, &stderr
	guard := l.unit + ".service"
	// systemd fills in $NAME in a command line itself, so each $ is doubled;
	// the shell then gets the text as it was sent.
	line := unitCommand(fmt.Sprintf("%s-%d", l.unit, cmd.Number), limit,
		" --setenv=HOME=/root -p BindsTo="+guard+" -p After="+guard,
		"/bin/sh -c "+shellWord(strings.ReplaceAll(cmd.Command, "$", "$$")))
	started := time.Now()
	if err := session.Start(line); err != nil {
		return ended(wire.StoppedSession, nil)
	}
	done := make(chan error, 1)
	go func() { done <- session.Wait() }()
	tick := time.NewTicker(outputEvery)
	defer tick.Stop()
	late := time.NewTimer(limit + commandGrace)
	defer late.Stop()
	seen := 0
	for {
		select {
		case err := <-done:
			return l.exit(err, time.Since(started) >= limit, ended)
		case <-l.gone:
			return ended(wire.StoppedSession, nil)
		case <-late.C:
			return ended(wire.StoppedTime, nil)
		case <-tick.C:
			_, a := stdout.read()
			_, b := stderr.read()
			if a+b != seen {
				seen = a + b
				so(result())
			}
		}
	}
}

// exit says how a command ended from what systemd-run came back with.
func (l *login) exit(err error, overLimit bool, ended func(string, *int) wire.Result) wire.Result {
	code := 0
	var exit *ssh.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit) && exit.Signal() == "":
		code = exit.ExitStatus()
	default: // the connection went, or no exit code came
		return ended(wire.StoppedSession, nil)
	}
	if code != 0 && overLimit {
		if !time.Now().Before(l.ends) {
			return ended(wire.StoppedSession, nil)
		}
		return ended(wire.StoppedTime, nil)
	}
	if code != 0 {
		// The guard may just have ended; its end stops the command with a code
		// that is not the command's own.
		select {
		case <-l.gone:
			return ended(wire.StoppedSession, nil)
		case <-time.After(100 * time.Millisecond):
		}
	}
	return ended("", &code)
}
