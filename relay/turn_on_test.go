package relay

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/relay/wire"
	"golang.org/x/crypto/ssh"
)

func (w *world) turnOff(host uuid.UUID) {
	w.t.Helper()
	w.boss.say(wire.Message{Type: wire.TypeHostOff, HostID: host})
}

// turnOnTerms are the ones of a new request, with the relay's nonce.
func (w *world) turnOnTerms(request uuid.UUID) wire.TurnOn {
	w.t.Helper()
	w.boss.say(wire.Message{Type: wire.TypeNonce, Session: request})
	return wire.TurnOn{V: 1, Act: wire.ActTurnOn, Relay: w.file.RelayID, Request: request, HostID: w.target.id, Host: "web-1", Address: w.target.address, Nonce: w.boss.next(wire.TypeNonce).Nonce}
}

func turnOnText(t *testing.T, terms wire.TurnOn) string {
	t.Helper()
	out, err := terms.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func (p *phone) approveTurnOn(t *testing.T, text string) wire.Open {
	t.Helper()
	return wire.Open{Terms: text, Answer: p.sign(t, wire.ChallengeTurnOn([]byte(text)))}
}

// askOn sends an approved request to turn the host on.
func (w *world) askOn() uuid.UUID {
	w.t.Helper()
	request := uuid.New()
	in := w.phone.approveTurnOn(w.t, turnOnText(w.t, w.turnOnTerms(request)))
	w.boss.say(wire.Message{Type: wire.TypeTurnOn, Session: request, Open: &in})
	return request
}

func (w *world) turnOn() {
	w.t.Helper()
	request := w.askOn()
	if m := w.boss.next(wire.TypeTurnedOn); m.Session != request || m.HostID != w.target.id || m.Passkey != w.file.Passkeys[0].Fingerprint() {
		w.t.Fatalf("%+v", m)
	}
}

// sync waits until the relay has handled what was said before.
func (w *world) sync() {
	w.t.Helper()
	w.boss.say(wire.Message{Type: wire.TypeNonce, Session: uuid.New()})
	w.boss.next(wire.TypeNonce)
}

func (w *world) halt() { w.stop(); <-w.done }

// wantOff starts the relay again and checks what it says of its first host.
func (w *world) wantOff(off bool) {
	w.t.Helper()
	w.start()
	hello := w.boss.hello()
	if hello.Hosts[0].Off != off || !slices.Contains(hello.Can, wire.CanTurnOn) {
		w.t.Fatalf("%+v, want off %t", hello, off)
	}
}

func (w *world) offFile() offState {
	w.t.Helper()
	data, err := os.ReadFile(filepath.Join(w.state, "off.json"))
	if err != nil {
		w.t.Fatal(err)
	}
	var s offState
	if err := json.Unmarshal(data, &s); err != nil {
		w.t.Fatal(err)
	}
	return s
}

func TestTurnOffAndOn(t *testing.T) {
	w, host := newSSHWorld(t)
	w.start()
	w.boss.hello()
	session := w.open()
	w.turnOff(uuid.New()) // not in the file: nothing to remember
	w.turnOff(host.id)
	w.ended(session, wire.ReasonHostOff)
	w.failed(w.ask(), wire.ReasonHostOff)
	if s := w.offFile(); len(s.Hosts) != 1 || s.Hosts[0] != host.id || s.File != w.file.sum {
		t.Fatal(s)
	}
	w.halt()

	// It stays off after a restart, and with another file.
	w.wantOff(true)
	w.halt()
	w.file.sum = "another file"
	w.wantOff(true)
	w.failed(w.ask(), wire.ReasonHostOff)

	// A passkey turns it on, and each session still needs its own approval.
	w.turnOn()
	w.boss.say(wire.Message{Type: wire.TypeRun, Session: uuid.New(), Run: &wire.Run{Number: 1, Command: "true", Seconds: 5}})
	w.boss.next(wire.TypeEnded)
	session = w.open()
	w.wantRun(session, 1, "echo on", "0|on\n|")
	w.boss.say(wire.Message{Type: wire.TypeEnd, Session: session})
	w.ended(session, wire.ReasonAsked)
	w.halt()
	w.wantOff(false)
	w.halt()

	w.cloud.mu.Lock()
	logs := strings.Join(w.cloud.logs, "\n")
	w.cloud.mu.Unlock()
	for _, want := range []string{"host turned off", "host turned on", `"off":["web-1"]`, `"off":[]`, host.id.String(), w.file.Passkeys[0].Fingerprint()} {
		if !strings.Contains(logs, want) {
			t.Errorf("Google's log lacks %q:\n%s", want, logs)
		}
	}
}

// TestOffState: what the relay finds at its start.
func TestOffState(t *testing.T) {
	w := newWorld(t, func(ca ssh.PublicKey) target { return target{uuid.New(), "203.0.113.7:22", ca} })
	path := filepath.Join(w.state, "off.json")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The older program wrote it, for another file, and this file has one more
	// host than the state knows of.
	gone := uuid.New()
	write(`{"file":"of long ago","hosts":["` + w.target.id.String() + `","` + gone.String() + `"]}`)
	w.wantOff(true)
	w.relay.step(time.Now())
	if s := w.offFile(); s.File != w.file.sum || len(s.Hosts) != 2 {
		t.Errorf("an older program would not read it: %+v", s)
	}
	// Turning one host on keeps the other off, although no file names it now.
	w.turnOn()
	if s := w.offFile(); len(s.Hosts) != 1 || s.Hosts[0] != gone {
		t.Error(s)
	}
	w.halt()
	w.file.Hosts[0].ID = gone // the next file has it again
	w.wantOff(true)
	w.halt()

	write("{")
	if _, err := newRelay(w.file, w.state, w.relay.log); err == nil {
		t.Fatal("started without knowing which hosts are off")
	}
}

// TestTurnOffVoidsApprovals: nothing approved before a Turn off counts after.
func TestTurnOffVoidsApprovals(t *testing.T) {
	w, host := newSSHWorld(t)
	w.start()
	w.boss.hello()
	w.turnOff(host.id)
	request := uuid.New()
	on := w.phone.approveTurnOn(t, turnOnText(t, w.turnOnTerms(request)))
	w.turnOff(host.id) // it was off already
	w.boss.say(wire.Message{Type: wire.TypeTurnOn, Session: request, Open: &on})
	w.failed(request, wire.ReasonRefused)

	w.turnOn()
	session := uuid.New()
	terms := text(t, w.terms(session))
	w.turnOff(host.id)
	w.turnOn()
	w.boss.say(wire.Message{Type: wire.TypeOpen, Session: session, Open: &wire.Open{Terms: terms, Answer: w.phone.approve(t, terms)}})
	w.failed(session, wire.ReasonRefused)

	w.turnOff(host.id)
	request = uuid.New()
	on = w.phone.approveTurnOn(t, turnOnText(t, w.turnOnTerms(request)))
	w.halt()
	w.wantOff(true)
	w.boss.say(wire.Message{Type: wire.TypeTurnOn, Session: request, Open: &on})
	w.failed(request, wire.ReasonRefused)
}

// TestDiskFails: what cannot be written down is off.
func TestDiskFails(t *testing.T) {
	w, host := newSSHWorld(t)
	w.start()
	w.boss.hello()
	w.turnOff(host.id)
	w.sync()
	block := filepath.Join(w.state, "off.json.new")
	set := func(broken bool) {
		t.Helper()
		var err error
		if broken {
			err = os.Mkdir(block, 0o700)
		} else {
			err = os.Remove(block)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	set(true)
	w.failed(w.askOn(), wire.ReasonNotSaved)
	w.failed(w.ask(), wire.ReasonHostOff)
	set(false)
	w.turnOn()
	set(true)
	w.turnOff(host.id)
	w.failed(w.ask(), wire.ReasonHostOff)
	if s := w.offFile(); len(s.Hosts) != 0 {
		t.Fatal(s)
	}
	set(false)
	w.relay.step(time.Now())
	if s := w.offFile(); len(s.Hosts) != 1 || s.Hosts[0] != host.id {
		t.Fatal("not saved when the disk works again", s)
	}
}

// TestTurnOffDoesNotWait: the open session ends while the disk hangs.
func TestTurnOffDoesNotWait(t *testing.T) {
	w, host := newSSHWorld(t)
	w.start()
	w.boss.hello()
	session := w.open()
	w.relay.mu.Lock()
	gone := w.relay.cur.login.gone
	w.relay.mu.Unlock()
	// Opening a pipe that nobody reads waits.
	block := filepath.Join(w.state, "off.json.new")
	if err := syscall.Mkfifo(block, 0o600); err != nil {
		t.Fatal(err)
	}
	w.turnOff(host.id)
	var late bool
	select {
	case <-gone:
	case <-time.After(5 * time.Second):
		late = true
	}
	read, err := os.OpenFile(block, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	if err := os.Remove(block); err != nil {
		t.Fatal(err)
	}
	if late {
		t.Fatal("the session went on while the disk hung")
	}
	w.ended(session, wire.ReasonHostOff)
	w.failed(w.ask(), wire.ReasonHostOff)
}

// TestTurnOnApproval: every way in which an approval does not hold.
func TestTurnOnApproval(t *testing.T) {
	w := newWorld(t, func(ca ssh.PublicKey) target { return target{uuid.New(), "203.0.113.7:22", ca} })
	now, request := time.Now(), uuid.New()
	for name, c := range map[string]struct {
		terms func(*wire.TurnOn)       // changed before the person signs
		text  func(string) string      // changed after it
		phone func(*phone)             // what the browser or the phone says
		at    time.Duration            // when the answer comes
		other func(*wire.Open, *phone) // anything else
		want  string
	}{
		"good":                    {},
		"another host":            {terms: func(t *wire.TurnOn) { t.HostID = uuid.New() }, want: "not in the relay's file"},
		"another relay":           {terms: func(t *wire.TurnOn) { t.Relay = uuid.New() }, want: "another relay"},
		"another request":         {terms: func(t *wire.TurnOn) { t.Request = uuid.New() }, want: "nonce"},
		"another name":            {terms: func(t *wire.TurnOn) { t.Host = "web-2" }, want: "differs"},
		"another address":         {terms: func(t *wire.TurnOn) { t.Address = "203.0.113.8:22" }, want: "differs"},
		"a nonce of its own":      {terms: func(t *wire.TurnOn) { t.Nonce = strings.Repeat("a", wire.NonceLen) }, want: "nonce"},
		"an old nonce":            {at: nonceTTL, want: "nonce"},
		"a space":                 {text: func(s string) string { return s + " " }, want: "one form"},
		"a field twice":           {text: func(s string) string { return strings.Replace(s, `{"v":1,`, `{"v":1,"v":1,`, 1) }, want: "one form"},
		"a field more":            {text: func(s string) string { return strings.Replace(s, `{"v":1,`, `{"v":1,"x":1,`, 1) }, want: "one form"},
		"from the console":        {phone: func(p *phone) { p.origin = "https://console.example.com" }, want: "does not hold"},
		"for another address":     {phone: func(p *phone) { p.rp = "example.com" }, want: "does not hold"},
		"in a frame":              {phone: func(p *phone) { p.cross = true }, want: "does not hold"},
		"another type":            {phone: func(p *phone) { p.kind = "webauthn.create" }, want: "does not hold"},
		"nobody present":          {phone: func(p *phone) { p.flags = 0x04 }, want: "does not hold"},
		"nobody verified":         {phone: func(p *phone) { p.flags = 0x01 }, want: "does not hold"},
		"another phone":           {phone: func(p *phone) { *p = *newPhone(t) }, want: "not in the relay's file"},
		"another phone, same id":  {phone: func(p *phone) { p.key = newPhone(t).key }, want: "does not hold"},
		"signed as a session":     {other: func(o *wire.Open, p *phone) { o.Answer = p.approve(t, o.Terms) }, want: "does not hold"},
		"signed without a label":  {other: func(o *wire.Open, p *phone) { o.Answer = p.sign(t, []byte(o.Terms)) }, want: "does not hold"},
		"no answer":               {other: func(o *wire.Open, _ *phone) { o.Answer = json.RawMessage(`{}`) }, want: "cannot be read"},
		"an answer to other text": {other: func(o *wire.Open, p *phone) { o.Answer = p.approveTurnOn(t, o.Terms+" ").Answer }, want: "does not hold"},
	} {
		n := nonces{}
		terms := wire.TurnOn{V: 1, Act: wire.ActTurnOn, Relay: w.file.RelayID, Request: request, HostID: w.target.id, Host: "web-1", Address: w.target.address, Nonce: n.make(request, now)}
		if c.terms != nil {
			c.terms(&terms)
		}
		p := *w.phone
		if c.phone != nil {
			c.phone(&p)
		}
		in := p.approveTurnOn(t, turnOnText(t, terms))
		if c.text != nil {
			in.Terms = c.text(in.Terms)
		}
		if c.other != nil {
			c.other(&in, &p)
		}
		host, passkey, err := w.file.approveTurnOn(n, request, in, now.Add(c.at))
		if c.want == "" {
			if err != nil || host.ID != w.target.id || passkey != w.file.Passkeys[0].Fingerprint() {
				t.Errorf("%s: %+v %v", name, host, err)
			}
			if _, _, err := w.file.approveTurnOn(n, request, in, now); err == nil {
				t.Error("the same approval counted twice")
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	// Every letter of the terms is signed.
	n := nonces{}
	good := w.phone.approveTurnOn(t, turnOnText(t, wire.TurnOn{V: 1, Act: wire.ActTurnOn, Relay: w.file.RelayID, Request: request, HostID: w.target.id, Host: "web-1", Address: w.target.address, Nonce: n.make(request, now)}))
	made := n[request]
	for i := range good.Terms {
		n[request] = made
		bad := []byte(good.Terms)
		bad[i] ^= 1
		if _, _, err := w.file.approveTurnOn(n, request, wire.Open{Terms: string(bad), Answer: good.Answer}, now); err == nil {
			t.Errorf("letter %d can change", i)
		}
	}
}

// TestKindsDoNotMix: an approval of one kind is nothing for the other.
func TestKindsDoNotMix(t *testing.T) {
	w, host := newSSHWorld(t)
	w.start()
	w.boss.hello()
	w.turnOff(host.id)
	id := uuid.New()
	on := w.phone.approveTurnOn(t, turnOnText(t, w.turnOnTerms(id)))
	w.boss.say(wire.Message{Type: wire.TypeOpen, Session: id, Open: &on})
	w.failed(id, wire.ReasonRefused)

	id = uuid.New()
	terms := text(t, w.terms(id))
	w.boss.say(wire.Message{Type: wire.TypeTurnOn, Session: id, Open: &wire.Open{Terms: terms, Answer: w.phone.approve(t, terms)}})
	w.failed(id, wire.ReasonRefused)
	w.failed(w.ask(), wire.ReasonHostOff)
}
