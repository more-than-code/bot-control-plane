//go:build realhost

package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/relay/wire"
	"golang.org/x/crypto/ssh"
)

// The part for Deploybot's own server, against the same real host as in
// realhost_test.go. Debian 13 is what that server runs.

const ownSecret = "real \"secret\" value+/~123"

type realOwn struct {
	*realHost
	id    uuid.UUID
	phone *phone
	ca    ssh.Signer
	block string
	key   ssh.PublicKey // the host's
}

func newRealOwn(t *testing.T) *realOwn {
	t.Helper()
	h := &realOwn{realHost: newRealHost(t), id: uuid.New(), phone: newPhone(t)}
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	h.ca, _ = ssh.NewSignerFromKey(key)

	// The program is put where the block would put it, so that it downloads
	// nothing.
	program := filepath.Join(t.TempDir(), "deploybot-relay")
	build := exec.Command("go", "build", "-trimpath", "-o", program, "../cmd/deploybot-relay")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	data, err := os.ReadFile(program)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	h.do("umask 022; mkdir -p /usr/local/lib/deploybot-own-server")
	if out, err := exec.Command("docker", "cp", program, h.name+":/usr/local/lib/deploybot-own-server/deploybot-relay").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	h.do("umask 077; cat > /root/test.env <<'END'\nSECRET=" + ownSecret + "\nMODE=on\nEND\n")
	own, _ := json.Marshal(map[string]any{"host_id": h.id, "rp_id": "approve.example.com", "origin": testOrigin, "passkeys": []Passkey{h.phone.passkey(t)}, "settings_files": []string{"/root/test.env"}})
	h.block = script(t, "own-server-setup.sh", "@RELAY_ADDRESS@", h.from, "@HOST_ID@", h.id.String(), "@CA_KEY@", strings.TrimSpace(string(ssh.MarshalAuthorizedKey(h.ca.PublicKey()))),
		"@VERSION@", "v0.0.0", "@SHA256@", hex.EncodeToString(sum[:]), "@OWN_FILE@", string(own))
	out := strings.TrimSpace(h.do(h.block))
	if h.key, _, _, _, err = ssh.ParseAuthorizedKey([]byte(out[strings.LastIndex(out, "\n")+1:])); err != nil {
		t.Fatal(out, err)
	}
	t.Cleanup(func() { h.do(script(t, "own-server-remove.sh")) })
	h.up()
	return h
}

func (h *realOwn) login() *ssh.Client {
	h.t.Helper()
	signer, err := certificate(h.ca, uuid.New(), &Host{ID: h.id}, h.from, time.Now())
	if err != nil {
		h.t.Fatal(err)
	}
	c, err := ssh.Dial("tcp", h.address, &ssh.ClientConfig{User: loginUser, HostKeyCallback: ssh.FixedHostKey(h.key), HostKeyAlgorithms: []string{ssh.KeyAlgoED25519}, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}})
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { _ = c.Close() })
	return c
}

func (h *realOwn) terms(command string, seconds int, internet bool) wire.Command {
	terms := ownTerms(h.id, time.Now())
	terms.Command, terms.Seconds, terms.Internet = command, seconds, internet
	return terms
}

// begin hands an approval over and returns the session and what it writes.
func (h *realOwn) begin(c *ssh.Client, open wire.Open, asked string) (*ssh.Session, *bytes.Buffer, func() string) {
	h.t.Helper()
	s, err := c.NewSession()
	if err != nil {
		h.t.Fatal(err)
	}
	in, _ := s.StdinPipe()
	var stdout bytes.Buffer
	var stderr lockedBuffer
	s.Stdout, s.Stderr = &stdout, &stderr
	if err := s.Start(asked); err != nil {
		h.t.Fatal(err)
	}
	if _, err := io.WriteString(in, line(open)); err != nil {
		h.t.Fatal(err)
	}
	return s, &stdout, stderr.String
}

func (h *realOwn) hand(open wire.Open) []wire.HostAnswer {
	h.t.Helper()
	s, out, log := h.begin(h.login(), open, "anything")
	_ = s.Wait()
	h.t.Log(strings.TrimSpace(log()))
	return answers(h.t, out.String())
}

func (h *realOwn) run(command string, seconds int, internet bool) (wire.Result, []string) {
	h.t.Helper()
	got := h.hand(approval(h.t, h.phone, h.terms(command, seconds, internet)))
	last := got[len(got)-1]
	if len(got) != 2 || !got[0].Started || last.Result == nil {
		h.t.Fatalf("%s: %+v", command, got)
	}
	return *last.Result, last.Changed
}

