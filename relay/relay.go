package relay

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/relay/wire"
	"golang.org/x/crypto/ssh"
)

// Version is the program's release, set when it is built.
var Version = "dev"

const (
	socketPath = "/relay/v1/ws"
	pingEvery  = 5 * time.Second
	writeWait  = 5 * time.Second
	connectMax = 15 * time.Second
	// lostAfter is how long a session outlives the connection to the API.
	lostAfter = 30 * time.Second
	// The server is told that nobody uses it after idleOff without a session,
	// and not before it has run for wakeFor. It may restart then.
	idleOff = time.Hour
	wakeFor = 15 * time.Minute
	// nonceStay is how long it is not told so, at least, once an approval begins.
	nonceStay = 10 * time.Minute
)

// Main is the program: `deploybot-relay [run|check] -file relay.json`. It
// returns the exit code.
func Main(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	command := "run"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command, args = args[0], args[1:]
	}
	flags := flag.NewFlagSet("deploybot-relay "+command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	path := flags.String("file", "/etc/deploybot-relay/relay.json", "the relay's file")
	state := flags.String("state", "/var/lib/deploybot-relay", "folder for what the relay remembers")
	off := flags.String("off-file", "", "file to make when nobody uses the relay, so that the server may restart; without it none is made")
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		return 2
	}
	fail := func(err error) int { fmt.Fprintln(stderr, "deploybot-relay:", err); return 1 }
	if command == "version" {
		fmt.Fprintln(stdout, Version)
		return 0
	}
	file, err := readFile(*path)
	if err != nil {
		return fail(err)
	}
	switch command {
	case "check":
		file.describe(stdout)
		return 0
	case "run":
	default:
		fmt.Fprintln(stderr, "deploybot-relay: the commands are run, check and version")
		return 2
	}
	r, err := newRelay(file, *state, slog.New(slog.NewJSONHandler(stdout, nil)))
	if err != nil {
		return fail(err)
	}
	if *off != "" {
		r.powerOff = func() error { return os.WriteFile(*off, nil, 0o600) }
	}
	r.run(ctx)
	return 0
}

func readFile(path string) (*File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFile {
		return nil, errors.New("the relay's file is too long")
	}
	return ParseFile(data)
}

// describe prints what the person compares with the other pages.
func (f *File) describe(w io.Writer) {
	fmt.Fprintf(w, "file      %s\napi       %s\napproval  %s\nkey       %s\naddress   %s\n", f.sum, f.API, f.Origin, f.CAKey, f.Address)
	for _, p := range f.Passkeys {
		fmt.Fprintf(w, "passkey   %s\n", p.Fingerprint())
	}
	for _, h := range f.Hosts {
		only := ""
		if h.Only != "" {
			only = "  one approved command at a time, no sessions"
		}
		fmt.Fprintf(w, "host      %s  %s  %s%s\n", h.Name, h.Address, ssh.FingerprintSHA256(h.key), only)
	}
}

// Relay is one run of the program.
type Relay struct {
	file     *File
	google   *google
	ca       signer
	log      *slog.Logger
	offPath  string
	boot     string
	client   *http.Client
	powerOff func() error // says that nobody uses the relay; nil says nothing
	started  time.Time

	mu   sync.Mutex
	conn *websocket.Conn // nil while the API is not reached
	lost time.Time       // since when
	off  []uuid.UUID     // hosts refused until a passkey turns them on
	// unsaved says that the disk may not hold off as it is; step tries again.
	unsaved bool
	nonces  nonces
	cur     *current // the one session, from its approval to its end
	used    time.Time
	write   sync.Mutex // one message at a time
	logMu   sync.Mutex // and one line for Google
}

// current is the session that is opening or open, a terminal, or the
// one command that was handed over. Its fields are guarded by the relay's lock.
type current struct {
	id      uuid.UUID
	host    *Host
	passkey string
	ends    time.Time
	cancel  context.CancelFunc
	login   *login    // nil while it opens
	why     string    // the reason it ends, once somebody said one
	kind    string    // the message that opened it: open, terminal or command
	term    *terminal // of a terminal, once it is open
	last    *wire.Result
	changed []string // comes with last
	number  int      // of the last command
	running sync.WaitGroup
	busy    bool
}

func newRelay(file *File, stateDir string, log *slog.Logger) (*Relay, error) {
	r := &Relay{
		file: file, google: newGoogle(file.CAKey), log: log, offPath: filepath.Join(stateDir, "off.json"), boot: uuid.NewString(),
		client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nonces: nonces{}, started: time.Now(), used: time.Now(), lost: time.Now(),
	}
	r.ca = func(ctx context.Context) (ssh.Signer, error) { return r.google.ca(ctx) }
	return r, r.readOff()
}

