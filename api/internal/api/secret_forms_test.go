package api

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// hideByHand is what hideForms does, one form at a time.
func hideByHand(s string, values []string) string {
	hidden := make([]bool, len(s))
	starts := make([]bool, len(s)+1) // a form starts here and none covers the byte before
	for i := range s {
		n := 0
		for _, v := range values {
			if strings.HasPrefix(s[i:], v) {
				n = max(n, len(v))
			}
		}
		if n > 0 && !hidden[i] {
			starts[i] = true
		}
		for j := i; j < i+n; j++ {
			hidden[j] = true
		}
	}
	var out strings.Builder
	for i := range s {
		if starts[i] {
			out.WriteString(redactedMarker)
		}
		if !hidden[i] {
			out.WriteByte(s[i])
		}
	}
	return out.String()
}

func formsOf(values []string) []secretForm {
	var out []secretForm
	for _, v := range values {
		out = append(out, secretForm{text: v})
	}
	return mergeSecretForms(out)
}

func TestHideForms(t *testing.T) {
	for _, c := range []struct {
		name, in, want string
		values         []string
	}{
		{"no forms", "a line", "a line", nil},
		{"empty", "", "", []string{"secret"}},
		{"whole", "secret", "[REDACTED]", []string{"secret"}},
		{"twice, side by side", "secretsecret.", "[REDACTED][REDACTED].", []string{"secret"}},
		{"the longer of two", "x secret-one y", "x [REDACTED] y", []string{"secret", "secret-one"}},
		{"the shorter when the longer does not match", "x secret-two y", "x [REDACTED]-two y", []string{"secret", "secret-one"}},
		{"a form after the shorter one in order", "secret~", "[REDACTED]~", []string{"secret", "secret-one", "secret-two"}},
		{"overlapping", "x abcdefghij y", "x [REDACTED] y", []string{"abcdefg", "defghij"}},
		{"one inside another", "x abcdefghij y", "x [REDACTED] y", []string{"abcdefghij", "cdefgh"}},
		{"bytes that are not UTF-8", "\xffsecret\xfe", "\xff[REDACTED]\xfe", []string{"secret"}},
	} {
		if got := hideForms(c.in, formsOf(c.values)); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// Short words of two letters give every kind of overlap and shared start.
func TestHideFormsLikeByHand(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	word := func(n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = "ab"[rnd.IntN(2)]
		}
		return string(b)
	}
	for range 5000 {
		var values []string
		for range 1 + rnd.IntN(12) {
			values = append(values, word(secretRedactMin+rnd.IntN(6)))
		}
		text := word(rnd.IntN(60))
		if got, want := hideForms(text, formsOf(values)), hideByHand(text, values); got != want {
			t.Fatalf("%q in %q: %q, want %q", values, text, got, want)
		}
		// maskSQL also hides the longest end that starts a form.
		want := hideByHand(text, values)
		cut := 0
		for _, v := range values {
			for n := secretRedactMin; n < len(v); n++ {
				if strings.HasSuffix(want, v[:n]) {
					cut = max(cut, n)
				}
			}
		}
		if cut > 0 {
			want = want[:len(want)-cut] + redactedMarker
		}
		if text == "" {
			continue
		}
		if got := maskSQL(text+"…", formsOf(values)); got != want+"…" {
			t.Fatalf("%q cut after %q: %q, want %q", values, text, got, want+"…")
		}
	}
}

// The start of a text that a cut left with the end of a form.
func TestMaskCutStart(t *testing.T) {
	rnd := rand.New(rand.NewPCG(3, 4))
	word := func(n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = "ab"[rnd.IntN(2)]
		}
		return string(b)
	}
	for range 5000 {
		var values []string
		for range 1 + rnd.IntN(8) {
			values = append(values, word(secretRedactMin+rnd.IntN(10)))
		}
		text := word(rnd.IntN(30))
		part := 0
		for _, v := range values {
			for n := secretRedactMin; n < len(v); n++ {
				if strings.HasPrefix(text, v[len(v)-n:]) {
					part = max(part, n)
				}
			}
		}
		want := hideByHand(text[part:], values)
		if part > 0 {
			want = redactedMarker + want
		}
		if got := maskCutStart(text, formsOf(values)); got != want {
			t.Fatalf("%q cut before %q: %q, want %q", values, text, got, want)
		}
	}
}

func TestSecretFormsAreBounded(t *testing.T) {
	line := func(i int) string { return fmt.Sprintf("%017d", i) }
	lines := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = line(i)
		}
		return out
	}
	// The same value again does not count.
	forms := secretForms(append(lines(secretValuesMax), line(0)))
	if got := redactExact("up "+line(secretValuesMax-1)+" ok", forms); got != "up [REDACTED] ok" {
		t.Errorf("at the limit: %q", got)
	}
	if got := redactExact("up ok", secretForms(lines(secretValuesMax+1))); got != "[REDACTED]" {
		t.Errorf("above the limit: %q", got)
	}
	var large []string
	for i := range secretBytesMax/secretPieceMax + 1 {
		large = append(large, line(i)+strings.Repeat("x", secretPieceMax-17))
	}
	if got := redactExact("up ok", secretForms(large[1:])); got != "up ok" {
		t.Errorf("at the limit in bytes: %q", got)
	}
	if got := redactExact("up ok", secretForms(large)); got != "[REDACTED]" {
		t.Errorf("above the limit in bytes: %q", got)
	}
}
