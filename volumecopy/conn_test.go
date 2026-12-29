package volumecopy

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"
)

// door is a listening side that waits for its one login.
type door struct {
	url          string
	ca, key, own ssh.Signer // own is the connecting side's key
	got          chan *link
	ended        chan error
	client       *http.Client
}

func newDoor(t *testing.T) *door {
	t.Helper()
	keys := make([]ssh.Signer, 3)
	for i := range keys {
		var err error
		keys[i], err = newKey()
		must(t, err)
	}
	d := &door{ca: keys[0], key: keys[1], own: keys[2], got: make(chan *link, 1), ended: make(chan error, 1)}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		l, err := newListener(testPath, testID, d.key, d.ca.PublicKey()).accept(ctx, ln)
		if err != nil {
			d.ended <- err
			return
		}
		d.got <- l
	}()
	d.url = "http://" + ln.Addr().String() + testPath
	d.client = &http.Client{}
	return d
}

func (d *door) dial(t *testing.T, key ssh.Signer, id string, peer ssh.PublicKey) (*link, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return dialer{url: d.url, id: id, key: key, peer: peer, https: d.client}.once(ctx)
}

func (d *door) signed(t *testing.T, ca ssh.Signer, principal string, adjust func(*ssh.Certificate)) ssh.Signer {
	t.Helper()
	s, err := ssh.NewCertSigner(testCert(t, ca, d.own.PublicKey(), principal, adjust), d.own)
	must(t, err)
	return s
}

func (d *door) opensOnce(t *testing.T) {
	t.Helper()
	good := d.signed(t, d.ca, testID, nil)
	l, err := d.dial(t, good, testID, d.key.PublicKey())
	if err != nil {
		t.Fatalf("the right side is refused: %v", errors.Unwrap(err))
	}
	defer l.close()
	defer accepted(t, d.got).close()
}

// accepted waits for the link of the listening side, which gets it a moment
// after the connecting one.
func accepted(t *testing.T, got <-chan *link) *link {
	t.Helper()
	select {
	case l := <-got:
		return l
	case <-time.After(5 * time.Second):
		t.Fatal("the listening side saw no login")
		return nil
	}
}

func TestOnlyThisCopysCertificateOpensTheDoor(t *testing.T) {
	d := newDoor(t)
	other, err := newKey()
	must(t, err)
	for name, c := range map[string]struct {
		key ssh.Signer
		id  string
	}{
		"plain key":           {d.own, testID},
		"plain signing key":   {d.ca, testID},
		"another signing key": {d.signed(t, other, testID, nil), testID},
		"another copy":        {d.signed(t, d.ca, "another-copy", nil), "another-copy"},
		"another copy's name": {d.signed(t, d.ca, "another-copy", nil), testID},
		"host certificate":    {d.signed(t, d.ca, testID, func(c *ssh.Certificate) { c.CertType = ssh.HostCert }), testID},
	} {
		if l, err := d.dial(t, c.key, c.id, d.key.PublicKey()); err == nil {
			l.close()
			t.Errorf("%s gets in", name)
		}
	}
	// None of them used up the one login.
	d.opensOnce(t)
}

