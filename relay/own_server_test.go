package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/relay/wire"
)

// ownWorld is Deploybot's own server with a passkey, without systemd.
type ownWorld struct {
	t     *testing.T
	o     *ownServer
	phone *phone
	host  uuid.UUID
	dir   string
	now   time.Time
	runs  []wire.Command
	log   []string // the server's journal
	// does is what a command does.
	does func(ctx context.Context, stdout, stderr io.Writer) (wire.Result, error)
}

func newOwnWorld(t *testing.T) *ownWorld {
	t.Helper()
	w := &ownWorld{t: t, phone: newPhone(t), host: uuid.New(), dir: t.TempDir(), now: time.Date(2026, 12, 31, 3, 0, 0, 0, time.UTC)}
	zero := 0
	w.does = func(context.Context, io.Writer, io.Writer) (wire.Result, error) { return wire.Result{Exit: &zero}, nil }
	w.write("api.env", "PASSWORD=very-secret-password\n")
	w.write("guard", "as it was")
	w.settings(nil)
	if err := os.MkdirAll(filepath.Join(w.dir, "state", "used"), 0o700); err != nil {
		t.Fatal(err)
	}
	w.o = &ownServer{file: w.path("own.json"), state: w.path("state"), now: func() time.Time { return w.now }, protection: []string{w.path("guard*")},
		journal: func(line string) { w.log = append(w.log, line) },
		run: func(ctx context.Context, terms wire.Command, stdout, stderr io.Writer) (wire.Result, error) {
			w.runs = append(w.runs, terms)
			return w.does(ctx, stdout, stderr)
		}}
	return w
}

func (w *ownWorld) path(name string) string { return filepath.Join(w.dir, name) }

