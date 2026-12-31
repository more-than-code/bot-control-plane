package relay

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/relay/wire"
)

func (w *world) terminalTerms(session uuid.UUID) wire.Terminal {
	w.t.Helper()
	return wire.Terminal{V: 1, Act: wire.ActTerminal, Relay: w.file.RelayID, Session: session, HostID: w.target.id, Host: "web-1", Address: w.target.address, Minutes: 15, Nonce: w.terms(session).Nonce}
}

func (w *world) askTerminal() uuid.UUID {
	w.t.Helper()
	session := uuid.New()
	text, err := w.terminalTerms(session).Encode()
	if err != nil {
		w.t.Fatal(err)
	}
	w.boss.say(wire.Message{Type: wire.TypeTerminal, Session: session, Open: &wire.Open{Terms: string(text), Answer: w.phone.sign(w.t, wire.ChallengeTerminal(text))}})
	return session
}

// screen is the person's side of a terminal: what came, and what was typed.
type screen struct {
	w     *world
	id    uuid.UUID
	text  []byte
	typed int64 // sent
	got   int64 // the host got
	taken int64
	deaf  bool // it confirms nothing
	// refused counts what the relay did not take.
	refused int
}

func (w *world) openTerminal() *screen {
	w.t.Helper()
	id := w.askTerminal()
	if m := w.boss.next(wire.TypeOpened); m.Session != id || time.Until(m.Until) < 14*time.Minute {
		w.t.Fatalf("%+v", m)
	}
	return &screen{w: w, id: id}
}

func (s *screen) take(m wire.Message) {
	s.w.t.Helper()
	switch m.Type {
	case wire.TypeScreen:
		end := m.At + int64(len(m.Bytes))
		if m.At > int64(len(s.text)) {
			s.w.t.Fatalf("a part of the screen is missing: %d after %d", m.At, len(s.text))
		}
		if end > int64(len(s.text)) {
			s.text = append(s.text, m.Bytes[int64(len(s.text))-m.At:]...)
		}
		if !s.deaf {
			s.w.boss.say(wire.Message{Type: wire.TypeSeen, Session: s.id, At: int64(len(s.text))})
		}
	case wire.TypeTyped:
		s.got, s.taken = max(s.got, m.At), max(s.taken, m.Taken)
		if m.Refused {
			s.refused++
		}
	default:
		s.w.t.Fatalf("%+v\n%s", m, s.text)
	}
}

func (s *screen) typeAt(at int64, text string) {
	s.w.boss.say(wire.Message{Type: wire.TypeInput, Session: s.id, At: at, Bytes: []byte(text)})
	s.typed = max(s.typed, at+int64(len(text)))
}

// skip types on behind a hole that starts at taken.
func (s *screen) skip(taken int64, text string) {
	s.w.boss.say(wire.Message{Type: wire.TypeInput, Session: s.id, At: s.typed, Skip: true, Taken: taken, Bytes: []byte(text)})
	s.typed += int64(len(text))
}

func (s *screen) write(text string) { s.typeAt(s.typed, text) }

// until waits until done holds.
func (s *screen) until(what string, done func() bool) {
	s.w.t.Helper()
	late := time.After(5 * time.Second)
	for !done() {
		select {
		case m := <-s.w.boss.got:
			s.take(m)
		case <-late:
			s.w.t.Fatalf("no %s in\n%q\n%s", what, s.text[max(0, len(s.text)-2000):], s.w.log)
		}
	}
}

func (s *screen) want(pattern string) string {
	s.w.t.Helper()
	re := regexp.MustCompile(pattern)
	s.until(pattern, func() bool { return re.Match(s.text) })
	return string(re.FindSubmatch(s.text)[0])
}

func (s *screen) ended(reason string) {
	s.w.t.Helper()
	late := time.After(5 * time.Second)
	for {
		select {
		case m := <-s.w.boss.got:
			if m.Type != wire.TypeEnded {
				s.take(m)
				continue
			}
			if m.Session != s.id || m.Reason != reason {
				s.w.t.Fatalf("%+v, want %s", m, reason)
			}
			return
		case <-late:
			s.w.t.Fatalf("not ended\n%q\n%s", s.text, s.w.log)
		}
	}
}