func TestRealOwnSetup(t *testing.T) {
	h := newRealOwn(t)
	const own = traces + `; find /usr/local/lib/deploybot-own-server /etc/deploybot-own-server /var/lib/deploybot-own-server -ls 2>&1 | awk '{print $3,$5,$6,$NF}'`
	once := h.do(own)
	h.do(h.block)
	if twice := h.do(own); twice != once {
		t.Fatalf("a second run changes something:\n%s\n%s", once, twice)
	}
	// What makes the block stop: the files stay as they were.
	for name, c := range map[string]struct{ before, after, block, want string }{
		"AllowUsers":             {"printf 'AllowUsers root\\n' > /etc/ssh/sshd_config.d/10-first.conf", "rm /etc/ssh/sshd_config.d/10-first.conf", h.block, "AllowUsers"},
		"another ForceCommand":   {"printf 'Match User deploybot-relay\\n  ForceCommand /bin/true\\n' > /etc/ssh/sshd_config.d/10-first.conf", "rm /etc/ssh/sshd_config.d/10-first.conf", h.block, "forcecommand"},
		"more in sudo":           {"umask 337; echo 'deploybot-relay ALL=(root) NOPASSWD: ALL' > /etc/sudoers.d/70-more", "rm /etc/sudoers.d/70-more", h.block, "another rule"},
		"another host's id":      {"true", "true", strings.Replace(h.block, "HOST_ID='"+h.id.String(), "HOST_ID='"+uuid.NewString(), 1), "another host"},
		"bad settings":           {"true", "true", strings.Replace(h.block, `"settings_files":["/root/test.env"]`, `"settings_files":["/root/none.env"]`, 1), "refuses its settings"},
		"a line that is unclear": {"echo 'some words' >> /root/test.env", "sed -i '$d' /root/test.env", h.block, "/root/test.env, line 3: "},
	} {
		h.do(c.before)
		if out, err := h.try(c.block); err == nil || !strings.Contains(out, c.want) || !strings.Contains(out, "as they were") {
			t.Errorf("%s: %v %s", name, err, out)
		}
		h.do(c.after)
		if now := h.do(own); now != once {
			t.Errorf("%s: something changed:\n%s\n%s", name, once, now)
		}
	}
	// The block of every other host would let the relay run anything here.
	if out, err := h.try(script(t, "host-setup.sh")); err == nil || !strings.Contains(out, "a setup block of its own") {
		t.Errorf("%v %s", err, out)
	}
	if now := h.do(own); now != once {
		t.Errorf("the other block changed something:\n%s\n%s", once, now)
	}
	if out, err := h.try(strings.Replace(h.block, "SHA256='", "SHA256='0", 1)); err == nil {
		t.Error(out)
	}
	h.do(script(t, "own-server-remove.sh"))
	h.do(script(t, "own-server-remove.sh"))
	if left := h.do(own); strings.Contains(left, "own-server.json") || strings.Contains(left, "60-deploybot") || !strings.Contains(left, "/var/lib/deploybot-own-server/used") {
		t.Error(left)
	}
	h.do("mkdir -p /usr/local/lib/deploybot-own-server")
}

