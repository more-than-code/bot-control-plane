//go:build realhost

package relay

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/relay/wire"
	"golang.org/x/crypto/ssh"
)

// The tests in this file run the relay against a real SSH server and a real
// systemd: a container that docs/relay.md, "Test on a real host", starts.
//
//	DEPLOYBOT_TEST_RELAY_HOST=<container> go test -tags realhost -run TestReal ./relay

type realHost struct {
	t             *testing.T
	name          string
	from, address string
}

func newRealHost(t *testing.T) *realHost {
	t.Helper()
	h := &realHost{t: t, name: os.Getenv("DEPLOYBOT_TEST_RELAY_HOST")}
	if h.name == "" {
		t.Fatal("DEPLOYBOT_TEST_RELAY_HOST is not set")
	}
	out, err := exec.Command("docker", "inspect", h.name, "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}} {{.Gateway}}{{end}}").Output()
	if err != nil {
		t.Fatal(err)
	}
	f := strings.Fields(string(out))
	h.address, h.from = f[0]+":22", f[1]
	return h
}

func (h *realHost) try(script string) (string, error) {
	cmd := exec.Command("docker", "exec", "-i", h.name, "sh", "-s")
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (h *realHost) do(script string) string {
	h.t.Helper()
	out, err := h.try(script)
	if err != nil {
		h.t.Fatalf("%v: %s", err, out)
	}
	return out
}

func script(t *testing.T, name string, values ...string) string {
	t.Helper()
	data, err := os.ReadFile("scripts/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return strings.NewReplacer(values...).Replace(string(data))
}

func (h *realHost) setup(ca ssh.PublicKey, id uuid.UUID, from string) string {
	return script(h.t, "host-setup.sh", "@RELAY_ADDRESS@", from, "@HOST_ID@", id.String(), "@CA_KEY@", strings.TrimSpace(string(ssh.MarshalAuthorizedKey(ca))))
}

// traces is everything that the setup could leave.
const traces = `{ cat /etc/ssh/sshd_config.d/* /etc/ssh/deploybot_relay_*; ls /etc/ssh /etc/ssh/sshd_config.d /etc/sudoers.d; id deploybot-relay; sshd -T; } 2>&1`

func TestRealSetup(t *testing.T) {
	h := newRealHost(t)
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	ca, _ := ssh.NewPublicKey(key.Public())
	h.do(script(t, "host-remove.sh"))
	clean := h.do(traces)
	id := uuid.New()

	// A broken configuration: nothing changes.
	h.do("echo Nonsense yes > /etc/ssh/sshd_config.d/10-broken.conf")
	broken, _ := h.try(traces)
	if out, err := h.try(h.setup(ca, id, h.from)); err == nil || !strings.Contains(out, "Nothing was changed") {
		t.Fatal(out)
	}
	if after, _ := h.try(traces); after != broken {
		t.Fatal(after)
	}
	h.do("rm /etc/ssh/sshd_config.d/10-broken.conf")

	// A setting that wins over ours: the files go back.
	h.do("printf 'AllowUsers root\\n' > /etc/ssh/sshd_config.d/10-first.conf")
	if out, err := h.try(h.setup(ca, id, h.from)); err == nil || !strings.Contains(out, "AllowUsers") {
		t.Fatal(out)
	}
	if left := h.do("rm /etc/ssh/sshd_config.d/10-first.conf; ls /etc/ssh/sshd_config.d /etc/ssh /etc/sudoers.d"); strings.Contains(left, "deploybot") {
		t.Fatal(left)
	}

	out := h.do(h.setup(ca, id, h.from))
	if !strings.Contains(out, ssh.FingerprintSHA256(ca)) || !strings.Contains(out, "ssh-ed25519 ") {
		t.Fatal(out)
	}
	// The last line, for the setup guide.
	lines := strings.Split(strings.TrimSpace(out), "\n")
	packed, ok := strings.CutPrefix(lines[len(lines)-1], "deploybot-host:")
	data, err := base64.RawURLEncoding.DecodeString(packed)
	var line struct{ ID, Key, CA string }
	if !ok || err != nil || json.Unmarshal(data, &line) != nil {
		t.Fatal(out)
	}
	if key := strings.TrimSpace(h.do("cut -d' ' -f1,2 /etc/ssh/ssh_host_ed25519_key.pub")); line.ID != id.String() || line.Key != key || line.CA != ssh.FingerprintSHA256(ca) {
		t.Errorf("%+v", line)
	}
	once := h.do(traces)
	h.do(h.setup(ca, id, h.from))
	if twice := h.do(traces); twice != once {
		t.Fatalf("a second run changes something:\n%s\n%s", once, twice)
	}
	h.do(script(t, "host-remove.sh"))
	h.do(script(t, "host-remove.sh"))
	if after := h.do(traces); after != clean {
		t.Fatalf("left behind:\n%s\nwas\n%s", after, clean)
	}

	// The SSH server does not run: everything else still goes.
	h.do(h.setup(ca, id, h.from))
	h.do("systemctl stop ssh")
	out = h.do(script(t, "host-remove.sh"))
	h.do("systemctl start ssh")
	if !strings.Contains(out, "not reloaded") {
		t.Error(out)
	}
	if after := h.do(traces); after != clean {
		t.Fatalf("left behind:\n%s\nwas\n%s", after, clean)
	}
}

// TestRealPlainKey: a key that the host's own configuration accepts for
// everybody does not log in as the relay's user.
func TestRealPlainKey(t *testing.T) {
	w, h := newRealWorld(t)
	_, private, _ := ed25519.GenerateKey(rand.Reader)
	key, _ := ssh.NewSignerFromKey(private)
	h.do("cat > /usr/local/bin/test-keys <<'END'\n#!/bin/sh\necho '" + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key.PublicKey()))) + "'\nEND\n" +
		"chmod 755 /usr/local/bin/test-keys\n" +
		"printf 'AuthorizedKeysCommand /usr/local/bin/test-keys\\nAuthorizedKeysCommandUser nobody\\n' > /etc/ssh/sshd_config.d/10-keys.conf\n" +
		"systemctl reload ssh")
	t.Cleanup(func() {
		h.do("rm /usr/local/bin/test-keys /etc/ssh/sshd_config.d/10-keys.conf; systemctl reload ssh")
		h.up()
	})
	h.up()
	// It is set up again with the host's own configuration in place.
	ca, err := w.cloud.google().ca(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	h.do(h.setup(ca.PublicKey(), w.file.Hosts[0].ID, h.from))
	h.up()
	for user, want := range map[string]bool{"root": true, loginUser: false} {
		c, err := ssh.Dial("tcp", h.address, &ssh.ClientConfig{User: user, HostKeyCallback: ssh.FixedHostKey(w.file.Hosts[0].key), HostKeyAlgorithms: []string{ssh.KeyAlgoED25519}, Auth: []ssh.AuthMethod{ssh.PublicKeys(key)}})
		if err == nil {
			_ = c.Close()
		}
		if (err == nil) != want {
			t.Errorf("%s: %v", user, err)
		}
	}
}

