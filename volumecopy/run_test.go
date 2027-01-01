package volumecopy

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	testID   = "0190aaaa-copy-test"
	testPath = "/.deploybot-copy/0123456789abcdef0123456789abcdef"
)

// lead is the API's part of a copy: it hands out keys and says what to do.
type lead struct {
	t        *testing.T
	listens  string
	url      string // of the listening side
	final    Do     // for the new side at the end
	validFor func(*ssh.Certificate)
	onCheck  func() // between the check and the copy, as when the app stops

	mu     sync.Mutex
	last   map[string]Report
	states map[string][]State
	answer Answer // the certificate, once made
}

func (a *lead) reset(t *testing.T) {
	a.t, a.last, a.states, a.answer = t, map[string]Report{}, map[string][]State{}, Answer{}
}

func (a *lead) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	side := r.Header.Get(TokenHeader)
	var rep Report
	if json.NewDecoder(r.Body).Decode(&rep) != nil || side != SideOld && side != SideNew {
		http.Error(w, "refused", http.StatusUnauthorized)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if s := a.states[side]; len(s) == 0 || s[len(s)-1] != rep.State {
		a.states[side] = append(s, rep.State)
	}
	a.last[side] = rep
	_ = json.NewEncoder(w).Encode(a.next(side))
}

func (a *lead) next(side string) Answer {
	both := func(s State) bool { return a.last[SideOld].State == s && a.last[SideNew].State == s }
	past := func(side string, s State) bool { return a.last[side].State == s }
	switch {
	case past(SideOld, StateFailed) || past(SideNew, StateFailed):
		return Answer{Do: DoStop}
	case a.last[SideOld].Key == "" || a.last[SideNew].Key == "":
		return Answer{Do: DoWait}
	case past(side, StateStarted):
		if a.answer.Certificate == "" {
			a.sign()
		}
		ans := Answer{Do: DoConnect}
		if side == a.listens {
			ans.SigningKey = a.answer.SigningKey
		} else {
			ans.Certificate, ans.PeerKey, ans.URL = a.answer.Certificate, a.last[a.listens].Key, a.url
		}
		return ans
	case past(side, StateChecked):
		if both(StateChecked) && a.onCheck != nil {
			a.onCheck()
			a.onCheck = nil
		}
		other := a.last[map[string]string{SideOld: SideNew, SideNew: SideOld}[side]].State
		if other == StateStarted {
			return Answer{Do: DoWait}
		}
		return Answer{Do: DoCopy}
	case past(side, StateCopying):
		return Answer{Do: DoCopy}
	case past(side, StateCopied) && side == SideNew:
		if s := a.last[SideOld]; s.State != StateCopied && s.State != StateDone {
			return Answer{Do: DoWait}
		}
		return Answer{Do: a.final}
	}
	return Answer{Do: DoStop}
}

func (a *lead) sign() {
	ca, err := newKey()
	must(a.t, err)
	dials := map[string]string{SideOld: SideNew, SideNew: SideOld}[a.listens]
	key, err := parseKey(a.last[dials].Key)
	must(a.t, err)
	a.answer = Answer{SigningKey: authorizedKey(ca.PublicKey()), Certificate: authorizedKey(testCert(a.t, ca, key, testID, a.validFor))}
}