func TestRealOwnCommand(t *testing.T) {
	h := newRealOwn(t)
	res, changed := h.run("id -un; echo err >&2; exit 3", 60, false)
	if string(res.Stdout.Head) != "root\n" || string(res.Stderr.Head) != "err\n" || res.Exit == nil || *res.Exit != 3 || len(changed) != 0 {
		t.Errorf("%+v %q", res, changed)
	}
	// It arrives as it was written, on several lines too.
	odd := "f() {\n\techo \"\\\\ \\$HOME | %u ${UNSET:-x} `echo t`\"\n}\nf; echo '# ; & *' \"$HOME\" # end"
	if res, _ := h.run(odd, 60, false); string(res.Stdout.Head) != "\\ $HOME | %u x t\n# ; & * /root\n" {
		t.Errorf("%q %q", res.Stdout.Head, res.Stderr.Head)
	}
	if res, _ := h.run("cat; tty; env | sort", 60, false); !strings.HasPrefix(string(res.Stdout.Head), "not a tty\n") || strings.Contains(string(res.Stdout.Head), "SUDO") {
		t.Errorf("%s", res.Stdout.Head)
	}

	if log := h.do("journalctl -t deploybot-relay --no-pager"); !strings.Contains(log, " approved by passkey SHA256:") || !strings.Contains(log, " ended with exit code 3, 0 protected files changed") {
		t.Error(log)
	}

	// Used once, and a changed letter.
	open := approval(t, h.phone, h.terms("true", 60, false))
	if got := h.hand(open); got[len(got)-1].Result == nil {
		t.Errorf("%+v", got)
	}
	if got := h.hand(open); len(got) != 1 || got[0].Refused != wire.ReasonUsed {
		t.Errorf("%+v", got)
	}
	bad := approval(t, h.phone, h.terms("true", 60, false))
	bad.Terms = strings.Replace(bad.Terms, `"true"`, `"tru3"`, 1)
	if got := h.hand(bad); len(got) != 1 || got[0].Refused != wire.ReasonRefused {
		t.Errorf("%+v", got)
	}

	// The values of the settings file, in every way that is named in the spec.
	res, _ = h.run("cat /root/test.env; base64 /root/test.env; (echo x; cat /root/test.env) | base64; (echo xy; cat /root/test.env) | base64 -w0; . /dev/null; "+
		"S=$(sed -n 's/^SECRET=//p' /root/test.env) sh -c 'tr \"\\0\" \"\\n\" < /proc/$$/environ | grep ^S='", 60, false)
	text := string(res.Stdout.Head)
	if strings.Contains(text, "secret") || strings.Count(text, hiddenMark) != 5 || !strings.Contains(text, "MODE=on") {
		t.Errorf("%s | %s", text, res.Stderr.Head)
	}

	// A change of the protection.
	if _, changed := h.run("umask 077; echo '# x' > /etc/cron.d/test-more; mkdir -p /root/.ssh; echo x >> /root/.ssh/authorized_keys", 60, false); !strings.Contains(strings.Join(changed, " "), "/etc/cron.d/test-more") || !strings.Contains(strings.Join(changed, " "), "/root/.ssh/authorized_keys") {
		t.Errorf("%q", changed)
	}
	h.do("rm -rf /etc/cron.d/test-more /root/.ssh/authorized_keys")
}

// TestRealOwnLogin: the relay's login alone opens nothing.
func TestRealOwnLogin(t *testing.T) {
	h := newRealOwn(t)
	c := h.login()
	for _, asked := range []string{"id", "/bin/sh", "sudo -n /usr/local/lib/deploybot-own-server/deploybot-relay version"} {
		s, out, _ := h.begin(c, wire.Open{}, asked)
		_ = s.Wait()
		if got := answers(t, out.String()); len(got) != 1 || got[0].Refused != wire.ReasonRefused {
			t.Errorf("%s: %+v", asked, got)
		}
	}
	for name, start := range map[string]func(*ssh.Session) error{
		"a shell": func(s *ssh.Session) error { return s.Shell() }, "sftp": func(s *ssh.Session) error { return s.RequestSubsystem("sftp") },
	} {
		s, _ := c.NewSession()
		in, _ := s.StdinPipe()
		out, _ := s.StdoutPipe()
		if err := start(s); err != nil {
			t.Fatal(name, err)
		}
		_, _ = io.WriteString(in, "id\n")
		if text, _ := io.ReadAll(out); len(answers(t, string(text))) != 1 || !strings.Contains(string(text), wire.ReasonRefused) {
			t.Errorf("%s: %s", name, text)
		}
	}
	if s, _ := c.NewSession(); s.RequestPty("xterm", 24, 80, nil) == nil {
		t.Error("a terminal opens")
	}
	for _, network := range []string{"tcp", "unix"} {
		address := map[string]string{"tcp": "127.0.0.1:22", "unix": "/run/dbus/system_bus_socket"}[network]
		if conn, err := c.Dial(network, address); err == nil {
			_ = conn.Close()
			t.Error("a forward opens:", address)
		}
	}
	if _, err := c.Listen("tcp", "127.0.0.1:4444"); err == nil {
		t.Error("a forward back opens")
	}
	// As the user itself, with sudo: one command line and no other.
	const program = "/usr/local/lib/deploybot-own-server/deploybot-relay"
	for _, args := range []string{program, program + " version", program + " run-approved x", "PATH=/tmp " + program + " run-approved", "/bin/sh", "-E " + program + " run-approved", "-u nobody " + program + " run-approved"} {
		if out, err := h.try("su -s /bin/sh deploybot-relay -c 'sudo -n " + args + " </dev/null'"); err == nil || strings.Contains(out, "refused") {
			t.Errorf("%s: %v %s", args, err, out)
		}
	}
}

