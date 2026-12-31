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

func turnOn() TurnOn {
	return TurnOn{
		V: 1, Act: ActTurnOn, Relay: uuid.MustParse("11111111-1111-4111-8111-111111111111"), Request: uuid.MustParse("22222222-2222-4222-8222-222222222222"),
		HostID: uuid.MustParse("33333333-3333-4333-8333-333333333333"), Host: "app-host-1", Address: "192.0.2.10:22", Nonce: strings.Repeat("a", NonceLen),
	}
}

// testdata/turn_on.json holds the same examples for the approval page.
func TestTurnOnExamples(t *testing.T) {
	other := turnOn()
	other.Host, other.Address = `é <重启> & "x"`, "[2001:db8::1]:2222"
	type example struct {
		Text      string `json:"text"`
		Challenge string `json:"challenge"`
	}
	var got, want []example
	for _, tm := range []TurnOn{turnOn(), other} {
		text, err := tm.Encode()
		if err != nil {
			t.Fatal(err)
		}
		if back, err := ParseTurnOn(text); err != nil || back != tm {
			t.Fatalf("ParseTurnOn = %+v, %v", back, err)
		}
		got = append(got, example{string(text), hex.EncodeToString(ChallengeTurnOn(text))})
	}
	data, err := os.ReadFile("testdata/turn_on.json")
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

func TestParseTurnOnRefuses(t *testing.T) {
	text, err := turnOn().Encode()
	if err != nil {
		t.Fatal(err)
	}
	session, err := terms().Encode()
	if err != nil {
		t.Fatal(err)
	}
	s := string(text)
	for name, bad := range map[string]string{
		"empty":           "",
		"a session":       string(session),
		"space":           strings.Replace(s, `,"host"`, `, "host"`, 1),
		"trailing":        s + " ",
		"second value":    s + "{}",
		"unknown field":   strings.Replace(s, `"v":1`, `"v":1,"minutes":30`, 1),
		"field twice":     strings.Replace(s, `"v":1`, `"v":1,"v":1`, 1),
		"other case":      strings.Replace(s, `"act"`, `"Act"`, 1),
		"other order":     strings.Replace(s, `"v":1,"act":"turn_on"`, `"act":"turn_on","v":1`, 1),
		"version":         strings.Replace(s, `"v":1`, `"v":2`, 1),
		"other act":       strings.Replace(s, `"turn_on"`, `"turn_off"`, 1),
		"no act":          strings.Replace(s, `"act":"turn_on",`, ``, 1),
		"no request":      strings.Replace(s, turnOn().Request.String(), uuid.Nil.String(), 1),
		"no name":         strings.Replace(s, `app-host-1`, ``, 1),
		"hidden in name":  strings.Replace(s, `app-host-1`, "app\u202e", 1),
		"name as address": strings.Replace(s, `192.0.2.10:22`, `host.example:22`, 1),
		"short nonce":     strings.Replace(s, turnOn().Nonce, `aaaa`, 1),
		"huge":            s + strings.Repeat(" ", maxTerms),
	} {
		if bad == s {
			t.Fatalf("%s: the case changes nothing", name)
		}
		if _, err := ParseTurnOn([]byte(bad)); !errors.Is(err, ErrTerms) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if _, err := ParseTerms(text); !errors.Is(err, ErrTerms) {
		t.Errorf("read as a session: %v", err)
	}
	if bytes.Equal(Challenge(text), ChallengeTurnOn(text)) {
		t.Error("both kinds are signed alike")
	}
}

func TestTurnOnMessages(t *testing.T) {
	id := uuid.New().String()
	for _, bad := range []string{
		`{"v":1,"type":"turn_on","session":"` + id + `"}`,
		`{"v":1,"type":"turn_on","open":{"terms":"","answer":{}}}`,
		`{"v":1,"type":"turned_on","session":"` + id + `"}`,
		`{"v":1,"type":"turned_on","host_id":"` + id + `"}`,
	} {
		if _, err := Decode([]byte(bad)); !errors.Is(err, ErrMessage) {
			t.Errorf("%s: err = %v", bad, err)
		}
	}
}