func testCert(t *testing.T, ca ssh.Signer, key ssh.PublicKey, principal string, adjust func(*ssh.Certificate)) *ssh.Certificate {
	t.Helper()
	c := &ssh.Certificate{Key: key, CertType: ssh.UserCert, KeyId: principal, ValidPrincipals: []string{principal},
		ValidAfter: uint64(time.Now().Add(-5 * time.Minute).Unix()), ValidBefore: uint64(time.Now().Add(time.Hour).Unix())}
	if adjust != nil {
		adjust(c)
	}
	must(t, c.SignCert(rand.Reader, ca))
	return c
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type outcome struct {
	old, new Report
	logs     map[string]string
}

// copyVolume runs both sides, each as its container would, with a TLS proxy
// in front of the listening one.
func copyVolume(t *testing.T, a *lead, from, to string, adjust func(*job)) outcome {
	t.Helper()
	if a.listens == "" {
		a.listens = SideOld
	}
	if a.final == "" {
		a.final = DoFinish
	}
	a.reset(t)
	api := httptest.NewTLSServer(a)
	defer api.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	inner, _ := url.Parse("http://" + ln.Addr().String())
	proxy := httptest.NewUnstartedServer(httputil.NewSingleHostReverseProxy(inner))
	proxy.Config.ErrorLog = quiet
	proxy.StartTLS()
	defer proxy.Close()
	a.url = proxy.URL + testPath
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}

	side := func(name, dir string, out *bytes.Buffer) Report {
		apiURL, _ := url.Parse(api.URL)
		j := job{side: name, id: testID, api: apiURL, token: name, timeout: 20 * time.Second, heartbeat: 50 * time.Millisecond,
			maxItems: 1000, reservePct: 10, dir: dir, https: client, ask: 5 * time.Millisecond,
			listen: func() (net.Listener, error) { return ln, nil }}
		if name == a.listens {
			j.path = testPath
		}
		if adjust != nil {
			adjust(&j)
		}
		j.step = func(s string) { out.WriteString("step " + s + "\n") }
		rep, err := j.run(context.Background())
		finishRun(out, rep, err)
		return rep
	}
	var o outcome
	var wg sync.WaitGroup
	var oldOut, newOut bytes.Buffer
	wg.Go(func() { o.old = side(SideOld, from, &oldOut) })
	wg.Go(func() { o.new = side(SideNew, to, &newOut) })
	wg.Wait()
	o.logs = map[string]string{SideOld: oldOut.String(), SideNew: newOut.String()}
	return o
}

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	must(t, os.WriteFile(path, []byte(text), 0o600))
	must(t, os.Chmod(path, mode))
}

// fullVolume has one of everything that a copy keeps.
func fullVolume(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	must(t, os.MkdirAll(d+"/uploads/2026", 0o750))
	must(t, os.Mkdir(d+"/empty", 0o700|os.ModeSticky))
	write(t, d+"/app.db", strings.Repeat("sqlite", 100_000), 0o640)
	write(t, d+"/key", "secret", 0o600)
	write(t, d+"/run.sh", "#!/bin/sh", 0o755|os.ModeSetuid)
	write(t, d+"/none", "", 0o400)
	write(t, d+"/uploads/2026/caf\xe9 \n.txt", "latin1 name", 0o644) // not UTF-8
	must(t, os.Link(d+"/app.db", d+"/uploads/same.db"))
	must(t, os.Symlink("../key", d+"/uploads/inside"))
	must(t, os.Symlink("/etc/passwd", d+"/outside"))
	if err := syscall.Setxattr(d+"/key", "user.note", []byte("a\x00b"), 0); err != nil {
		t.Logf("this disk keeps no user attributes: %v", err)
	}
	must(t, syscall.Mkfifo(d+"/pipe", 0o600))
	old := time.Unix(1_600_000_000, 123_456_789)
	must(t, os.Chtimes(d+"/uploads/2026", old, old))
	must(t, os.Chtimes(d+"/key", old, old))
	must(t, os.Chtimes(d, old, old))
	return d
}

// list describes a folder without this package's own code.
func list(t *testing.T, dir string) map[string]string {
	t.Helper()
	got := map[string]string{}
	must(t, filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		must(t, err)
		rel, _ := filepath.Rel(dir, p)
		st := fi.Sys().(*syscall.Stat_t)
		text := fi.Mode().String()
		switch {
		case fi.Mode()&os.ModeNamedPipe != 0:
			return nil
		case fi.Mode()&os.ModeSymlink != 0:
			to, _ := os.Readlink(p)
			text += " to " + to
		default:
			note := make([]byte, 64)
			n, _ := syscall.Getxattr(p, "user.note", note)
			text += fi.ModTime().Format(time.RFC3339Nano) + string(note[:max(n, 0)])
		}
		if fi.Mode().IsRegular() {
			b, err := os.ReadFile(p)
			must(t, err)
			text += string(rune('0'+st.Nlink)) + " names " + string(b)
		}
		got[rel] = text
		return nil
	}))
	return got
}

