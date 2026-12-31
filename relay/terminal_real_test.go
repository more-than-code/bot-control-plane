//go:build realhost

package relay

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/relay/wire"
	"golang.org/x/crypto/ssh"
)

func TestRealTerminal(t *testing.T) {
	w, h := newRealWorld(t)
	w.start()
	w.boss.hello()

	s := w.openTerminal()
	s.write("echo $(id -un)-$PWD-$HOME-$(tty)\n")
	s.want(`[\r\n]root-/root-/root-/dev/pts/\d+\r`)
	w.boss.say(wire.Message{Type: wire.TypeSize, Session: s.id, Size: &wire.Size{Columns: 101, Rows: 37}})
	time.Sleep(time.Second)
	s.write("stty size; echo é重启\n")
	s.want(`[\r\n]37 101\r\né重启\r`)
	s.write("ls -d /etc/hostna\t\n")
	s.want(`[\r\n]/etc/hostname\r`)
	s.write("read -s x; echo got ${#x}\n")
	time.Sleep(300 * time.Millisecond)
	s.write("very-hidden\n")
	s.want(`got 11\r`)
	if strings.Contains(string(s.text), "very-hidden") {
		t.Errorf("%q", s.text)
	}
	s.write("sleep 98770\n")
	time.Sleep(300 * time.Millisecond)
	s.write("\x03")
	s.write("echo stopped $?\n")
	s.want(`stopped 130\r`)
	s.write("exit 3\n")
	s.ended(wire.ReasonExit)
	t.Log("after exit:", h.gone("98770", 10*time.Second))

	begin := func(mark string) *screen {
		t.Helper()
		s := w.openTerminal()
		s.write(family(mark) + "\n")
		s.until("the family", func() bool {
			out, _ := h.try("pgrep -fc '^sleep " + mark + "'")
			return strings.TrimSpace(out) == "3"
		})
		return s
	}
	s = begin("98771")
	w.boss.say(wire.Message{Type: wire.TypeEnd, Session: s.id})
	s.ended(wire.ReasonAsked)
	t.Log("after End now:", h.gone("98771", 10*time.Second))

	// script alone is killed.
	s = begin("98772")
	h.do("pkill -KILL -x script")
	s.ended(wire.ReasonExit)
	t.Log("after script was killed:", h.gone("98772", 10*time.Second))

	// The connection to the host is cut.
	s = begin("98773")
	h.do("pkill -KILL -u deploybot-relay")
	s.ended(wire.ReasonLost)
	t.Log("after a cut connection:", h.gone("98773", 10*time.Second))

	// A program that writes without end, and nobody reads.
	s = w.openTerminal()
	s.deaf = true
	s.write("yes 98774\n")
	s.until("a full screen", func() bool { return len(s.text) == wire.MaxWaiting })
	at := time.Now()
	w.boss.say(wire.Message{Type: wire.TypeEnd, Session: s.id})
	s.ended(wire.ReasonAsked)
	t.Log("End now under yes:", time.Since(at), h.gone("98774", 10*time.Second))

	// More input than the program reads.
	s = begin("98775")
	line := strings.Repeat("x", 1023) + "\n"
	for range wire.MaxWaiting / wire.MaxPiece {
		s.write(strings.Repeat(line, wire.MaxPiece/len(line)))
	}
	time.Sleep(time.Second)
	at = time.Now()
	w.boss.say(wire.Message{Type: wire.TypeEnd, Session: s.id})
	s.ended(wire.ReasonAsked)
	t.Log("End now under input:", time.Since(at), h.gone("98775", 10*time.Second))

	// Without script the terminal does not open.
	h.do("mv /usr/bin/script /usr/bin/script.away")
	t.Cleanup(func() { h.do("[ -e /usr/bin/script ] || mv /usr/bin/script.away /usr/bin/script") })
	w.failed(w.askTerminal(), wire.ReasonNoTerminal)
	h.do("mv /usr/bin/script.away /usr/bin/script")
	t.Log("without script:", h.gone("98776", 10*time.Second))

	s = begin("98778")
	w.boss.say(wire.Message{Type: wire.TypeHostOff, HostID: w.target.id})
	s.ended(wire.ReasonHostOff)
	t.Log("after Turn off:", h.gone("98778", 10*time.Second))
}

// TestRealTerminalSilent: the network goes silent and the host ends it by
// itself.
func TestRealTerminalSilent(t *testing.T) {
	w, h := newRealWorld(t)
	w.start()
	w.boss.hello()
	s := w.openTerminal()
	s.write(family("98777") + "\n")
	time.Sleep(time.Second)
	if out, err := exec.Command("docker", "network", "disconnect", "bridge", h.name).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	t.Log("after a silent network:", h.gone("98777", 45*time.Second))
	if out, err := exec.Command("docker", "network", "connect", "bridge", h.name).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	w.boss.say(wire.Message{Type: wire.TypeEnd, Session: s.id}) // the relay may not know yet
	for m := range w.boss.got {
		if m.Type == wire.TypeEnded {
			break
		}
	}
	h.up()
}

// TestRealTerminalEnd: at the end time the host stops the shell by itself.
func TestRealTerminalEnd(t *testing.T) {
	w, h := newRealWorld(t)
	google := w.cloud.google()
	l, failed := open(context.Background(), func(ctx context.Context) (ssh.Signer, error) { return google.ca(ctx) }, uuid.New(), &w.file.Hosts[0], h.from, time.Now().Add(6*time.Second))
	if failed != nil {
		t.Fatal(failed)
	}
	defer l.close()
	term, failed := l.terminal()
	if failed != nil {
		t.Fatal(failed)
	}
	term.start(uuid.New(), func(wire.Message) {})
	line := family("98779") + "\n"
	if refusal := term.take(wire.Message{Bytes: []byte(line)}); refusal != nil {
		t.Fatal("the input was refused")
	}
	time.Sleep(6 * time.Second)
	t.Log("after the end time:", h.gone("98779", 5*time.Second))
	select {
	case <-term.exit:
		// The relay looks at the clock and says time.
	case <-l.gone:
	case <-time.After(5 * time.Second):
		t.Error("nothing says that it ended")
	}
}
