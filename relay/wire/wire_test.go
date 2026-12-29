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

func terms() Terms {
	return Terms{
		V: 1, Relay: uuid.MustParse("11111111-1111-4111-8111-111111111111"), Session: uuid.MustParse("22222222-2222-4222-8222-222222222222"),
		HostID: uuid.MustParse("33333333-3333-4333-8333-333333333333"), Host: "app-host-1", Address: "192.0.2.10:22", Minutes: 30,
		Reason: `Restart "web" & <look> at C:\logs, 重启`, GrantID: uuid.MustParse("44444444-4444-4444-8444-444444444444"), Agent: "Claude",
		Code: "K7QM", Nonce: strings.Repeat("a", NonceLen),
	}
}

// testdata/terms.json holds the same examples for the approval page.
func TestTermsExamples(t *testing.T) {
	ipv6 := terms()
	ipv6.Address, ipv6.Reason = "[2001:db8::1]:2222", "é 🚀 'x'"
	type example struct {
		Text      string `json:"text"`
		Challenge string `json:"challenge"`
	}
	var got []example
	for _, tm := range []Terms{terms(), ipv6} {
		text, err := tm.Encode()
		if err != nil {
			t.Fatal(err)
		}
		if back, err := ParseTerms(text); err != nil || back != tm {
			t.Fatalf("ParseTerms = %+v, %v", back, err)
		}
		got = append(got, example{string(text), hex.EncodeToString(Challenge(text))})
	}
	want, err := os.ReadFile("testdata/terms.json")
	if err != nil {
		t.Fatal(err)
	}
	var examples []example
	if err := json.Unmarshal(want, &examples); err != nil {
		t.Fatal(err)
	}
	if len(examples) != len(got) {
		t.Fatalf("%d examples, want %d", len(examples), len(got))
	}
	for i := range got {
		if got[i] != examples[i] {
			t.Errorf("example %d:\n got %+v\nwant %+v", i, got[i], examples[i])
		}
	}
}

func TestParseTermsRefuses(t *testing.T) {
	text, err := terms().Encode()
	if err != nil {
		t.Fatal(err)
	}
	s := string(text)
	for name, bad := range map[string]string{
		"empty":           "",
		"space":           strings.Replace(s, `,"host"`, `, "host"`, 1),
		"trailing":        s + " ",
		"second value":    s + "{}",
		"unknown field":   strings.Replace(s, `"v":1`, `"v":1,"x":1`, 1),
		"field twice":     strings.Replace(s, `"minutes":30`, `"minutes":15,"minutes":30`, 1),
		"other case":      strings.Replace(s, `"minutes"`, `"Minutes"`, 1),
		"other escape":    strings.Replace(s, `Claude`, `\u0043laude`, 1),
		"other order":     strings.Replace(strings.Replace(s, `"v":1,`, ``, 1), `"code"`, `"v":1,"code"`, 1),
		"version":         strings.Replace(s, `"v":1`, `"v":2`, 1),
		"too short":       strings.Replace(s, `"minutes":30`, `"minutes":14`, 1),
		"too long":        strings.Replace(s, `"minutes":30`, `"minutes":121`, 1),
		"number as float": strings.Replace(s, `"minutes":30`, `"minutes":3e1`, 1),
		"no reason":       strings.Replace(s, terms().Agent, ``, 1),
		"name as address": strings.Replace(s, `192.0.2.10:22`, `host.example:22`, 1),
		"no port":         strings.Replace(s, `192.0.2.10:22`, `192.0.2.10`, 1),
		"short nonce":     strings.Replace(s, terms().Nonce, `aaaa`, 1),
		"huge":            s + strings.Repeat(" ", maxTerms),
	} {
		if bad == s {
			t.Fatalf("%s: the case changes nothing", name)
		}
		if _, err := ParseTerms([]byte(bad)); !errors.Is(err, ErrTerms) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	for _, hidden := range []string{"a\u200bb", "a\u202eb", "a\nb", "a\tb", "a\u2028b", "a\x7fb", "a\ufe0fb", "a\xffb", strings.Repeat("a", MaxReason+1)} {
		tm := terms()
		tm.Reason = hidden
		if _, err := tm.Encode(); !errors.Is(err, ErrTerms) {
			t.Errorf("reason %q: err = %v", hidden, err)
		}
	}
}

func TestMessages(t *testing.T) {
	id := uuid.New()
	exit := 7
	data, err := Encode(Message{Type: TypeResult, Session: id, Result: &Result{Number: 2, Stdout: Output{Head: []byte("a\xff")}, Exit: &exit}})
	if err != nil {
		t.Fatal(err)
	}
	m, err := Decode(data)
	if err != nil || m.Session != id || m.Result.Number != 2 || *m.Result.Exit != 7 || string(m.Result.Stdout.Head) != "a\xff" {
		t.Fatalf("Decode = %+v, %v", m, err)
	}
	if _, err := Decode([]byte(`{"v":1,"type":"end","session":"` + id.String() + `","new":1}`)); err != nil {
		t.Errorf("a field from later: %v", err)
	}
	for name, bad := range map[string]string{
		"not JSON": `x`, "no version": `{"type":"end","session":"` + id.String() + `"}`, "other version": `{"v":2,"type":"end","session":"` + id.String() + `"}`,
		"unknown type": `{"v":1,"type":"x"}`, "no session": `{"v":1,"type":"end"}`, "no run": `{"v":1,"type":"run","session":"` + id.String() + `"}`,
		"hello without a relay": `{"v":1,"type":"hello","hello":{}}`,
	} {
		if _, err := Decode([]byte(bad)); !errors.Is(err, ErrMessage) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if _, err := Decode(make([]byte, MaxMessage+1)); !errors.Is(err, ErrMessage) {
		t.Errorf("too long: %v", err)
	}
}

// The largest result must fit in one message.
func TestLargestResultFits(t *testing.T) {
	full := Output{Head: bytes.Repeat([]byte{0xff}, KeepOutput), Tail: bytes.Repeat([]byte{0xff}, KeepOutput), Cut: 1 << 60}
	data, err := Encode(Message{Type: TypeResult, Session: uuid.New(), Result: &Result{Stdout: full, Stderr: full}})
	if err != nil || len(data) > MaxMessage {
		t.Fatalf("%d bytes, %v", len(data), err)
	}
}

func TestWriter(t *testing.T) {
	var all []byte
	for i := range 3*KeepOutput + 17 {
		all = append(all, byte(i%251))
	}
	for _, size := range []int{0, 1, KeepOutput, KeepOutput + 1, 2 * KeepOutput, 2*KeepOutput + 1, len(all)} {
		for _, step := range []int{1, 1000, KeepOutput, len(all)} {
			var w Writer
			for rest := all[:size]; len(rest) > 0; {
				k := min(step, len(rest))
				if n, err := w.Write(rest[:k]); n != k || err != nil {
					t.Fatal(n, err)
				}
				rest = rest[k:]
			}
			out := w.Output()
			head := min(size, KeepOutput)
			tail := min(size-head, KeepOutput)
			if !bytes.Equal(out.Head, all[:head]) || !bytes.Equal(out.Tail, all[size-tail:size]) || out.Cut != int64(size-head-tail) {
				t.Errorf("size %d, step %d: head %d, tail %d, cut %d", size, step, len(out.Head), len(out.Tail), out.Cut)
			}
		}
	}
}