func (w *ownWorld) write(name, text string) {
	w.t.Helper()
	if err := os.WriteFile(w.path(name), []byte(text), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func (w *ownWorld) settings(change func(map[string]any)) {
	w.t.Helper()
	f := map[string]any{"host_id": w.host, "rp_id": "approve.example.com", "origin": testOrigin, "passkeys": []Passkey{w.phone.passkey(w.t)}, "settings_files": []string{w.path("api.env")}}
	if change != nil {
		change(f)
	}
	data, _ := json.Marshal(f)
	w.write("own.json", string(data))
}

func ownTerms(host uuid.UUID, now time.Time) wire.Command {
	return wire.Command{V: 2, Act: wire.ActCommand, Relay: uuid.New(), Request: uuid.New(), HostID: host, Host: "own-server", Address: "192.0.2.10:22",
		Reason: "look at the disk", GrantID: uuid.New(), Agent: "Claude", Code: "K7QM", Nonce: strings.Repeat("a", wire.NonceLen),
		Command: "df -h", Seconds: 60, Ends: wire.CommandTime(now.Add(10 * time.Minute))}
}

func (w *ownWorld) terms() wire.Command { return ownTerms(w.host, w.now) }

func approval(t *testing.T, p *phone, terms wire.Command) wire.Open {
	t.Helper()
	text, err := terms.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return wire.Open{Terms: string(text), Answer: p.sign(t, wire.ChallengeCommand(text))}
}

// line is one approval as the relay sends it.
func line(open wire.Open) string {
	data, _ := json.Marshal(open)
	return string(data) + "\n"
}

// send runs the program with one line and returns its answers.
func (w *ownWorld) send(text string) []wire.HostAnswer {
	w.t.Helper()
	in, out := io.Pipe()
	defer out.Close()
	go func() { _, _ = io.WriteString(out, text) }()
	var stdout, stderr bytes.Buffer
	code := w.o.serve(context.Background(), in, &stdout, &stderr)
	got := answers(w.t, stdout.String())
	if last := got[len(got)-1]; (code == 0) != (last.Result != nil) {
		w.t.Errorf("exit code %d with %+v", code, last)
	}
	if strings.Contains(stderr.String(), "secret") {
		w.t.Error(stderr.String())
	}
	return got
}

func answers(t *testing.T, text string) []wire.HostAnswer {
	t.Helper()
	var out []wire.HostAnswer
	for l := range strings.Lines(text) {
		var a wire.HostAnswer
		if err := json.Unmarshal([]byte(l), &a); err != nil {
			t.Fatalf("%q: %v", l, err)
		}
		out = append(out, a)
	}
	if len(out) == 0 {
		t.Fatal("no answer")
	}
	return out
}

func (w *ownWorld) refused(name, text, reason string) {
	w.t.Helper()
	before := len(w.runs)
	if got := w.send(text); len(got) != 1 || got[0].Refused != reason || got[0].Started {
		w.t.Errorf("%s: %+v, want %s", name, got, reason)
	}
	if len(w.runs) != before {
		w.t.Errorf("%s: the command ran", name)
	}
}

func TestRunApproved(t *testing.T) {
	w := newOwnWorld(t)
	three := 3
	w.does = func(_ context.Context, stdout, stderr io.Writer) (wire.Result, error) {
		_, _ = io.WriteString(stdout, "is very-secret-pass")
		_, _ = io.WriteString(stdout, "word here")
		_, _ = io.WriteString(stderr, "new-made-password")
		w.write("api.env", "PASSWORD=new-made-password\n")
		w.write("guard", "changed")
		w.write("guard-new", "")
		w.write("guard-new-made-password", "")
		w.write("elsewhere/file", "changed")
		return wire.Result{Exit: &three}, nil
	}
	if err := errors.Join(os.Mkdir(w.path("elsewhere"), 0o700), os.Symlink(w.path("elsewhere"), w.path("guard-link"))); err != nil {
		t.Fatal(err)
	}
	w.write("elsewhere/file", "as it was")
	terms := w.terms()
	open := approval(t, w.phone, terms)
	got := w.send(line(open))
	if len(got) != 2 || !got[0].Started || got[1].Result == nil {
		t.Fatalf("%+v", got)
	}
	r := got[1].Result
	if string(r.Stdout.Head) != "is [HIDDEN] here" || string(r.Stderr.Head) != "[HIDDEN]" || *r.Exit != 3 || r.Number != 1 {
		t.Errorf("%s | %s | %+v", r.Stdout.Head, r.Stderr.Head, r)
	}
	if want := []string{w.path("elsewhere/file"), w.path("guard"), w.path("guard-new"), w.path("guard-[HIDDEN]")}; !slices.Equal(got[1].Changed, want) {
		t.Errorf("changed: %q", got[1].Changed)
	}
	if len(w.runs) != 1 || w.runs[0] != terms {
		t.Fatalf("%+v", w.runs)
	}
	id := "request " + terms.Request.String()
	if len(w.log) != 2 || !strings.HasPrefix(w.log[0], id+" approved by passkey SHA256:") || w.log[1] != id+" ended with exit code 3, 4 protected files changed" {
		t.Errorf("the journal: %q", w.log)
	}
	// Used once, also after a restart: nothing but the folder remembers it.
	w.refused("again", line(open), wire.ReasonUsed)
	again := terms
	again.Command = "reboot"
	w.refused("another command with the same id", line(approval(t, w.phone, again)), wire.ReasonUsed)
	if last := w.log[len(w.log)-1]; !strings.HasPrefix(last, id+" refused: ") {
		t.Errorf("the journal: %q", last)
	}
}

func TestCheckOwnServer(t *testing.T) {
	w := newOwnWorld(t)
	check := func() (int, string, string) {
		var stdout, stderr strings.Builder
		code := w.o.check(&stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}
	w.write("api.env", "A=1\nTOKEN=tiny-1\n")
	if code, out, errs := check(); code != 0 || errs != "" || !strings.Contains(out, "host id   "+w.host.String()) || !strings.Contains(out, "NOT hidden: TOKEN in "+w.path("api.env")+", line 2,") || strings.Contains(out, "tiny") {
		t.Errorf("%d %s %s", code, out, errs)
	}
	w.write("api.env", "A=1\nsome words\n")
	if code, out, errs := check(); code != 1 || out != "" || !strings.Contains(errs, w.path("api.env")+", line 2: ") || strings.Contains(errs, "words") {
		t.Errorf("%d %s %s", code, out, errs)
	}
}

func TestRunApprovedRefuses(t *testing.T) {
	w := newOwnWorld(t)
	for name, change := range map[string]func(*wire.Command){
		"another host":  func(c *wire.Command) { c.HostID = uuid.New() },
		"ended":         func(c *wire.Command) { c.Ends = wire.CommandTime(w.now) },
		"too far ahead": func(c *wire.Command) { c.Ends = wire.CommandTime(w.now.Add(wire.MaxCommandAhead + time.Second)) },
	} {
		terms := w.terms()
		change(&terms)
		w.refused(name, line(approval(t, w.phone, terms)), wire.ReasonRefused)
	}
	// One letter of any field differs from what was signed.
	terms := w.terms()
	open := approval(t, w.phone, terms)
	for name, change := range map[string]func(*wire.Command){
		"relay":    func(c *wire.Command) { c.Relay = uuid.New() },
		"request":  func(c *wire.Command) { c.Request = uuid.New() },
		"host":     func(c *wire.Command) { c.Host += "x" },
		"address":  func(c *wire.Command) { c.Address += "2" },
		"reason":   func(c *wire.Command) { c.Reason += "x" },
		"grant":    func(c *wire.Command) { c.GrantID = uuid.New() },
		"agent":    func(c *wire.Command) { c.Agent += "x" },
		"code":     func(c *wire.Command) { c.Code += "x" },
		"nonce":    func(c *wire.Command) { c.Nonce = strings.Repeat("b", wire.NonceLen) },
		"command":  func(c *wire.Command) { c.Command += " " },
		"seconds":  func(c *wire.Command) { c.Seconds++ },
		"internet": func(c *wire.Command) { c.Internet = true },
		"ends":     func(c *wire.Command) { c.Ends = wire.CommandTime(w.now.Add(time.Minute)) },
	} {
		other := terms
		change(&other)
		text, err := other.Encode()
		if err != nil {
			t.Fatal(name, err)
		}
		w.refused(name, line(wire.Open{Terms: string(text), Answer: open.Answer}), wire.ReasonRefused)
	}
	// The passkey, the page and the person.
	for name, change := range map[string]func(*phone){
		"unknown passkey":  func(p *phone) { *p = *newPhone(t) },
		"another key":      func(p *phone) { p.key = newPhone(t).key },
		"the console":      func(p *phone) { p.origin = "https://console.example.com" },
		"another site":     func(p *phone) { p.rp = "console.example.com" },
		"not present":      func(p *phone) { p.flags = 0x04 },
		"not verified":     func(p *phone) { p.flags = 0x01 },
		"a new passkey":    func(p *phone) { p.kind = "webauthn.create" },
		"in another frame": func(p *phone) { p.cross = true },
	} {
		p := *w.phone
		change(&p)
		w.refused(name, line(approval(t, &p, w.terms())), wire.ReasonRefused)
	}
	// An approval of another kind.
	session := wire.Terms{V: 1, Relay: uuid.New(), Session: uuid.New(), HostID: w.host, Host: "own-server", Address: "192.0.2.10:22", Minutes: 30,
		Reason: "x", GrantID: uuid.New(), Agent: "Claude", Code: "K7QM", Nonce: strings.Repeat("a", wire.NonceLen)}
	sessionText := text(t, session)
	w.refused("a session", line(wire.Open{Terms: sessionText, Answer: w.phone.approve(t, sessionText)}), wire.ReasonRefused)
	own, _ := terms.Encode()
	w.refused("signed as a session", line(wire.Open{Terms: string(own), Answer: w.phone.approve(t, string(own))}), wire.ReasonRefused)

	w.refused("not JSON", "id\n", wire.ReasonRefused)
	w.refused("empty", "\n", wire.ReasonRefused)
	w.refused("too long", strings.Repeat("x", maxApproval+1)+"\n", wire.ReasonRefused)
	if used, _ := os.ReadDir(w.path("state/used")); len(used) != 0 {
		t.Errorf("a refused request counts as used: %v", used)
	}
	if got := w.send(line(open)); got[len(got)-1].Result == nil {
		t.Errorf("the good one: %+v", got)
	}
}

// What the server cannot be sure of stops the command.
func TestRunApprovedNeedsItsFiles(t *testing.T) {
	good := func(w *ownWorld) string { return line(approval(t, w.phone, w.terms())) }
	for name, breakIt := range map[string]func(*ownWorld){
		"no settings":           func(w *ownWorld) { _ = os.Remove(w.path("own.json")) },
		"others may write it":   func(w *ownWorld) { _ = os.Chmod(w.path("own.json"), 0o622) },
		"unknown field":         func(w *ownWorld) { w.settings(func(f map[string]any) { f["more"] = 1 }) },
		"no files to hide":      func(w *ownWorld) { w.settings(func(f map[string]any) { f["settings_files"] = []string{} }) },
		"a relative path":       func(w *ownWorld) { w.settings(func(f map[string]any) { f["settings_files"] = []string{"api.env"} }) },
		"no passkey":            func(w *ownWorld) { w.settings(func(f map[string]any) { f["passkeys"] = []Passkey{} }) },
		"another page":          func(w *ownWorld) { w.settings(func(f map[string]any) { f["rp_id"] = "example.com" }) },
		"no file to hide":       func(w *ownWorld) { _ = os.Remove(w.path("api.env")) },
		"a long file to hide":   func(w *ownWorld) { w.write("api.env", strings.Repeat("x", maxSettings+1)) },
		"no folder to remember": func(w *ownWorld) { _ = os.Remove(w.path("state/used")) },
	} {
		w := newOwnWorld(t)
		text := good(w)
		breakIt(w)
		want := wire.ReasonHostFile
		if name == "no folder to remember" {
			want = wire.ReasonNotSaved
		}
		w.refused(name, text, want)
	}
}

func TestRunApprovedOneAtATime(t *testing.T) {
	w := newOwnWorld(t)
	first, second := line(approval(t, w.phone, w.terms())), line(approval(t, w.phone, w.terms()))
	var inner []wire.HostAnswer
	w.does = func(context.Context, io.Writer, io.Writer) (wire.Result, error) {
		inner = w.send(second)
		return wire.Result{}, errors.New("systemd is away")
	}
	got := w.send(first)
	if len(inner) != 1 || inner[0].Refused != wire.ReasonBusy {
		t.Errorf("second: %+v", inner)
	}
	if len(got) != 2 || got[1].Refused != wire.ReasonNoStart {
		t.Errorf("first: %+v", got)
	}
	w.refused("a try that did not start is used too", first, wire.ReasonUsed)
}

// The end of the connection reaches the command.
func TestRunApprovedLosesTheRelay(t *testing.T) {
	w := newOwnWorld(t)
	in, out := io.Pipe()
	w.does = func(ctx context.Context, _, _ io.Writer) (wire.Result, error) {
		_ = out.Close()
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
			t.Error("the command was not stopped")
		}
		return wire.Result{Stopped: wire.StoppedSession}, nil
	}
	go func() { _, _ = io.WriteString(out, line(approval(t, w.phone, w.terms()))) }()
	var stdout bytes.Buffer
	w.o.serve(context.Background(), in, &stdout, io.Discard)
	if len(w.runs) != 1 {
		t.Error("the command did not run")
	}
}

func TestCommandProperties(t *testing.T) {
	terms := ownTerms(uuid.New(), time.Now())
	terms.Command = "echo $HOME"
	got := strings.Join(commandProperties(terms, "guard"), " ")
	if !strings.Contains(got, "IPAddressDeny=any") || !strings.HasSuffix(got, "-- /bin/sh -c echo $$HOME") {
		t.Error(got)
	}
	terms.Internet = true
	if got := strings.Join(commandProperties(terms, "guard"), " "); strings.Contains(got, "IPAddress") {
		t.Error(got)
	}
}

// Another user's link is not followed, and a file of any length is no burden.
func TestSnapshot(t *testing.T) {
	w := newOwnWorld(t)
	w.write("target", "x")
	if err := errors.Join(os.Symlink(w.path("target"), w.path("guard-link")), os.Truncate(w.path("guard"), maxMarked+1)); err != nil {
		t.Fatal(err)
	}
	marks := w.o.snapshot()
	if marks[w.path("target")] == "" || marks[w.path("guard-link")] == "" || strings.Contains(marks[w.path("guard")], "SHA256") {
		t.Errorf("%q", marks)
	}
	if os.Geteuid() != 0 {
		return // only root can give a file away
	}
	if err := os.Lchown(w.path("guard-link"), 12345, 12345); err != nil {
		t.Fatal(err)
	}
	if marks = w.o.snapshot(); marks[w.path("target")] != "" || marks[w.path("guard-link")] == "" {
		t.Errorf("%q", marks)
	}
}

func TestChanged(t *testing.T) {
	many := map[string]string{"odd\nname": "1"}
	for range maxChanged + 5 {
		many[uuid.NewString()] = "1"
	}
	if got := changed(nil, many); len(got) != maxChanged+1 || got[maxChanged] != "and 6 more" {
		t.Error(len(got), got[len(got)-1])
	}
	if got := changed(map[string]string{"odd\nname": "1", "same": "1"}, map[string]string{"same": "1"}); !slices.Equal(got, []string{`"odd\nname"`}) {
		t.Error(got)
	}
	long := strings.Repeat("\x01", 4000)
	if got := changed(nil, map[string]string{long: "1"}); len(got) != 1 || len(got[0]) != maxChangedName+len("...") {
		t.Error(got)
	}
}