func TestTerminal(t *testing.T) {
	w, _ := newSSHWorld(t)
	w.start()
	w.boss.hello()
	s := w.openTerminal()
	s.write("echo $((40+2))-$(tty)-$TERM\n")
	s.want(`42-/dev/pts/\d+-xterm-256color`)
	s.write("stty size\n")
	s.want(`[\r\n]24 80\r`)

	// Many sizes become few, and the last one holds.
	for i := range 50 {
		w.boss.say(wire.Message{Type: wire.TypeSize, Session: s.id, Size: &wire.Size{Columns: 100 + i, Rows: 30}})
	}
	time.Sleep(2 * sizeEvery)
	s.write("stty size\n")
	s.want(`[\r\n]30 149\r`)

	// A byte is typed once, however often it comes.
	at := s.typed
	s.typeAt(at, "echo on")
	s.typeAt(at, "echo once")
	s.typeAt(at+5, "once\n")
	s.typeAt(at, "echo twice\n") // two bytes more: "e" and "\n" stand at the end
	s.want(`[\r\n]once\r\n`)
	s.until("typed", func() bool { return s.got == s.typed && s.taken == s.typed })

	// Pieces that never came: nothing behind them is typed, until the API says
	// that it knows, and then nothing of before is joined to it.
	s.write("echo keep")
	s.until("typed", func() bool { return s.got == s.typed })
	reached := s.typed
	s.typed += 10
	s.write("; echo joined\n")
	s.write("echo joined\n")
	s.until("a refusal", func() bool { return s.refused == 1 })
	if s.taken != reached {
		t.Errorf("taken %d, want %d", s.taken, reached)
	}
	s.skip(reached-1, "echo joined\n") // it does not know how far the input came
	s.until("a refusal", func() bool { return s.refused == 2 })
	s.skip(reached, "\x15echo after\n")
	s.want(`[\r\n]after\r`)
	s.until("typed", func() bool { return s.got == s.typed && s.taken == s.typed })
	if s.refused != 2 || bytes.Contains(s.text, []byte("joined")) {
		t.Errorf("%d refusals\n%q", s.refused, s.text)
	}

	// No command runs beside the shell, and one session at a time.
	w.begin(s.id, 1, "echo beside", 60)
	refused := w.askTerminalWhile(s)
	if refused.Reason != wire.ReasonBusy {
		t.Fatalf("%+v", refused)
	}

	s.write("exit 3\n")
	s.ended(wire.ReasonExit)
	if bytes.Contains(s.text, []byte("beside")) {
		t.Fatalf("%q", s.text)
	}
	for _, marker := range []string{"once", "after"} {
		if strings.Contains(w.log.String(), marker) {
			t.Errorf("the relay's log holds what was typed:\n%s", w.log)
		}
	}
	w.cloud.set(func() {
		if all := strings.Join(w.cloud.logs, "\n"); !strings.Contains(all, `"kind":"terminal"`) || strings.Contains(all, "once") {
			t.Error(all)
		}
	})

	// An agent's session takes no keys.
	agent := w.open()
	w.boss.say(wire.Message{Type: wire.TypeInput, Session: agent, Bytes: []byte("touch /tmp/x\n")})
	w.boss.say(wire.Message{Type: wire.TypeSize, Session: agent, Size: &wire.Size{Columns: 80, Rows: 24}})
	w.wantRun(agent, 1, "echo on", "0|on\n|")
}

// askTerminalWhile asks for another terminal while s is open.
func (w *world) askTerminalWhile(s *screen) wire.Message {
	w.t.Helper()
	other := uuid.New()
	w.boss.say(wire.Message{Type: wire.TypeNonce, Session: other})
	next := func(kind string) wire.Message {
		for {
			select {
			case m := <-w.boss.got:
				if m.Type == kind {
					return m
				}
				s.take(m)
			case <-time.After(5 * time.Second):
				w.t.Fatal("no", kind)
			}
		}
	}
	terms := wire.Terminal{V: 1, Act: wire.ActTerminal, Relay: w.file.RelayID, Session: other, HostID: w.target.id, Host: "web-1", Address: w.target.address, Minutes: 15, Nonce: next(wire.TypeNonce).Nonce}
	text, err := terms.Encode()
	if err != nil {
		w.t.Fatal(err)
	}
	w.boss.say(wire.Message{Type: wire.TypeTerminal, Session: other, Open: &wire.Open{Terms: string(text), Answer: w.phone.sign(w.t, wire.ChallengeTerminal(text))}})
	return next(wire.TypeFailed)
}

// TestTerminalReconnect: what the API missed comes again, and what was typed
// counts once.
func TestTerminalReconnect(t *testing.T) {
	w, _ := newSSHWorld(t)
	w.start()
	w.boss.hello()
	s := w.openTerminal()
	s.write("PS1='> '; echo ready\n")
	s.want(`[\r\n]ready\r`)
	s.deaf = true
	s.write("(sleep 1; echo mean; echo while) & echo $((1+1))x\n")
	s.want(`2x\r`)
	_ = w.boss.ws.CloseNow()
	time.Sleep(1500 * time.Millisecond)
	if h := w.boss.hello(); h.Session != s.id {
		t.Fatalf("%+v", h)
	}
	w.boss.next(wire.TypeOpened)
	s.deaf = false
	s.want(`mean\r\nwhile\r`)
	s.until("typed", func() bool { return s.taken == s.typed && s.got == s.typed })
	s.typeAt(s.typed-3, "1)x\necho $((2+3))y\n") // sent again with the rest
	s.want(`5y\r`)
	if n := bytes.Count(s.text, []byte("while\r")); n != 1 {
		t.Errorf("%d times: %q", n, s.text)
	}
}