func sameTrees(t *testing.T, from, to string) {
	t.Helper()
	a, b := list(t, from), list(t, to)
	for p := range a {
		if a[p] != b[p] {
			t.Errorf("%q differs: %.80q, copied as %.80q", p, a[p], b[p])
		}
	}
	for p := range b {
		if _, ok := a[p]; !ok {
			t.Errorf("%q is only in the copy", p)
		}
	}
}

func isEmpty(t *testing.T, dir string) {
	t.Helper()
	names, err := os.ReadDir(dir)
	must(t, err)
	if len(names) > 0 {
		t.Errorf("the volume holds %v", names)
	}
}

func TestCopyKeepsEverythingWhicheverSideListens(t *testing.T) {
	for _, listens := range []string{SideOld, SideNew} {
		t.Run(listens, func(t *testing.T) {
			from, to := fullVolume(t), t.TempDir()
			o := copyVolume(t, &lead{listens: listens}, from, to, nil)
			if o.old.State != StateDone || o.new.State != StateDone {
				t.Fatalf("old %+v, new %+v", o.old, o.new)
			}
			sameTrees(t, from, to)
			want := Counts{Items: 12, Files: 5, Bytes: 600_000 + 6 + 9 + 11}
			if o.new.Counts != want {
				t.Errorf("new side counts %+v, want %+v", o.new.Counts, want)
			}
			if want.Skipped = 1; o.old.Counts != want {
				t.Errorf("old side counts %+v, want %+v", o.old.Counts, want)
			}
			for side, log := range o.logs {
				for _, private := range []string{"app.db", "key\n", "uploads", "passwd", testPath, "secret"} {
					if strings.Contains(log, private) {
						t.Errorf("the %s side printed %q:\n%s", side, private, log)
					}
				}
			}
		})
	}
}

func TestRehearsalEmptiesTheNewVolume(t *testing.T) {
	from, to := fullVolume(t), t.TempDir()
	o := copyVolume(t, &lead{final: DoEmpty}, from, to, nil)
	if o.new.State != StateDone || o.new.Counts.Files != 5 {
		t.Fatalf("new %+v", o.new)
	}
	isEmpty(t, to)
}

func TestChecksEndACopyBeforeAnythingIsWritten(t *testing.T) {
	for name, c := range map[string]struct {
		prepare  func(from, to string) error
		adjust   func(*job)
		old, new Reason
	}{
		"new volume in use": {prepare: func(_, to string) error { return os.WriteFile(to+"/x", nil, 0o600) }, old: ReasonPeer, new: ReasonNotEmpty},
		"postgres":          {prepare: func(from, _ string) error { return os.WriteFile(from+"/uploads/PG_VERSION", nil, 0o600) }, old: ReasonPostgres, new: ReasonLost},
		"marker name":       {prepare: func(from, _ string) error { return os.Mkdir(from+"/"+MarkerName, 0o700) }, old: ReasonMarker, new: ReasonLost},
		"too many items":    {adjust: func(j *job) { j.maxItems = 5 }, old: ReasonItems, new: ReasonLost},
		"too many for new":  {adjust: func(j *job) { j.maxItems = map[string]int64{SideOld: 100, SideNew: 5}[j.side] }, old: ReasonPeer, new: ReasonItems},
		"no space":          {adjust: func(j *job) { j.reservePct = 1 << 40 }, old: ReasonPeer, new: ReasonSpace},
	} {
		t.Run(name, func(t *testing.T) {
			from, to := fullVolume(t), t.TempDir()
			if c.prepare != nil {
				must(t, c.prepare(from, to))
			}
			before := list(t, to)
			stopped := false
			o := copyVolume(t, &lead{onCheck: func() { stopped = true }}, from, to, c.adjust)
			if o.old.Reason != c.old || o.new.Reason != c.new && o.new.Reason != ReasonStopped {
				t.Errorf("old side says %q and new side %q, want %q and %q", o.old.Reason, o.new.Reason, c.old, c.new)
			}
			if stopped {
				t.Error("the app was stopped")
			}
			if after := list(t, to); len(after) != len(before) {
				t.Errorf("the new volume went from %v to %v", before, after)
			}
		})
	}
}

