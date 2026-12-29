package volumecopy

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"
)

// Guards of the side that strangers can reach. They limit what is open at one
// moment, not how many tries there are: a stranger must not be able to end a
// copy by trying.
const (
	maxUnfinished   = 8                // connections that have not logged in
	loginTime       = 15 * time.Second // for one of them
	dialEvery       = 3 * time.Second
	missedHeartbeat = 3
)

const channelType = "deploybot-copy"

// newKey makes this run's key pair. The private half never leaves the run.
func newKey() (ssh.Signer, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return ssh.NewSignerFromKey(key)
}

func authorizedKey(k ssh.PublicKey) string {
	return string(bytes.TrimSpace(ssh.MarshalAuthorizedKey(k)))
}

func parseKey(s string) (ssh.PublicKey, error) {
	k, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(s))
	if err != nil || len(options) > 0 || len(rest) > 0 {
		return nil, fail(ReasonAPI, err)
	}
	return k, nil
}

func sameKey(a, b ssh.PublicKey) bool {
	return subtle.ConstantTimeCompare(a.Marshal(), b.Marshal()) == 1
}

// link is the logged-in connection and its one channel.
type link struct {
	ssh.Channel
	conn ssh.Conn
}

func (l *link) close() { l.conn.Close() }

// heartbeat keeps a quiet connection open, and ends one whose other end no
// longer answers.
func (l *link) heartbeat(ctx context.Context, every time.Duration) {
	var waiting atomic.Int32
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if waiting.Load() >= missedHeartbeat {
			l.close()
			return
		}
		waiting.Add(1)
		go func() {
			if _, _, err := l.conn.SendRequest("heartbeat", true, nil); err == nil {
				waiting.Store(0)
			}
		}()
	}
}

// listener accepts the other side's connection: a WebSocket at one path, and
// in it an SSH login with a certificate that this copy's signing key signed.
type listener struct {
	path string
	id   string
	key  ssh.Signer
	ca   ssh.PublicKey

	slots chan struct{}
	taken atomic.Bool
	got   chan *link
	ended chan error // why no login can come any more
}

func newListener(path, id string, key ssh.Signer, ca ssh.PublicKey) *listener {
	return &listener{path: path, id: id, key: key, ca: ca,
		slots: make(chan struct{}, maxUnfinished), got: make(chan *link, 1), ended: make(chan error, 1)}
}

// accept serves on ln until the other side has logged in once.
func (l *listener) accept(ctx context.Context, ln net.Listener) (*link, error) {
	srv := &http.Server{Handler: l, ReadHeaderTimeout: loginTime, MaxHeaderBytes: 16 << 10, ErrorLog: quiet}
	go srv.Serve(ln)
	// The logged-in connection was taken over from the server and stays.
	defer srv.Close()
	select {
	case got := <-l.got:
		return got, nil
	case err := <-l.ended:
		return nil, err
	case <-ctx.Done():
		return nil, fail(ReasonConnect, ctx.Err())
	}
}

func (l *listener) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.URL.Path), []byte(l.path)) != 1 {
		http.NotFound(w, r)
		return
	}
	select {
	case l.slots <- struct{}{}:
		defer func() { <-l.slots }()
	default:
		http.Error(w, "busy", http.StatusServiceUnavailable)
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	// Not the request's context: the connection outlives this handler.
	raw := websocket.NetConn(context.Background(), ws, websocket.MessageBinary)
	late := time.AfterFunc(loginTime, func() { ws.CloseNow() })
	got, err := l.login(raw)
	inTime := late.Stop()
	switch {
	case err != nil:
		ws.CloseNow()
	case !inTime:
		l.end(ReasonLost) // the one login was used, and its connection is gone
	default:
		l.got <- got
	}
}

func (l *listener) end(r Reason) {
	select {
	case l.ended <- fail(r, nil):
	default:
	}
}