// offState is what a restart must not forget: the hosts that were turned off.
// They stay off until a passkey turns them on, whatever file the relay gets,
// also while a file leaves them out. File is for the programs before turn_on,
// which count the hosts for that one file only.
type offState struct {
	File  string      `json:"file"`
	Hosts []uuid.UUID `json:"hosts"`
}

func (r *Relay) readOff() error {
	data, err := os.ReadFile(r.offPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	var s offState
	if err == nil {
		err = json.Unmarshal(data, &s)
	}
	if err != nil {
		// Without it a host that was turned off would be on again.
		return fmt.Errorf("the hosts that are turned off cannot be read: %w", err)
	}
	r.off = s.Hosts
	r.unsaved = len(s.Hosts) > 0 && s.File != r.file.sum
	return nil
}

// saveOff writes hosts down as the ones that are off, and makes sure of it.
// The caller holds the relay's lock, so that no other change comes between.
func (r *Relay) saveOff(hosts []uuid.UUID) error {
	data, err := json.Marshal(offState{r.file.sum, hosts})
	if err != nil {
		return err
	}
	next := r.offPath + ".new"
	f, err := os.OpenFile(next, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(next, r.offPath); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(r.offPath))
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

// turnOff refuses the host from now on and ends its session. It voids every
// approval that is on its way, so that none given before counts after. A host
// that is not in the file is refused anyway.
func (r *Relay) turnOff(host uuid.UUID) {
	r.mu.Lock()
	clear(r.nonces)
	known := r.file.host(host)
	if known == nil {
		r.mu.Unlock()
		return
	}
	news := !slices.Contains(r.off, host)
	if news {
		r.off, r.unsaved = append(r.off, host), true
	}
	r.mu.Unlock()
	// The session ends first: it does not wait for the disk.
	r.end(func(c *current) bool { return c.host.ID == host }, wire.ReasonHostOff)
	var err error
	r.mu.Lock()
	if r.unsaved {
		err = r.saveOff(r.off)
		r.unsaved = err != nil
	}
	r.mu.Unlock()
	if err != nil {
		r.log.Error("a host that was turned off is not remembered across a restart yet", "host_id", host, "err", err)
	}
	if news {
		r.tell("host turned off", map[string]any{"host": known.Name, "host_id": host})
	}
}

// turnOn lets sessions on a host again, if a passkey approved exactly that. It
// is written down first: a host that cannot be written down stays off.
func (r *Relay) turnOn(request uuid.UUID, in wire.Open) {
	r.mu.Lock()
	host, passkey, err := r.file.approveTurnOn(r.nonces, request, in, time.Now())
	reason := wire.ReasonRefused
	if err == nil {
		rest := slices.DeleteFunc(slices.Clone(r.off), func(id uuid.UUID) bool { return id == host.ID })
		if err = r.saveOff(rest); err == nil {
			r.off, r.unsaved = rest, false
		} else {
			// What was written may be the new state: step writes the old one again.
			reason, r.unsaved = wire.ReasonNotSaved, true
		}
	}
	r.mu.Unlock()
	if err != nil {
		r.log.Warn("host not turned on", "request", request, "reason", reason, "err", err)
		go r.say(wire.Message{Type: wire.TypeFailed, Session: request, Reason: reason})
		return
	}
	r.tell("host turned on", map[string]any{"host": host.Name, "host_id": host.ID, "passkey": passkey})
	go r.say(wire.Message{Type: wire.TypeTurnedOn, Session: request, HostID: host.ID, Passkey: passkey})
}

// run keeps the relay connected until ctx is done.
func (r *Relay) run(ctx context.Context) {
	r.log.Info("relay started", "version", Version, "relay_id", r.file.RelayID, "file", r.file.sum, "hosts", len(r.file.Hosts), "off", len(r.off))
	off := []string{}
	for _, h := range r.file.Hosts {
		if slices.Contains(r.off, h.ID) {
			off = append(off, h.Name)
		}
	}
	r.tell("relay started", map[string]any{"version": Version, "file": r.file.sum, "off": off})
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go r.watch(ctx)
	pause := time.Second
	for ctx.Err() == nil {
		began := time.Now()
		err := r.connect(ctx)
		if ctx.Err() != nil {
			break
		}
		if time.Since(began) > time.Minute {
			pause = time.Second
		}
		r.log.Warn("not connected to the API", "err", err, "again_in", pause.String())
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
		pause = min(2*pause, connectMax)
	}
	r.end(nil, wire.ReasonLost)
	r.settle(5 * time.Second)
}

// settle waits a moment for the session to be gone from the host.
func (r *Relay) settle(limit time.Duration) {
	for until := time.Now().Add(limit); time.Now().Before(until); time.Sleep(50 * time.Millisecond) {
		r.mu.Lock()
		free := r.cur == nil
		r.mu.Unlock()
		if free {
			return
		}
	}
}

// watch ends a session that lost the API and tells an idle server so.
func (r *Relay) watch(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if r.step(time.Now()) {
			r.log.Info("no session for a while: the server may restart")
			if err := r.powerOff(); err != nil {
				r.log.Error("the server is not told that it may restart", "err", err)
			}
			// It restarts from outside, if that is due. If not, it is told again later.
			r.mu.Lock()
			r.used = time.Now()
			r.mu.Unlock()
		}
	}
}

// step does what is due at now and reports whether the server may restart.
func (r *Relay) step(now time.Time) bool {
	r.mu.Lock()
	lost := r.conn == nil && now.Sub(r.lost) >= lostAfter
	busy := r.cur != nil
	if busy {
		r.used = now
	}
	if r.unsaved {
		r.unsaved = r.saveOff(r.off) != nil
	}
	idle := !busy && r.powerOff != nil && now.Sub(r.used) >= idleOff && now.Sub(r.started) >= wakeFor
	r.mu.Unlock()
	if busy && lost {
		r.end(nil, wire.ReasonLost)
	}
	return idle
}

// connect holds one connection to the API until it ends.
func (r *Relay) connect(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	dial, stop := context.WithTimeout(ctx, connectMax)
	defer stop()
	token, err := r.google.identity(dial, r.file.API+socketPath)
	if err != nil {
		return fmt.Errorf("no identity token: %w", err)
	}
	ws, res, err := websocket.Dial(dial, r.file.API+socketPath, &websocket.DialOptions{HTTPClient: r.client, HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}})
	if err != nil {
		if res != nil {
			return fmt.Errorf("the API answered %d", res.StatusCode)
		}
		return err
	}
	defer ws.CloseNow()
	ws.SetReadLimit(wire.MaxMessage)
	r.hello(ctx, ws)
	defer func() {
		r.mu.Lock()
		r.conn, r.lost = nil, time.Now()
		r.mu.Unlock()
	}()
	r.log.Info("connected to the API")
	go func() {
		defer cancel()
		tick := time.NewTicker(pingEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			ping, stop := context.WithTimeout(ctx, pingEvery)
			err := ws.Ping(ping)
			stop()
			if err != nil {
				return
			}
		}
	}()
	for {
		_, data, err := ws.Read(ctx)
		if err != nil {
			return err
		}
		m, err := wire.Decode(data)
		if err != nil {
			return err
		}
		r.handle(m)
	}
}

