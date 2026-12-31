package relay

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/relay/wire"
	"golang.org/x/crypto/ssh"
)

// A terminal that the person types in (docs/spec-ssh-terminal.md). The host's
// SSH server gives none: script makes it, inside a unit bound to the guard.

const (
	terminalReady = "deploybot-relay terminal "
	terminalWait  = 15 * time.Second // for the shell to start
	sizeEvery     = 500 * time.Millisecond
	sizeWait      = 5 * time.Second
	// exitWait is how long the end of the guard may show after the end of the
	// shell that it caused.
	exitWait = 200 * time.Millisecond
)

// firstSize holds until the person's page has said its own.
var firstSize = wire.Size{Columns: 80, Rows: 24}

var terminalLine = regexp.MustCompile(`^` + terminalReady + `(/dev/pts/[0-9]{1,7})\r?\n$`)

// terminal is the shell of the open session.
type terminal struct {
	login   *login
	session *ssh.Session
	stdin   io.WriteCloser
	out     *bufio.Reader
	name    string        // /dev/pts/N, read once before the shell starts
	exit    chan struct{} // closed when the shell ended by itself

	// Each says that something in the fields below changed.
	keys, room, size chan struct{}

	mu    sync.Mutex
	queue []byte // input for the host
	taken int64  // the end of the input that came
	// refused: the API was told that a piece was not taken.
	refused bool
	// kept is the screen that was not seen yet. It ends at sent.
	kept []byte
	sent int64
	want wire.Size
}