// TestRealOwnEnds: nothing runs after the limit or a cut connection.
func TestRealOwnEnds(t *testing.T) {
	h := newRealOwn(t)
	began := time.Now()
	res, _ := h.run("echo before; "+family("98771"), 2, false)
	if res.Stopped != wire.StoppedTime || res.Exit != nil || string(res.Stdout.Head) != "before\n" || time.Since(began) > 12*time.Second {
		t.Errorf("%+v after %s", res, time.Since(began))
	}
	if out := h.do("pgrep -af 'sleep 98771' || true"); out != "" {
		t.Error(out)
	}
	// A command that ends by itself leaves nothing behind either.
	if res, _ := h.run("sleep 98772 & setsid sleep 98772 & echo done", 60, false); res.Exit == nil || *res.Exit != 0 || string(res.Stdout.Head) != "done\n" {
		t.Errorf("%+v", res)
	}
	if out := h.do("pgrep -af 'sleep 98772' || true"); out != "" {
		t.Error(out)
	}
	for mark, cut := range map[string]func(*ssh.Client){
		"98773": func(c *ssh.Client) { _ = c.Close() },
		"98774": func(*ssh.Client) { h.do("pkill -KILL -u deploybot-relay") },
		"98775": func(*ssh.Client) { h.do("pkill -KILL -f 'deploybot-relay run-approved$'") },
	} {
		c := h.login()
		_, _, _ = h.begin(c, approval(t, h.phone, h.terms(family(mark), 600, false)), "x")
		time.Sleep(1500 * time.Millisecond)
		if out := h.do("pgrep -af 'sleep " + mark + "' || true"); out == "" {
			t.Error(mark, "did not start")
		}
		cut(c)
		t.Log(mark, h.gone(mark, 10*time.Second))
	}
}

// TestRealOwnNetwork: without the internet a command reaches this server only.
func TestRealOwnNetwork(t *testing.T) {
	h := newRealOwn(t)
	try := func(address string) string {
		return "timeout 3 bash -c 'echo > /dev/tcp/" + address + "' 2>&1 | grep -q refused && echo reached || echo no; "
	}
	// Nothing listens there, so "refused" says that the other side answered.
	outside := h.from + "/9"
	lookup := "timeout 3 bash -c 'echo x > /dev/udp/203.0.113.53/53' 2>/dev/null && echo asked; timeout 3 bash -c 'echo x > /dev/udp/127.0.0.53/53' 2>/dev/null && echo asked; true"
	if res, _ := h.run(try(outside)+try("127.0.0.1/9")+lookup, 60, false); string(res.Stdout.Head) != "no\nreached\n" {
		t.Errorf("without: %q %q", res.Stdout.Head, res.Stderr.Head)
	}
	if res, _ := h.run(try(outside)+try("127.0.0.1/9")+lookup, 60, true); string(res.Stdout.Head) != "reached\nreached\nasked\nasked\n" {
		t.Errorf("with: %q %q", res.Stdout.Head, res.Stderr.Head)
	}
}

// The relay's own way there: it logs in, hands the approval over and reads the
// answers.
func TestRealOwnRelay(t *testing.T) {
	h := newRealOwn(t)
	host := &Host{ID: h.id, Name: "own-server", Address: h.address, Only: wire.OnlyCommand, key: h.key}
	ca := func(context.Context) (ssh.Signer, error) { return h.ca, nil }
	run := func(terms wire.Command) (*login, func() (wire.HostAnswer, error)) {
		t.Helper()
		l, answer, failed := handOver(t.Context(), ca, terms.Request, host, h.from, approval(t, h.phone, terms), time.Now().Add(time.Minute))
		if failed != nil {
			t.Fatal(failed)
		}
		t.Cleanup(l.close)
		return l, answer
	}
	terms := h.terms("id -un; exit 4", 60, false)
	_, answer := run(terms)
	if a, err := answer(); err != nil || !a.Started {
		t.Fatalf("%+v %v", a, err)
	}
	if a, err := answer(); err != nil || a.Result == nil || *a.Result.Exit != 4 || string(a.Result.Stdout.Head) != "root\n" {
		t.Fatalf("%+v %v", a, err)
	}
	_, answer = run(terms)
	if a, err := answer(); err != nil || a.Refused != wire.ReasonUsed {
		t.Fatalf("%+v %v", a, err)
	}
	mark := "98776"
	l, answer := run(h.terms(family(mark), 600, false))
	if a, err := answer(); err != nil || !a.Started {
		t.Fatalf("%+v %v", a, err)
	}
	time.Sleep(time.Second)
	l.close()
	if a, err := answer(); !errors.Is(err, errLost) {
		t.Fatalf("%+v %v", a, err)
	}
	t.Log(h.gone(mark, 10*time.Second))
}