// A cut in the middle leaves the marker, and with it the next run may empty
// the volume.
func TestACutConnectionLeavesTheMarker(t *testing.T) {
	from, to := fullVolume(t), t.TempDir()
	must(t, os.WriteFile(from+"/uploads/big", make([]byte, 8<<20), 0o600))
	o := copyVolume(t, &lead{}, from, to, func(j *job) {
		listen := j.listen
		j.listen = func() (net.Listener, error) {
			ln, err := listen()
			return cutting{ln}, err
		}
	})
	if o.old.State != StateFailed || o.new.State != StateFailed {
		t.Fatalf("old %+v, new %+v", o.old, o.new)
	}
	if b, _ := os.ReadFile(to + "/" + MarkerName); string(b) != testID {
		t.Fatalf("the marker holds %q", b)
	}
	must(t, newTarget(t, to).empty())
	isEmpty(t, to)
}

// cutting closes every connection after a few megabytes.
type cutting struct{ net.Listener }

func (c cutting) Accept() (net.Conn, error) {
	conn, err := c.Listener.Accept()
	return &cutConn{Conn: conn, left: 4 << 20}, err
}

type cutConn struct {
	net.Conn
	left int
}

func (c *cutConn) Write(b []byte) (int, error) {
	if c.left -= len(b); c.left < 0 {
		c.Close()
	}
	return c.Conn.Write(b)
}

// A run that starts after a broken copy is only told how to end.
func TestALaterRunOnlyCleansUp(t *testing.T) {
	for _, c := range []struct {
		do     Do
		marker string
		reason Reason
		left   []string
	}{
		{DoEmpty, testID, "", nil},
		{DoFinish, testID, "", []string{"data"}},
		{DoStop, testID, "", []string{MarkerName, "data"}},
		{DoEmpty, "another-copy", ReasonForeign, []string{MarkerName, "data"}},
		{DoFinish, "another-copy", "", []string{MarkerName, "data"}},
	} {
		dir := t.TempDir()
		write(t, dir+"/data", "x", 0o600)
		write(t, dir+"/"+MarkerName, c.marker, 0o600)
		api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(Answer{Do: c.do})
		}))
		apiURL, _ := url.Parse(api.URL)
		j := job{side: SideNew, id: testID, api: apiURL, token: "t", timeout: 10 * time.Second, dir: dir, https: api.Client(),
			ask: time.Millisecond, step: func(string) {}}
		rep, _ := j.run(context.Background())
		api.Close()
		if rep.Reason != c.reason {
			t.Errorf("%s with marker %s: reason %q, want %q", c.do, c.marker, rep.Reason, c.reason)
		}
		names, _ := os.ReadDir(dir)
		var left []string
		for _, n := range names {
			left = append(left, n.Name())
		}
		if !slices.Equal(left, c.left) {
			t.Errorf("%s with marker %s left %v, want %v", c.do, c.marker, left, c.left)
		}
	}
}

func TestARefusedTokenEndsTheRun(t *testing.T) {
	api := httptest.NewTLSServer(http.NotFoundHandler())
	defer api.Close()
	apiURL, _ := url.Parse(api.URL)
	j := job{side: SideOld, id: testID, api: apiURL, token: "t", timeout: 10 * time.Second, dir: t.TempDir(), https: api.Client(),
		ask: time.Millisecond, step: func(string) {}}
	if rep, _ := j.run(context.Background()); rep.Reason != ReasonAPIRefused {
		t.Errorf("reason %q", rep.Reason)
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	var followed atomic.Bool
	other := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed.Store(true) }))
	defer other.Close()
	api := httptest.NewTLSServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer api.Close()
	j, err := parseJob(func(k string) string {
		return map[string]string{EnvSide: SideOld, EnvID: testID, EnvAPILink: api.URL, EnvAPIToken: "t",
			EnvTimeoutSec: "10", EnvHeartbeatSec: "20", EnvMaxItems: "10", EnvReservePct: "10"}[k]
	})
	must(t, err)
	client := *j.https
	client.Transport = &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	j.dir, j.https, j.step = t.TempDir(), &client, func(string) {}
	if rep, _ := j.run(context.Background()); rep.Reason != ReasonAPIRefused {
		t.Errorf("reason %q", rep.Reason)
	}
	d := dialer{url: api.URL, id: testID, https: j.https}
	if _, err := d.once(context.Background()); reasonOf(err) != ReasonConnect {
		t.Errorf("got %v", err)
	}
	if followed.Load() {
		t.Error("the other address was called")
	}
}