// hello says who this is and what goes on, before anything else is said. After
// a short loss the API may have missed how things stand, so they are repeated.
func (r *Relay) hello(ctx context.Context, ws *websocket.Conn) {
	r.write.Lock()
	defer r.write.Unlock()
	r.mu.Lock()
	h := wire.Hello{Relay: r.file.RelayID, Program: Version, Boot: r.boot, Can: []string{wire.CanTurnOn, wire.CanCommand, wire.CanTerminal}, Hosts: []wire.HelloHost{}}
	for _, host := range r.file.Hosts {
		h.Hosts = append(h.Hosts, wire.HelloHost{ID: host.ID, Name: host.Name, Address: host.Address, Off: slices.Contains(r.off, host.ID), Only: host.Only})
	}
	say := []wire.Message{{Type: wire.TypeHello, Hello: &h}}
	if c := r.cur; c != nil {
		h.Session = c.id
		if c.login != nil {
			say = append(say, c.opened())
		}
		if c.term != nil {
			say = append(say, c.term.again(c.id)...)
		}
		if c.last != nil {
			say = append(say, c.result())
		}
	}
	r.conn = ws
	r.mu.Unlock()
	for _, m := range say {
		r.put(ctx, ws, m)
	}
}

func (c *current) opened() wire.Message {
	return wire.Message{Type: wire.TypeOpened, Session: c.id, Until: c.ends, Passkey: c.passkey}
}

func (c *current) result() wire.Message {
	return wire.Message{Type: wire.TypeResult, Session: c.id, Result: c.last, Changed: c.changed}
}