// tell marks c without waiting.
func tell(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// terminalCommand is the command line of the unit with the shell.
func terminalCommand(unit string, limit time.Duration) string {
	guard := unit + ".service"
	// script starts the line below with $SHELL.
	line := fmt.Sprintf("stty rows %d cols %d && echo \"%s$(tty)\" && exec /bin/bash -l", firstSize.Rows, firstSize.Columns, terminalReady)
	return unitCommand(unit+"-terminal", limit,
		" --setenv=HOME=/root --setenv=USER=root --setenv=LOGNAME=root --setenv=SHELL=/bin/bash --setenv=TERM=xterm-256color --setenv=LANG=C.UTF-8 --working-directory=/root -p BindsTo="+guard+" -p After="+guard,
		"/usr/bin/script -q -E always -c "+shellWord(strings.ReplaceAll(line, "$", "$$"))+" /dev/null")
}

// terminal starts the shell and waits until it is there.
func (l *login) terminal() (*terminal, *failure) {
	fail := func(err error) (*terminal, *failure) {
		select {
		case <-l.gone:
			return nil, &failure{wire.ReasonLost, err}
		default:
			return nil, &failure{wire.ReasonNoTerminal, err}
		}
	}
	session, err := l.client.NewSession()
	if err != nil {
		return nil, &failure{wire.ReasonLost, err}
	}
	t := &terminal{login: l, session: session, exit: make(chan struct{}), keys: make(chan struct{}, 1), room: make(chan struct{}, 1), size: make(chan struct{}, 1), want: firstSize}
	if t.stdin, err = session.StdinPipe(); err != nil {
		return fail(err)
	}
	out, err := session.StdoutPipe()
	if err != nil {
		return fail(err)
	}
	var stderr output
	session.Stderr = &stderr
	if err := session.Start(terminalCommand(l.unit, time.Until(l.ends))); err != nil {
		return fail(err)
	}
	late := time.AfterFunc(terminalWait, func() { _ = session.Close() })
	defer late.Stop()
	t.out = bufio.NewReaderSize(out, wire.MaxPiece)
	line, err := t.out.ReadSlice('\n')
	found := terminalLine.FindSubmatch(line)
	if found == nil {
		if err == nil {
			_ = session.Close()
		}
		_ = session.Wait() // then stderr is complete
		said, _ := stderr.read()
		return fail(errors.Join(fmt.Errorf("the shell did not start: %q %q", line[:min(len(line), 200)], said.Head[:min(len(said.Head), 500)]), err))
	}
	t.name = string(found[1])
	return t, nil
}

// start passes everything on until the shell or the login ends.
func (t *terminal) start(id uuid.UUID, say func(wire.Message)) {
	go t.write(id, say)
	go t.sizes()
	go func() {
		t.read(id, say)
		err := t.session.Wait()
		var exit *ssh.ExitError
		if err != nil && !(errors.As(err, &exit) && exit.Signal() == "") {
			return // the connection went: gone says so
		}
		select {
		case <-t.login.gone:
		case <-time.After(exitWait):
			close(t.exit)
		}
	}()
}

// read brings the screen. It stops while too much of it was not seen, and so
// does the program on the host.
func (t *terminal) read(id uuid.UUID, say func(wire.Message)) {
	buf := make([]byte, wire.MaxPiece)
	for {
		t.mu.Lock()
		free := wire.MaxWaiting - len(t.kept)
		t.mu.Unlock()
		if free <= 0 {
			select {
			case <-t.room:
				continue
			case <-t.login.gone:
				return
			}
		}
		n, err := t.out.Read(buf[:min(free, len(buf))])
		if n > 0 {
			t.mu.Lock()
			at := t.sent
			t.kept = append(t.kept, buf[:n]...)
			t.sent += int64(n)
			t.mu.Unlock()
			// What does not reach the API stays in kept for again.
			say(wire.Message{Type: wire.TypeScreen, Session: id, At: at, Bytes: buf[:n]})
		}
		if err != nil {
			return
		}
	}
}

// seen forgets the screen up to at.
func (t *terminal) seen(at int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if from := t.sent - int64(len(t.kept)); at > from && at <= t.sent {
		t.kept = append(t.kept[:0], t.kept[at-from:]...)
		tell(t.room)
	}
}

// progress says how far the input got: what waits is always the end of what
// was taken. The caller holds t.mu.
func (t *terminal) progress(id uuid.UUID) wire.Message {
	return wire.Message{Type: wire.TypeTyped, Session: id, At: t.taken - int64(len(t.queue)), Taken: t.taken}
}

// again is what the API may have missed.
func (t *terminal) again(id uuid.UUID) []wire.Message {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.refused = false // it hears here where to go on
	say := []wire.Message{t.progress(id)}
	at := t.sent - int64(len(t.kept))
	for rest := t.kept; len(rest) > 0; {
		n := min(len(rest), wire.MaxPiece)
		say = append(say, wire.Message{Type: wire.TypeScreen, Session: id, At: at, Bytes: append([]byte(nil), rest[:n]...)})
		rest, at = rest[n:], at+int64(n)
	}
	return say
}

// take queues the input of m. A byte that came before is never written again,
// and nothing is taken behind a hole that the API does not know of: what was
// typed before and after it would join to something that nobody typed. refusal
// is what the API is to hear, or nil.
func (t *terminal) take(m wire.Message) (refusal *wire.Message) {
	t.mu.Lock()
	defer t.mu.Unlock()
	b, end := m.Bytes, m.At+int64(len(m.Bytes))
	if end <= t.taken {
		return nil
	}
	if m.At < t.taken {
		b = b[t.taken-m.At:]
	}
	next := m.At <= t.taken || m.Skip && m.Taken == t.taken
	if !next || len(t.queue)+len(b) > wire.MaxWaiting {
		// Once for all pieces that were on their way.
		if t.refused && !m.Skip {
			return nil
		}
		t.refused = true
		say := t.progress(m.Session)
		say.Refused = true
		return &say
	}
	t.taken, t.refused = end, false
	t.queue = append(t.queue, b...)
	tell(t.keys)
	return nil
}

// write types the input, one piece after the other.
func (t *terminal) write(id uuid.UUID, say func(wire.Message)) {
	buf := make([]byte, wire.MaxPiece)
	for {
		t.mu.Lock()
		n := copy(buf, t.queue)
		t.mu.Unlock()
		if n == 0 {
			select {
			case <-t.keys:
				continue
			case <-t.login.gone:
				return
			}
		}
		if _, err := t.stdin.Write(buf[:n]); err != nil {
			return
		}
		t.mu.Lock()
		t.queue = append(t.queue[:0], t.queue[n:]...)
		m := t.progress(id)
		t.mu.Unlock()
		say(m)
	}
}

// resize asks for another size. Only the last one counts.
func (t *terminal) resize(s wire.Size) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if s != t.want {
		t.want = s
		tell(t.size)
	}
}

// sizes sets the size on the host, not more often than every sizeEvery: each
// time is a line in the host's log.
func (t *terminal) sizes() {
	set := firstSize
	for {
		select {
		case <-t.size:
		case <-t.login.gone:
			return
		}
		t.mu.Lock()
		want := t.want
		t.mu.Unlock()
		if want == set {
			continue
		}
		set = want
		if session, err := t.login.client.NewSession(); err == nil {
			late := time.AfterFunc(sizeWait, func() { _ = session.Close() })
			_ = session.Run("sudo -n /usr/bin/stty -F " + t.name + " rows " + strconv.Itoa(want.Rows) + " cols " + strconv.Itoa(want.Columns))
			late.Stop()
			_ = session.Close()
		}
		select {
		case <-time.After(sizeEvery):
		case <-t.login.gone:
			return
		}
	}
}