func TestACertificateFromAnotherTimeSaysClock(t *testing.T) {
	for name, adjust := range map[string]func(*ssh.Certificate){
		"expired": func(c *ssh.Certificate) { c.ValidBefore = uint64(time.Now().Add(-time.Minute).Unix()) },
		"early":   func(c *ssh.Certificate) { c.ValidAfter = uint64(time.Now().Add(time.Minute).Unix()) },
	} {
		d := newDoor(t)
		if l, err := d.dial(t, d.signed(t, d.ca, testID, adjust), testID, d.key.PublicKey()); err == nil {
			l.close()
			t.Fatalf("%s: gets in", name)
		}
		if err := <-d.ended; reasonOf(err) != ReasonClock {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

// Holding the certificate is not enough, and trying does not use up the login.
func TestACertificateWithoutItsKey(t *testing.T) {
	d := newDoor(t)
	thief, err := newKey()
	must(t, err)
	cert := testCert(t, d.ca, d.own.PublicKey(), testID, nil)
	for range 3 {
		if l, err := d.dial(t, stolen{thief, cert}, testID, d.key.PublicKey()); err == nil {
			l.close()
			t.Fatal("a certificate opens the door without its key")
		}
	}
	d.opensOnce(t)
}

type stolen struct {
	ssh.Signer
	cert *ssh.Certificate
}

func (s stolen) PublicKey() ssh.PublicKey { return s.cert }

func TestTheConnectingSideChecksTheOther(t *testing.T) {
	d := newDoor(t)
	other, err := newKey()
	must(t, err)
	_, err = d.dial(t, d.signed(t, d.ca, testID, nil), testID, other.PublicKey())
	if reasonOf(err) != ReasonLogin {
		t.Errorf("got %v", err)
	}
	d.opensOnce(t)
}

func TestASecondLoginIsRefused(t *testing.T) {
	ca, err := newKey()
	must(t, err)
	host, err := newKey()
	must(t, err)
	own, err := newKey()
	must(t, err)
	// Without accept, which closes the door after the first login.
	l := newListener(testPath, testID, host, ca.PublicKey())
	srv := httptest.NewServer(l)
	defer srv.Close()
	d := &door{url: srv.URL + testPath, ca: ca, key: host, own: own, client: srv.Client()}
	good := d.signed(t, ca, testID, nil)
	first, err := d.dial(t, good, testID, host.PublicKey())
	must(t, err)
	defer first.close()
	if second, err := d.dial(t, good, testID, host.PublicKey()); err == nil {
		second.close()
		t.Error("a second login works")
	}
	defer accepted(t, l.got).close()
	if _, _, err := first.conn.OpenChannel("session", nil); err == nil {
		t.Error("a shell opens")
	}
	if _, _, err := first.conn.OpenChannel(channelType, nil); err == nil {
		t.Error("a second channel opens")
	}
	if ok, _ := first.SendRequest("exec", true, []byte("id")); ok {
		t.Error("a command runs")
	}
}

func TestStrangersFindNothingAndCannotFillTheDoor(t *testing.T) {
	d := newDoor(t)
	for _, path := range []string{"/", "/.deploybot-copy/", testPath + "x", strings.ToUpper(testPath)} {
		res, err := http.Get(strings.TrimSuffix(d.url, testPath) + path)
		must(t, err)
		res.Body.Close()
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("%s answers %d", path, res.StatusCode)
		}
	}
	// Connections that never log in take the places, and give them back.
	var held []*websocket.Conn
	for range maxUnfinished {
		ws, _, err := websocket.Dial(context.Background(), d.url, nil)
		must(t, err)
		held = append(held, ws)
	}
	if _, _, err := websocket.Dial(context.Background(), d.url, nil); err == nil {
		t.Error("more unfinished connections than allowed")
	}
	for _, ws := range held {
		ws.CloseNow()
	}
	for range 100 {
		ws, _, err := websocket.Dial(context.Background(), d.url, nil)
		if err == nil {
			ws.CloseNow()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	d.opensOnce(t)
}

func TestAHeartbeatEndsADeadConnection(t *testing.T) {
	d := newDoor(t)
	l, err := d.dial(t, d.signed(t, d.ca, testID, nil), testID, d.key.PublicKey())
	must(t, err)
	other := <-d.got
	defer other.close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go l.heartbeat(ctx, 10*time.Millisecond)
	ended := make(chan struct{})
	go func() { _ = l.conn.Wait(); close(ended) }()
	select {
	case <-ended:
		t.Fatal("a living connection was ended")
	case <-time.After(300 * time.Millisecond):
	}
	l2 := &link{conn: silent{l.conn}}
	go l2.heartbeat(ctx, 10*time.Millisecond)
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("a silent connection stays")
	}
}

// silent never gets an answer.
type silent struct{ ssh.Conn }

func (silent) SendRequest(string, bool, []byte) (bool, []byte, error) { select {} }