// login returns the one connection that counts.
func (l *listener) login(raw net.Conn) (*link, error) {
	conf := &ssh.ServerConfig{PublicKeyCallback: l.authenticate, MaxAuthTries: 2}
	conf.AddHostKey(l.key)
	conn, chans, reqs, err := ssh.NewServerConn(raw, conf)
	if err != nil {
		return nil, err
	}
	go ssh.DiscardRequests(reqs)
	// Only now has the other side proved that it holds the private key.
	if !l.taken.CompareAndSwap(false, true) {
		conn.Close()
		return nil, errors.New("second login")
	}
	for nc := range chans {
		if nc.ChannelType() != channelType {
			nc.Reject(ssh.Prohibited, "")
			continue
		}
		ch, chReqs, err := nc.Accept()
		if err != nil {
			break
		}
		go ssh.DiscardRequests(chReqs)
		go rejectAll(chans)
		return &link{ch, conn}, nil
	}
	conn.Close()
	l.end(ReasonLost) // the one login was used without a copy
	return nil, errors.New("no channel")
}

func rejectAll(chans <-chan ssh.NewChannel) {
	for nc := range chans {
		nc.Reject(ssh.Prohibited, "")
	}
}

// authenticate accepts a certificate for this copy that this copy's key
// signed, and no plain key.
func (l *listener) authenticate(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
	if meta.User() != l.id {
		return nil, errors.New("another copy")
	}
	checker := ssh.CertChecker{IsUserAuthority: func(k ssh.PublicKey) bool { return sameKey(k, l.ca) }}
	perms, err := checker.Authenticate(meta, key)
	if err == nil {
		return perms, nil
	}
	// Would it be good at another time? Then one of the two clocks is wrong,
	// which is worth saying. Only a certificate that is really ours gets here.
	if cert, ok := key.(*ssh.Certificate); ok {
		checker.Clock = func() time.Time { return time.Unix(int64(cert.ValidAfter), 0) }
		if _, again := checker.Authenticate(meta, key); again == nil {
			l.end(ReasonClock)
		}
	}
	return nil, err
}

// dialer connects to the other side.
type dialer struct {
	url   string
	id    string
	key   ssh.Signer // with the certificate
	peer  ssh.PublicKey
	https *http.Client
}

// dial tries until the other side answers: its address goes live a little
// later than its container.
func (d dialer) dial(ctx context.Context) (*link, error) {
	for {
		l, err := d.once(ctx)
		if err == nil {
			return l, nil
		}
		if f := (failure{}); errors.As(err, &f) && f.reason == ReasonLogin {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, fail(ReasonConnect, err)
		case <-time.After(dialEvery):
		}
	}
}

func (d dialer) once(ctx context.Context) (*link, error) {
	limited, cancel := context.WithTimeout(ctx, loginTime)
	defer cancel()
	ws, _, err := websocket.Dial(limited, d.url, &websocket.DialOptions{HTTPClient: d.https})
	if err != nil {
		return nil, fail(ReasonConnect, err)
	}
	stop := context.AfterFunc(limited, func() { ws.CloseNow() })
	raw := websocket.NetConn(context.Background(), ws, websocket.MessageBinary)
	otherKey := false
	conn, chans, reqs, err := ssh.NewClientConn(raw, "", &ssh.ClientConfig{
		User: d.id,
		Auth: []ssh.AuthMethod{ssh.PublicKeys(d.key)},
		HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
			if otherKey = !sameKey(k, d.peer); otherKey {
				return errors.New("another host key")
			}
			return nil
		},
	})
	if err != nil {
		stop()
		ws.CloseNow()
		if otherKey {
			return nil, fail(ReasonLogin, err)
		}
		return nil, fail(ReasonConnect, err)
	}
	go ssh.DiscardRequests(reqs)
	go rejectAll(chans)
	ch, chReqs, err := conn.OpenChannel(channelType, nil)
	if !stop() || err != nil {
		conn.Close()
		return nil, fail(ReasonConnect, err)
	}
	go ssh.DiscardRequests(chReqs)
	return &link{ch, conn}, nil
}

// certSigner checks that the certificate is for this run's key.
func certSigner(certificate string, key ssh.Signer) (ssh.Signer, error) {
	k, err := parseKey(certificate)
	if err != nil {
		return nil, err
	}
	cert, ok := k.(*ssh.Certificate)
	if !ok {
		return nil, fail(ReasonAPI, nil)
	}
	s, err := ssh.NewCertSigner(cert, key)
	if err != nil {
		return nil, fail(ReasonAPI, err)
	}
	return s, nil
}