// TestTerminalFlood: a program that writes without end waits for the person,
// and End now does not wait for it.
func TestTerminalFlood(t *testing.T) {
	w, _ := newSSHWorld(t)
	w.start()
	w.boss.hello()
	s := w.openTerminal()
	s.write("tty\n")
	tty := strings.TrimPrefix(s.want(`/dev/pts/\d+`), "/dev/")
	s.deaf = true
	seen := int64(len(s.text))
	s.write("yes\n")
	s.until("a full screen", func() bool { return int64(len(s.text)) == seen+wire.MaxWaiting })
	time.Sleep(300 * time.Millisecond)
	if len(w.boss.got) > 1 {
		t.Fatalf("%d messages more", len(w.boss.got))
	}
	// It goes on when the person has seen it.
	s.deaf = false
	w.boss.say(wire.Message{Type: wire.TypeSeen, Session: s.id, At: 1 << 40}) // more than there is
	w.boss.say(wire.Message{Type: wire.TypeSeen, Session: s.id, At: int64(len(s.text))})
	s.until("more", func() bool { return int64(len(s.text)) > seen+3*wire.MaxWaiting })
	at := time.Now()
	w.boss.say(wire.Message{Type: wire.TypeEnd, Session: s.id})
	s.ended(wire.ReasonAsked)
	if took := time.Since(at); took > 2*time.Second {
		t.Error("it took", took)
	}
	// What ran in it is gone, in this stand-in for a host too.
	for late := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		out, _ := exec.Command("ps", "-o", "args=", "-t", tty).Output()
		if !bytes.Contains(out, []byte("yes")) {
			break
		}
		if time.Now().After(late) {
			t.Fatalf("still there: %s", out)
		}
	}
}

func TestTerminalInputBound(t *testing.T) {
	s := &terminal{keys: make(chan struct{}, 1)}
	piece := bytes.Repeat([]byte("x"), wire.MaxPiece)
	at := int64(0)
	send := func(skip bool, taken int64, b []byte) *wire.Message {
		m := wire.Message{Type: wire.TypeInput, At: at, Skip: skip, Taken: taken, Bytes: b}
		at += int64(len(b))
		return s.take(m)
	}
	var refusal *wire.Message
	for refusal == nil {
		refusal = send(false, 0, piece)
	}
	if !refusal.Refused || refusal.At != 0 || refusal.Taken != wire.MaxWaiting || len(s.queue) != wire.MaxWaiting {
		t.Fatalf("%+v, %d wait", refusal, len(s.queue))
	}
	// The host reads a little: what was on its way behind the refused piece is
	// not taken, and nobody is told again.
	s.queue = s.queue[:len(s.queue)-100]
	if again := send(false, 0, []byte("tmp-old\n")); again != nil || s.taken != wire.MaxWaiting {
		t.Fatalf("%+v, taken %d", again, s.taken)
	}
	// The API goes on, first with too much again.
	if refusal = send(true, wire.MaxWaiting, piece); refusal == nil || refusal.Taken != wire.MaxWaiting {
		t.Fatalf("%+v", refusal)
	}
	if refusal = send(true, wire.MaxWaiting, []byte("ls\n")); refusal != nil || !bytes.HasSuffix(s.queue, []byte("xls\n")) || s.taken != at {
		t.Fatalf("%+v, taken %d of %d", refusal, s.taken, at)
	}
	if refusal = send(false, 0, []byte("id\n")); refusal != nil || s.taken != at {
		t.Fatalf("%+v, taken %d of %d", refusal, s.taken, at)
	}
	// What waits is counted right behind a hole too.
	if m := s.progress(uuid.Nil); m.Taken-m.At != int64(len(s.queue)) {
		t.Fatalf("%+v, %d wait", m, len(s.queue))
	}
	// After a loss of the connection a refusal is told again.
	at++
	if send(false, 0, []byte("a")) == nil || send(false, 0, []byte("b")) != nil {
		t.Fatal("not told once")
	}
	s.again(uuid.Nil)
	if send(false, 0, []byte("c")) == nil {
		t.Fatal("not told after a loss")
	}
}

