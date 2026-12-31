package wire

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func command() Command {
	return Command{
		V: 2, Act: ActCommand, Relay: uuid.MustParse("11111111-1111-4111-8111-111111111111"), Request: uuid.MustParse("22222222-2222-4222-8222-222222222222"),
		HostID: uuid.MustParse("33333333-3333-4333-8333-333333333333"), Host: "own-server", Address: "192.0.2.10:22", Reason: "See why <the disk> fills up",
		GrantID: uuid.MustParse("44444444-4444-4444-8444-444444444444"), Agent: "Claude", Code: "K7QM", Nonce: strings.Repeat("a", NonceLen),
		Command: "df -h", Seconds: 60, Ends: "2026-12-31T03:10:00Z",
	}
}

// testdata/command.json holds the same examples for the approval page.
func TestCommandExamples(t *testing.T) {
	other := command()
	other.Host, other.Address, other.Reason = `é <重启> & "x"`, "[2001:db8::1]:2222", "看磁盘 🚀"
	other.Command, other.Seconds, other.Internet = "for f in /var/log/*.log; do\n\techo \"$f\" 'a\\b' <&2 | tail -n 1\ndone # ~`{}", 900, true
	type example struct {
		Text      string `json:"text"`
		Challenge string `json:"challenge"`
	}
	var got, want []example
	for _, tm := range []Command{command(), other} {
		text, err := tm.Encode()
		if err != nil {
			t.Fatal(err)
		}
		if back, err := ParseCommand(text); err != nil || back != tm {
			t.Fatalf("ParseCommand = %+v, %v", back, err)
		}
		got = append(got, example{string(text), hex.EncodeToString(ChallengeCommand(text))})
	}
	data, err := os.ReadFile("testdata/command.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	if len(want) != len(got) || got[0] != want[0] || got[1] != want[1] {
		out, _ := json.MarshalIndent(got, "", "  ")
		t.Errorf("examples:\n got %s\nwant %+v", out, want)
	}
}

func TestParseCommandRefuses(t *testing.T) {
	text, err := command().Encode()
	if err != nil {
		t.Fatal(err)
	}
	s := string(text)
	swap := func(old, new string) string {
		out := strings.Replace(s, old, new, 1)
		if out == s {
			t.Fatalf("%q changes nothing", old)
		}
		return out
	}
	for name, bad := range map[string]string{
		"empty":             "",
		"space":             swap(`,"host"`, `, "host"`),
		"trailing":          s + "\n",
		"unknown field":     swap(`"v":2`, `"v":2,"minutes":30`),
		"field twice":       swap(`"seconds":60`, `"seconds":60,"seconds":60`),
		"no internet field": swap(`"internet":false,`, ``),
		"version":           swap(`"v":2`, `"v":1`),
		"act":               swap(`"act":"command"`, `"act":"turn_on"`),
		"no request":        swap(command().Request.String(), uuid.Nil.String()),
		"hidden in reason":  swap(`See why`, "See\u200b why"),
		"no command":        swap(`df -h`, ``),
		"blank command":     swap(`df -h`, ` \n\t`),
		"accent":            swap(`df -h`, `df -é`),
		"no-break space":    swap(`df -h`, "df\u00a0-h"),
		"carriage return":   swap(`df -h`, `df\r-h`),
		"escape":            swap(`df -h`, `df\u001b-h`),
		"delete":            swap(`df -h`, "df\u007f-h"),
		"long command":      swap(`df -h`, strings.Repeat("x", MaxOwnCommand+1)),
		"no time":           swap(`"seconds":60`, `"seconds":0`),
		"much time":         swap(`"seconds":60`, `"seconds":901`),
		"no end":            swap(`2026-12-31T03:10:00Z`, ``),
		"other zone":        swap(`03:10:00Z`, `03:10:00+00:00`),
		"part of a second":  swap(`03:10:00Z`, `03:10:00.5Z`),
		"huge":              s + strings.Repeat(" ", maxCommandTerms),
	} {
		if _, err := ParseCommand([]byte(bad)); !errors.Is(err, ErrTerms) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	// The longest that is allowed fits, however JSON writes it.
	long := command()
	long.Command, long.Reason, long.Host, long.Agent = strings.Repeat("\n\"", MaxOwnCommand/2-1)+"x", strings.Repeat("🚀", MaxReason), strings.Repeat("🚀", maxName), strings.Repeat("🚀", maxName)
	if most, err := long.Encode(); err != nil {
		t.Error(err)
	} else if _, err := ParseCommand(most); err != nil {
		t.Error(len(most), err)
	}
}

// An approval of one kind never counts as another.
func TestCommandIsItsOwnKind(t *testing.T) {
	own, _ := command().Encode()
	session, _ := terms().Encode()
	on, _ := turnOn().Encode()
	for name, text := range map[string][]byte{"session": session, "turn on": on} {
		if _, err := ParseCommand(text); !errors.Is(err, ErrTerms) {
			t.Errorf("%s read as a command: %v", name, err)
		}
	}
	if _, err := ParseTerms(own); !errors.Is(err, ErrTerms) {
		t.Errorf("read as a session: %v", err)
	}
	if _, err := ParseTurnOn(own); !errors.Is(err, ErrTerms) {
		t.Errorf("read as a turn on: %v", err)
	}
	if c := ChallengeCommand(own); bytes.Equal(c, Challenge(own)) || bytes.Equal(c, ChallengeTurnOn(own)) {
		t.Error("two kinds are signed alike")
	}
}

func TestPlainCommand(t *testing.T) {
	for c := range 256 {
		want := c >= 0x20 && c <= 0x7e || c == '\n' || c == '\t'
		if got := PlainCommand("x" + string([]byte{byte(c)})); got != want {
			t.Errorf("%s: %v", strconv.Quote(string(rune(c))), got)
		}
	}
}