// say sends a message to the API, if it is there. What it misses, it hears
// again in hello or finds out by itself.
func (r *Relay) say(m wire.Message) {
	r.write.Lock()
	defer r.write.Unlock()
	r.mu.Lock()
	ws := r.conn
	r.mu.Unlock()
	if ws != nil {
		r.put(context.Background(), ws, m)
	}
}

func (r *Relay) put(ctx context.Context, ws *websocket.Conn, m wire.Message) {
	data, err := wire.Encode(m)
	if err == nil {
		ctx, cancel := context.WithTimeout(ctx, writeWait)
		defer cancel()
		err = ws.Write(ctx, websocket.MessageText, data)
	}
	if err != nil {
		r.log.Warn("message not sent", "type", m.Type, "err", err)
		_ = ws.CloseNow()
	}
}

// handle takes one message of the API. Nothing in it is trusted: a session
// opens only through approve. It never waits for the API or the host, so that
// an end or a host_off counts at once.
func (r *Relay) handle(m wire.Message) {
	switch m.Type {
	case wire.TypeNonce:
		r.mu.Lock()
		now := time.Now()
		if until := now.Add(nonceStay - idleOff); r.used.Before(until) {
			r.used = until
		}
		text := r.nonces.make(m.Session, now)
		r.mu.Unlock()
		go r.say(wire.Message{Type: wire.TypeNonce, Session: m.Session, Nonce: text})
	case wire.TypeHostOff:
		r.turnOff(m.HostID)
	case wire.TypeOpen, wire.TypeCommand, wire.TypeTerminal:
		r.open(m.Type, m.Session, *m.Open)
	case wire.TypeTurnOn:
		r.turnOn(m.Session, *m.Open)
	case wire.TypeRun:
		r.command(m.Session, *m.Run)
	case wire.TypeInput, wire.TypeSeen, wire.TypeSize:
		r.terminal(m)
	case wire.TypeEnd:
		r.end(func(c *current) bool { return c.id == m.Session }, wire.ReasonAsked)
	}
}

func (r *Relay) refuse(session uuid.UUID, reason string, cause error) {
	r.log.Warn("session refused", "session", session, "reason", reason, "err", cause)
	go r.say(wire.Message{Type: wire.TypeFailed, Session: session, Reason: reason})
}

