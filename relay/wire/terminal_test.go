package wire

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func terminal() Terminal {
	return Terminal{
		V: 1, Act: ActTerminal, Relay: uuid.MustParse("11111111-1111-4111-8111-111111111111"), Session: uuid.MustParse("22222222-2222-4222-8222-222222222222"),
		HostID: uuid.MustParse("33333333-3333-4333-8333-333333333333"), Host: "app-host-1", Address: "192.0.2.10:22", Minutes: 30, Nonce: strings.Repeat("a", NonceLen),
	}
}

// testdata/terminal.json holds the same examples for the approval page.
func TestTerminalExamples(t *testing.T) {
	other := terminal()
	other.Host, other.Address, other.Minutes = `é <重启> & "x"`, "[2001:db8::1]:2222", 120
	type example struct {
		Text      string `json:"text"`
		Challenge string `json:"challenge"`
	}
	var got, want []example
	for _, tm := range []Terminal{terminal(), other} {
		text, err := tm.Encode()
		if err != nil {
			t.Fatal(err)
		}
		if back, err := ParseTerminal(text); err != nil || back != tm {
			t.Fatalf("ParseTerminal = %+v, %v", back, err)
		}
		got = append(got, example{string(text), hex.EncodeToString(ChallengeTerminal(text))})
	}
	data, err := os.ReadFile("testdata/terminal.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	if len(want) != len(got) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("examples:\n got %+v\nwant %+v", got, want)
	}
}

func TestParseTerminalRefuses(t *testing.T) {
	text, err := terminal().Encode()
	if err != nil {
		t.Fatal(err)
	}
	s := string(text)
	for name, bad := range map[string]string{
		"empty":           "",
		"space":           strings.Replace(s, `,"host"`, `, "host"`, 1),
		"trailing":        s + " ",
		"second value":    s + "{}",
		"unknown field":   strings.Replace(s, `"v":1`, `"v":1,"reason":"x"`, 1),
		"field twice":     strings.Replace(s, `"v":1`, `"v":1,"v":1`, 1),
		"other case":      strings.Replace(s, `"act"`, `"Act"`, 1),
		"other order":     strings.Replace(s, `"v":1,"act":"terminal"`, `"act":"terminal","v":1`, 1),
		"version":         strings.Replace(s, `"v":1`, `"v":2`, 1),
		"other act":       strings.Replace(s, `"terminal"`, `"turn_on"`, 1),
		"no act":          strings.Replace(s, `"act":"terminal",`, ``, 1),
		"no session":      strings.Replace(s, terminal().Session.String(), uuid.Nil.String(), 1),
		"no name":         strings.Replace(s, `app-host-1`, ``, 1),
		"hidden in name":  strings.Replace(s, `app-host-1`, "app\u202e", 1),
		"name as address": strings.Replace(s, `192.0.2.10:22`, `host.example:22`, 1),
		"too short":       strings.Replace(s, `"minutes":30`, `"minutes":14`, 1),
		"too long":        strings.Replace(s, `"minutes":30`, `"minutes":121`, 1),
		"short nonce":     strings.Replace(s, terminal().Nonce, `aaaa`, 1),
		"huge":            s + strings.Repeat(" ", maxTerms),
	} {
		if bad == s {
			t.Fatalf("%s: the case changes nothing", name)
		}
		if _, err := ParseTerminal([]byte(bad)); !errors.Is(err, ErrTerms) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

// TestKindsApart: no approval counts as one of another kind.
func TestKindsApart(t *testing.T) {
	kinds := map[string]struct {
		terms     interface{ Encode() ([]byte, error) }
		parse     func([]byte) error
		challenge func([]byte) []byte
	}{
		"session":  {terms(), func(b []byte) error { _, err := ParseTerms(b); return err }, Challenge},
		"turn on":  {turnOn(), func(b []byte) error { _, err := ParseTurnOn(b); return err }, ChallengeTurnOn},
		"command":  {command(), func(b []byte) error { _, err := ParseCommand(b); return err }, ChallengeCommand},
		"terminal": {terminal(), func(b []byte) error { _, err := ParseTerminal(b); return err }, ChallengeTerminal},
	}
	for name, kind := range kinds {
		text, err := kind.terms.Encode()
		if err != nil {
			t.Fatal(err)
		}
		for other, as := range kinds {
			if err := as.parse(text); (err == nil) != (name == other) {
				t.Errorf("%s read as %s: %v", name, other, err)
			}
			if name != other && bytes.Equal(kind.challenge(text), as.challenge(text)) {
				t.Errorf("%s is signed as %s", name, other)
			}
		}
	}
}

func TestTerminalMessages(t *testing.T) {
	id := uuid.New()
	for _, bad := range []Message{
		{Type: TypeTerminal, Session: id},
		{Type: TypeInput, Session: id},
		{Type: TypeInput, Bytes: []byte("x")},
		{Type: TypeInput, Session: id, At: -1, Bytes: []byte("x")},
		{Type: TypeInput, Session: id, At: maxPlace + 1, Bytes: []byte("x")},
		{Type: TypeInput, Session: id, Bytes: make([]byte, MaxPiece+1)},
		{Type: TypeScreen, Session: id},
		{Type: TypeSeen},
		{Type: TypeTyped},
		{Type: TypeSize, Session: id},
		{Type: TypeSize, Session: id, Size: &Size{Columns: 80, Rows: 1}},
		{Type: TypeSize, Session: id, Size: &Size{Columns: 501, Rows: 24}},
	} {
		data, err := Encode(bad)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Decode(data); !errors.Is(err, ErrMessage) {
			t.Errorf("%s: err = %v", data[:min(len(data), 200)], err)
		}
	}
	data, _ := Encode(Message{Type: TypeInput, Session: id, At: 7, Bytes: make([]byte, MaxPiece)})
	if m, err := Decode(data); err != nil || m.At != 7 || len(m.Bytes) != MaxPiece {
		t.Error(m.At, err)
	}
}