func newRealWorld(t *testing.T) (*world, *realHost) {
	t.Helper()
	h := newRealHost(t)
	id := uuid.New()
	w := newWorld(t, func(ca ssh.PublicKey) target {
		out := h.do(h.setup(ca, id, h.from))
		_, line, _ := strings.Cut(out, "\nssh-ed25519 ")
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte("ssh-ed25519 " + line))
		if err != nil {
			t.Fatal(out, err)
		}
		h.up()
		return target{id, h.address, key}
	})
	w.file.Address = h.from
	t.Cleanup(func() { h.do(script(t, "host-remove.sh")) })
	return w, h
}

// up waits until the SSH server answers: it does not for a moment while it
// reloads.
func (h *realHost) up() {
	h.t.Helper()
	time.Sleep(300 * time.Millisecond)
	for range 50 {
		if c, err := net.DialTimeout("tcp", h.address, time.Second); err == nil {
			_ = c.Close()
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	h.t.Fatal("the SSH server does not answer")
}

// gone waits until nothing with the mark runs on the host.
func (h *realHost) gone(mark string, limit time.Duration) time.Duration {
	h.t.Helper()
	began := time.Now()
	for {
		out := h.do("pgrep -af 'sleep " + mark + "' || true; systemctl list-units --no-legend --plain 'deploybot-relay-*'")
		if strings.TrimSpace(out) == "" {
			return time.Since(began)
		}
		if time.Since(began) > limit {
			h.t.Fatalf("still there after %s:\n%s", limit, out)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// family starts a child in the background and one in a session of its own.
func family(mark string) string {
	return "sleep " + mark + " & setsid sleep " + mark + " & (trap '' TERM; sleep " + mark + ")"
}

func TestRealSession(t *testing.T) {
	w, h := newRealWorld(t)
	w.start()
	w.boss.hello()
	session := w.open()
	w.wantRun(session, 1, "id -un; echo err >&2; exit 3", "3|root\n|err\n")
	w.wantRun(session, 2, oddCommand, oddOutput)
	odd := "echo \"\\\\ \\$HOME $$ | %u ${UNSET:-x} `echo t`\tü\n  two \" ; echo '# ; & *' # end"
	plain := h.do(strings.ReplaceAll(odd, "$$", "$(echo 1)"))
	w.wantRun(session, 3, strings.ReplaceAll(odd, "$$", "$(echo 1)"), "0|"+plain+"|")
	w.wantRun(session, 4, "cat; tty; echo $?", "0|not a tty\n1\n|") // no input, no terminal
	w.wantRun(session, 5, "kill -9 $$", "5||")                      // systemd-run says 255 for a signal

	w.begin(session, 6, family("98761"), 2)
	if got := w.result(); got != "time||" {
		t.Fatal(got)
	}
	if out := h.do("pgrep -af 'sleep 98761' || true"); out != "" {
		t.Fatal(out)
	}

	// End now.
	w.begin(session, 7, family("98762"), 600)
	time.Sleep(time.Second)
	w.boss.say(wire.Message{Type: wire.TypeEnd, Session: session})
	w.ended0(session)
	t.Log("after End now:", h.gone("98762", 10*time.Second))

	// The connection to the host is cut.
	session = w.open()
	w.begin(session, 1, family("98763"), 600)
	time.Sleep(time.Second)
	h.do("pkill -KILL -u deploybot-relay")
	w.ended0(session)
	t.Log("after a cut connection:", h.gone("98763", 10*time.Second))

	// The network goes silent: the host ends it by itself.
	session = w.open()
	w.begin(session, 1, family("98764"), 600)
	time.Sleep(time.Second)
	network := func(verb string) {
		if out, err := exec.Command("docker", "network", verb, "bridge", h.name).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	network("disconnect")
	defer network("connect")
	t.Log("after a silent network:", h.gone("98764", 45*time.Second))
	w.ended0(session)
}

// ended0 waits for the end, whatever came of the command.
func (w *world) ended0(session uuid.UUID) {
	w.t.Helper()
	if m := w.boss.next(wire.TypeResult); m.Result.Stopped != wire.StoppedSession {
		w.t.Fatalf("%+v", m.Result)
	}
	if m := w.boss.next(wire.TypeEnded); m.Session != session {
		w.t.Fatalf("%+v", m)
	}
}

// TestRealEnd: at the end time the host stops the session by itself.
func TestRealEnd(t *testing.T) {
	w, h := newRealWorld(t)
	google := w.cloud.google()
	ca := func(ctx context.Context) (ssh.Signer, error) { return google.ca(ctx) }
	l, failed := open(context.Background(), ca, uuid.New(), &w.file.Hosts[0], h.from, time.Now().Add(6*time.Second))
	if failed != nil {
		t.Fatal(failed)
	}
	defer l.close()
	res := l.run(wire.Run{Number: 1, Command: family("98765"), Seconds: 600}, func(wire.Result) {})
	if res.Exit != nil || res.Stopped == "" {
		t.Fatalf("%+v", res)
	}
	t.Log(res.Stopped, h.gone("98765", 3*time.Second))
}

func TestRealCertificates(t *testing.T) {
	w, h := newRealWorld(t)
	host := &w.file.Hosts[0]
	ca, err := w.cloud.google().ca(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	try := func(user string, change func(*ssh.Certificate)) error {
		_, private, _ := ed25519.GenerateKey(rand.Reader)
		key, _ := ssh.NewSignerFromKey(private)
		now := time.Now()
		cert := &ssh.Certificate{Key: key.PublicKey(), CertType: ssh.UserCert, KeyId: "test", ValidPrincipals: []string{"deploybot-relay-" + host.ID.String()},
			ValidAfter: uint64(now.Add(-time.Minute).Unix()), ValidBefore: uint64(now.Add(time.Minute).Unix()),
			Permissions: ssh.Permissions{CriticalOptions: map[string]string{"source-address": h.from}}}
		change(cert)
		if err := cert.SignCert(rand.Reader, ca); err != nil {
			t.Fatal(err)
		}
		signer, _ := ssh.NewCertSigner(cert, key)
		c, err := ssh.Dial("tcp", h.address, &ssh.ClientConfig{User: user, HostKeyCallback: ssh.FixedHostKey(host.key), HostKeyAlgorithms: []string{ssh.KeyAlgoED25519}, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}})
		if err == nil {
			_ = c.Close()
		}
		return err
	}
	years := func(c *ssh.Certificate) { c.ValidBefore = ssh.CertTimeInfinity; c.CriticalOptions = nil }
	if err := try(loginUser, func(*ssh.Certificate) {}); err != nil {
		t.Fatal(err)
	}
	if err := try(loginUser, years); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{
		"another host": try(loginUser, func(c *ssh.Certificate) { c.ValidPrincipals = []string{"deploybot-relay-" + uuid.NewString()} }),
		"no principal": try(loginUser, func(c *ssh.Certificate) { c.ValidPrincipals = nil }),
		"past its end": try(loginUser, func(c *ssh.Certificate) { c.ValidBefore = uint64(time.Now().Add(-time.Second).Unix()) }),
		"for root":     try("root", func(c *ssh.Certificate) { c.ValidPrincipals = append(c.ValidPrincipals, "root") }),
	} {
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// The host set up for a relay elsewhere refuses this address, whatever the
	// certificate says.
	h.do(h.setup(ca.PublicKey(), host.ID, "203.0.113.9"))
	h.up()
	if err := try(loginUser, years); err == nil {
		t.Error("another address: accepted")
	}
}