// open checks the approval and starts the session or the terminal, or hands
// over the one command: kind is the type of the message that asks for it.
func (r *Relay) open(kind string, session uuid.UUID, in wire.Open) {
	check := r.file.approve
	switch kind {
	case wire.TypeCommand:
		check = r.file.approveCommand
	case wire.TypeTerminal:
		check = r.file.approveTerminal
	}
	r.mu.Lock()
	got, err := check(r.nonces, session, in, time.Now())
	reason := wire.ReasonRefused
	switch {
	case err != nil:
	case r.cur != nil:
		reason, err = wire.ReasonBusy, errors.New("another session is open")
	case slices.Contains(r.off, got.host.ID):
		reason, err = wire.ReasonHostOff, errors.New("the host is turned off")
	}
	if err != nil {
		r.mu.Unlock()
		r.refuse(session, reason, err)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &current{id: session, host: got.host, passkey: got.passkey, ends: got.ends, cancel: cancel, kind: kind}
	r.cur = c
	r.mu.Unlock()
	if kind == wire.TypeCommand {
		go r.carry(ctx, c, in)
		return
	}
	go r.hold(ctx, c)
}

// hold logs in and keeps the session until its end.
func (r *Relay) hold(ctx context.Context, c *current) {
	defer c.cancel()
	r.note(c, "session opening", "")
	l, failed := open(ctx, r.ca, c.id, c.host, r.file.Address, c.ends)
	var term *terminal
	if failed == nil && c.kind == wire.TypeTerminal {
		stop := context.AfterFunc(ctx, l.close)
		term, failed = l.terminal()
		stop()
	}
	r.mu.Lock()
	why := c.why
	if failed != nil || why != "" {
		r.cur, r.used = nil, time.Now()
		r.mu.Unlock()
		if l != nil {
			l.close()
		}
		if failed == nil {
			failed = &failure{why, errors.New("it ended while it opened")}
		}
		r.note(c, "session failed", failed.reason)
		r.refuse(c.id, failed.reason, failed.cause)
		return
	}
	c.login, c.term = l, term
	r.mu.Unlock()
	r.note(c, "session open", "")
	r.say(c.opened())
	var exit chan struct{} // stays nil without a terminal
	if term != nil {
		exit = term.exit
		term.start(c.id, r.say)
	}
	end := time.NewTimer(time.Until(c.ends))
	defer end.Stop()
	select {
	case <-l.gone:
	case <-end.C:
	case <-exit:
		if !time.Now().Before(c.ends.Add(-time.Second)) {
			break // the host stopped it
		}
		r.end(func(cur *current) bool { return cur == c }, wire.ReasonExit)
	}
	l.close()
	c.running.Wait()
	r.mu.Lock()
	reason := c.why
	if reason == "" {
		reason = wire.ReasonLost
		if !time.Now().Before(c.ends.Add(-time.Second)) {
			reason = wire.ReasonTime
		}
	}
	r.cur, r.used = nil, time.Now()
	r.mu.Unlock()
	r.note(c, "session ended", reason)
	r.say(wire.Message{Type: wire.TypeEnded, Session: c.id, Reason: reason})
}

// end ends the session if match accepts it; nil accepts any.
func (r *Relay) end(match func(*current) bool, why string) {
	r.mu.Lock()
	c := r.cur
	if c == nil || match != nil && !match(c) {
		r.mu.Unlock()
		return
	}
	if c.why == "" {
		c.why = why
	}
	l := c.login
	r.mu.Unlock()
	c.cancel()
	if l != nil {
		l.close()
	}
}

// command runs one command of the open session.
func (r *Relay) command(session uuid.UUID, cmd wire.Run) {
	r.mu.Lock()
	c := r.cur
	if c != nil && c.id == session && c.kind == wire.TypeTerminal {
		r.mu.Unlock()
		r.log.Warn("command refused: the session is a terminal", "session", session)
		return
	}
	if c == nil || c.id != session || c.kind != wire.TypeOpen || c.login == nil || c.why != "" {
		r.mu.Unlock()
		go r.say(wire.Message{Type: wire.TypeEnded, Session: session, Reason: wire.ReasonLost})
		return
	}
	// A number is run once, however often it comes.
	if c.busy || cmd.Number <= c.number || cmd.Seconds < 1 || time.Duration(cmd.Seconds)*time.Second > wire.MaxTimeout {
		r.mu.Unlock()
		r.log.Warn("command refused", "session", session, "command", cmd.Number)
		return
	}
	c.busy, c.number, c.last = true, cmd.Number, nil
	c.running.Add(1)
	l := c.login
	r.mu.Unlock()
	go func() {
		defer c.running.Done()
		res := l.run(cmd, func(so wire.Result) { r.say(wire.Message{Type: wire.TypeOutput, Session: session, Result: &so}) })
		r.mu.Lock()
		c.busy, c.last = false, &res
		r.mu.Unlock()
		r.say(wire.Message{Type: wire.TypeResult, Session: session, Result: &res})
	}()
}

// terminal passes on what belongs to the open terminal. For any other session
// it does nothing.
func (r *Relay) terminal(m wire.Message) {
	r.mu.Lock()
	c := r.cur
	var t *terminal
	if c != nil && c.id == m.Session && c.why == "" {
		t = c.term
	}
	r.mu.Unlock()
	if t == nil {
		return
	}
	switch m.Type {
	case wire.TypeInput:
		if refusal := t.take(m); refusal != nil {
			r.log.Warn("input refused: a piece is missing, or the host does not read", "session", m.Session)
			go r.say(*refusal)
		}
	case wire.TypeSeen:
		t.seen(m.At)
	case wire.TypeSize:
		t.resize(*m.Size)
	}
}

// note writes a session's start and end to the relay's own log and to
// Google's, never a command or an output.
func (r *Relay) note(c *current, what, reason string) {
	kind := c.kind
	if kind == wire.TypeOpen {
		kind = "agent"
	}
	r.tell(what, map[string]any{"session": c.id, "kind": kind, "host": c.host.Name, "host_id": c.host.ID, "passkey": c.passkey, "until": c.ends.UTC().Format(time.RFC3339), "reason": reason})
}

// tell writes a line to the relay's own log and to Google's, outside
// Deploybot.
func (r *Relay) tell(what string, fields map[string]any) {
	line := []any{}
	for _, k := range slices.Sorted(maps.Keys(fields)) {
		line = append(line, k, fields[k])
	}
	r.log.Info(what, line...)
	fields["message"] = what
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*googleWait)
		defer cancel()
		r.logMu.Lock()
		defer r.logMu.Unlock()
		if err := r.google.log(ctx, fields); err != nil {
			r.log.Warn("Google's log did not take a line", "err", err)
		}
	}()
}