func TestNoTerminal(t *testing.T) {
	w, host := newSSHWorld(t)
	w.start()
	w.boss.hello()
	guard := func(ctx context.Context, in io.Reader, out, _ io.Writer) { _, _ = io.Copy(out, in) }
	calls := 0
	host.mu.Lock()
	host.forced = func(ctx context.Context, in io.Reader, out, errs io.Writer) int {
		host.mu.Lock()
		calls++
		first := calls == 1
		host.mu.Unlock()
		if first {
			guard(ctx, in, out, errs)
			return 0
		}
		fmt.Fprintln(errs, "Failed to find executable /usr/bin/script")
		return 1
	}
	host.mu.Unlock()
	w.failed(w.askTerminal(), wire.ReasonNoTerminal)
	if !strings.Contains(w.log.String(), "Failed to find executable") {
		t.Error(w.log)
	}
}

// TestTerminalApproval: an approval of one kind opens nothing of another.
func TestTerminalApproval(t *testing.T) {
	w, _ := newSSHWorld(t)
	w.start()
	w.boss.hello()
	session := uuid.New()
	terminal, err := w.terminalTerms(session).Encode()
	if err != nil {
		t.Fatal(err)
	}
	w.boss.say(wire.Message{Type: wire.TypeOpen, Session: session, Open: &wire.Open{Terms: string(terminal), Answer: w.phone.sign(t, wire.ChallengeTerminal(terminal))}})
	w.failed(session, wire.ReasonRefused)
	session = uuid.New()
	agent := text(t, w.terms(session))
	w.boss.say(wire.Message{Type: wire.TypeTerminal, Session: session, Open: &wire.Open{Terms: agent, Answer: w.phone.approve(t, agent)}})
	w.failed(session, wire.ReasonRefused)

	now := time.Now()
	for name, c := range map[string]struct {
		terms func(*wire.Terminal)
		text  func(string) string
		phone func(*phone)
		label func([]byte) []byte
		at    time.Duration
		only  string
		want  string
	}{
		"good":                      {},
		"another host":              {terms: func(t *wire.Terminal) { t.HostID = uuid.New() }, want: "not in the relay's file"},
		"another relay":             {terms: func(t *wire.Terminal) { t.Relay = uuid.New() }, want: "another relay"},
		"another request":           {terms: func(t *wire.Terminal) { t.Session = uuid.New() }, want: "nonce"},
		"another name":              {terms: func(t *wire.Terminal) { t.Host = "web-2" }, want: "differs"},
		"another address":           {terms: func(t *wire.Terminal) { t.Address = "203.0.113.8:22" }, want: "differs"},
		"a nonce of its own":        {terms: func(t *wire.Terminal) { t.Nonce = strings.Repeat("a", 43) }, want: "nonce"},
		"an old nonce":              {at: nonceTTL, want: "nonce"},
		"another length afterwards": {text: func(s string) string { return strings.Replace(s, `"minutes":15`, `"minutes":120`, 1) }, want: "does not hold"},
		"a space":                   {text: func(s string) string { return s + " " }, want: "one form"},
		"signed as a session":       {label: wire.Challenge, want: "does not hold"},
		"signed as a turn-on":       {label: wire.ChallengeTurnOn, want: "does not hold"},
		"signed as a command":       {label: wire.ChallengeCommand, want: "does not hold"},
		"from the console":          {phone: func(p *phone) { p.origin = "https://console.example.com" }, want: "does not hold"},
		"in a frame":                {phone: func(p *phone) { p.cross = true }, want: "does not hold"},
		"nobody present":            {phone: func(p *phone) { p.flags = 0x04 }, want: "does not hold"},
		"nobody verified":           {phone: func(p *phone) { p.flags = 0x01 }, want: "does not hold"},
		"another phone":             {phone: func(p *phone) { *p = *newPhone(t) }, want: "not in the relay's file"},
		"single commands only":      {only: wire.OnlyCommand, want: "no terminal"},
	} {
		n, id := nonces{}, uuid.New()
		terms := wire.Terminal{V: 1, Act: wire.ActTerminal, Relay: w.file.RelayID, Session: id, HostID: w.target.id, Host: "web-1", Address: w.target.address, Minutes: 15, Nonce: n.make(id, now)}
		if c.terms != nil {
			c.terms(&terms)
		}
		p := *w.phone
		if c.phone != nil {
			c.phone(&p)
		}
		signed, err := terms.Encode()
		if err != nil {
			t.Fatal(err)
		}
		label := wire.ChallengeTerminal
		if c.label != nil {
			label = c.label
		}
		in := wire.Open{Terms: string(signed), Answer: p.sign(t, label(signed))}
		if c.text != nil {
			in.Terms = c.text(in.Terms)
		}
		file := *w.file
		file.Hosts = append([]Host(nil), file.Hosts...)
		file.Hosts[0].Only = c.only
		got, err := file.approveTerminal(n, id, in, now.Add(c.at))
		switch {
		case c.want == "" && (err != nil || got.host.Name != "web-1" || !got.ends.Equal(now.Add(15*time.Minute))):
			t.Errorf("%s: %+v %v", name, got, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}