func TestTheEnvironmentIsChecked(t *testing.T) {
	good := map[string]string{EnvSide: SideOld, EnvID: testID, EnvAPILink: "https://api.example.com/v1/volume-copy-jobs/current",
		EnvAPIToken: "t", EnvPath: testPath, EnvTimeoutSec: "3600", EnvHeartbeatSec: "20", EnvMaxItems: "10", EnvReservePct: "10"}
	if _, err := parseJob(func(k string) string { return good[k] }); err != nil {
		t.Fatal("a good environment is refused")
	}
	for key, bad := range map[string][]string{
		EnvSide: {"", "both"}, EnvID: {"", "a b", "../x-------"}, EnvAPIToken: {""},
		EnvAPILink:    {"", "http://api.example.com/", "https://u:p@api.example.com/", "https://api.example.com/?a=b"},
		EnvPath:       {"/", "/.deploybot-copy/short", testPath + "/more"},
		EnvTimeoutSec: {"", "0", "3601", "x"}, EnvHeartbeatSec: {"0"}, EnvMaxItems: {"0", ""}, EnvReservePct: {"-1", ""},
	} {
		for _, v := range bad {
			if _, err := parseJob(func(k string) string {
				if k == key {
					return v
				}
				return good[k]
			}); reasonOf(err) != ReasonConfig || err == nil {
				t.Errorf("%s=%q is accepted", key, v)
			}
		}
	}
}

// running starts during against an API that handles each report with answer.
func running(t *testing.T, ctx context.Context, answer http.HandlerFunc, work func() (Counts, error)) (Counts, error) {
	t.Helper()
	api := httptest.NewTLSServer(answer)
	defer api.Close()
	apiURL, _ := url.Parse(api.URL)
	r := &runner{job: job{side: SideNew, id: testID, api: apiURL, token: "t", https: api.Client(), ask: time.Millisecond},
		rep: &Report{State: StateCopying}}
	return during(ctx, r, &progress{}, work)
}

// The old side may close the connection as soon as it has the verdict, while
// the new side still waits for the answer to a report. The copy is complete.
func TestTheConnectionMayEndOnceTheWorkIsDone(t *testing.T) {
	ctx, cut := context.WithCancelCause(context.Background())
	asked := make(chan struct{})
	var once sync.Once
	want := Counts{Items: 3, Files: 2, Bytes: 10}
	got, err := running(t, ctx, func(_ http.ResponseWriter, req *http.Request) {
		_, _ = io.Copy(io.Discard, req.Body) // then the server sees the client go
		once.Do(func() { close(asked) })
		<-req.Context().Done()
	}, func() (Counts, error) {
		<-asked
		cut(fail(ReasonLost, nil))
		return want, nil
	})
	if err != nil || got != want {
		t.Errorf("got %+v and %v, want %+v", got, err, want)
	}
}

func TestALostConnectionEndsUnfinishedWork(t *testing.T) {
	t.Parallel() // it waits lostPatience out
	ctx, cut := context.WithCancelCause(context.Background())
	cut(fail(ReasonLost, nil))
	stuck := make(chan struct{})
	defer close(stuck)
	_, err := running(t, ctx, func(http.ResponseWriter, *http.Request) {}, func() (Counts, error) {
		<-stuck
		return Counts{}, nil
	})
	if err == nil || reasonOf(err) != ReasonLost {
		t.Errorf("got %v, want %q", err, ReasonLost)
	}
}

func TestAStopFromTheAPIWinsOverWorkThatIsDone(t *testing.T) {
	asked, ended := make(chan struct{}), make(chan struct{})
	var once sync.Once
	_, err := running(t, context.Background(), func(w http.ResponseWriter, _ *http.Request) {
		once.Do(func() { close(asked) })
		<-ended
		_ = json.NewEncoder(w).Encode(Answer{Do: DoStop})
	}, func() (Counts, error) {
		<-asked
		close(ended)
		return Counts{Files: 1}, nil
	})
	if err == nil || reasonOf(err) != ReasonStopped {
		t.Errorf("got %v, want %q", err, ReasonStopped)
	}
}
