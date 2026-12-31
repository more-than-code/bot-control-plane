package relay

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"math/rand/v2"
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestSettingsValues(t *testing.T) {
	got := settingsValues(`# Settings of the API
DATABASE_URL=postgres://app:db-pass%2Fword@127.0.0.1:5432/app?sslmode=disable
ON=true
export QUOTED="quoted value"
ESCAPED="with \"marks\" in it"
REMARKED=remarked-value # a note
#OLD=commented-out-value
KEY="-----BEGIN KEY-----
bGluZSB0d28gb2YgYSBrZXk
-----END KEY-----"
`)
	for _, want := range []string{
		"postgres://app:db-pass%2Fword@127.0.0.1:5432/app?sslmode=disable", "db-pass/word", "quoted value", `with "marks" in it`,
		"remarked-value", "commented-out-value", "bGluZSB0d28gb2YgYSBrZXk",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("%q is missing in %q", want, got)
		}
	}
	if slices.Contains(got, "true") {
		t.Error("a short word is hidden")
	}
}

// Every value of a settings file, in the ways it is written there, is gone from
// an output that shows it.
func TestHideSettings(t *testing.T) {
	const file = `KEY_ON_ONE_LINE="-----BEGIN KEY-----\nZmlyc3QtbGluZQ\nc2Vjb25kLWxpbmU=\n-----END KEY-----\n"
KEY="-----BEGIN KEY-----
b25lLWxpbmUtb2Yta2V5
bGFzdC1saW5lLXR3bw==
bGFzdC1saW5lLW9uZWE=
-----END KEY-----"
LOWER=postgres://app:p%2fword%3dx@127.0.0.1/app
BROKEN=postgres://app:slash/in-it@127.0.0.1/app
TOKEN_URL=https://only-a-token@example.com/1
DSN="host=127.0.0.1 user=app password=inner-pass-1 sslmode=disable"
DSN2=Server=db;Password='inner pass 2';Timeout=30
yaml_name: "colon-value-1"
"json_name": "colon=value-2",
#OLD_KEY=old-value-one
#b2xkLWtleS1saW5l
# This sentence is a remark and stays readable
EMPTY_SETTING=
`
	values := settingsValues(file)
	for name, text := range map[string]string{
		"key on one line, printed on several": "-----BEGIN KEY-----\nZmlyc3QtbGluZQ\nc2Vjb25kLWxpbmU=\n-----END KEY-----\n",
		"the same with carriage returns":      "Zmlyc3QtbGluZQ\r\nc2Vjb25kLWxpbmU=\r\n",
		"one of its lines":                    "c2Vjb25kLWxpbmU=",
		"a line with two =":                   "bGFzdC1saW5lLXR3bw==",
		"a line with one =":                   "bGFzdC1saW5lLW9uZWE=",
		"without the =":                       "bGFzdC1saW5lLXR3bw",
		"a middle line":                       "b25lLWxpbmUtb2Yta2V5",
		"password of a URL, as it stands":     "p%2fword%3dx",
		"decoded":                             "p/word=x",
		"in a URL that cannot be read":        "slash/in-it",
		"a token before the host":             "only-a-token",
		"password=":                           "inner-pass-1",
		"Password= in quotes":                 "inner pass 2",
		"after a colon":                       "colon-value-1",
		"after a colon with a =":              "colon=value-2",
		"commented out":                       "old-value-one",
		"a commented line of a key":           "b2xkLWtleS1saW5l",
	} {
		got := strings.TrimSpace(string(hide([]byte("a "+text+" b"), values)))
		if left := strings.NewReplacer(hiddenMark, "", "\r", "", "\n", "", "=", "").Replace(got); strings.TrimSpace(left) != "a  b" {
			t.Errorf("%s: %q", name, got)
		}
	}
	const open = "This sentence is a remark; EMPTY_SETTING= Timeout=30 sslmode=disable 127.0.0.1"
	if got := string(hide([]byte(open), values)); got != open {
		t.Errorf("hidden without a reason: %q", got)
	}
}

func TestHide(t *testing.T) {
	const secret = `p"ss/w+rd <&> 9ü~`
	values := []string{secret, "second-value", "value-and-more"}
	js, _ := json.Marshal(secret)
	for name, text := range map[string]string{
		"plain": secret, "json": string(js), "url": url.QueryEscape(secret), "path": url.PathEscape(secret),
		"broken line": secret[:5] + "\n" + secret[5:], "other": "second-value",
	} {
		want := "a [HIDDEN] b"
		if name == "json" {
			want = `a "[HIDDEN]" b`
		}
		if got := string(hide([]byte("a "+text+" b"), values)); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
	// In base64, wherever it starts, in both alphabets and with its lines
	// broken as the program base64 does.
	for before := range 7 {
		plain := strings.Repeat("x", before) + secret + strings.Repeat("y", 90)
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding, base64.RawStdEncoding} {
			text := enc.EncodeToString([]byte(plain))
			for _, width := range []int{len(text), 76, 11} {
				var lines strings.Builder
				for part := range slices.Chunk([]byte(text), width) {
					lines.Write(part)
					lines.WriteString("\r\n")
				}
				got := string(hide([]byte(lines.String()), values))
				// What is left must not hold more than the characters at the
				// two ends, which hold part of a neighbour too.
				from, to := (before*8+5)/6, (before+len(secret))*8/6
				if !strings.Contains(got, hiddenMark) || strings.Contains(strings.NewReplacer("\r\n", "").Replace(got), text[from:from+6]) || strings.Contains(got, text[to-6:to]) {
					t.Fatalf("offset %d, width %d: %q", before, width, got)
				}
			}
		}
	}
	// Two values that overlap: nothing of either is left.
	if got := string(hide([]byte("[second-value-and-more]"), values)); got != "["+hiddenMark+"]" {
		t.Error(got)
	}
	if got := string(hide([]byte("no value\n\n\n\n\nhere"), values)); got != "no value\n\n\n\n\nhere" {
		t.Errorf("%q", got)
	}
	if got := string(hide([]byte("nothing to hide"), nil)); got != "nothing to hide" {
		t.Errorf("%q", got)
	}
}

// However the output is cut into writes, the result is the same.
func TestHideInParts(t *testing.T) {
	values := []string{"first-secret-value", "secret-value-second"}
	text := strings.Repeat("a first-secret-value-second b\n\n\nfirst-secret\n-value c first-secret-valu ", 2000)
	want := hide([]byte(text), values)
	if bytes.Contains(want, []byte("secret-value")) || !bytes.Contains(want, []byte("first-secret-valu ")) {
		t.Fatalf("%.200s", want)
	}
	random := rand.New(rand.NewPCG(1, 2))
	for range 20 {
		var b bytes.Buffer
		h := newHider(&b, values)
		for rest := []byte(text); len(rest) > 0; {
			k := min(len(rest), 1+random.IntN(1+random.IntN(5000)))
			if n, err := h.Write(rest[:k]); n != k || err != nil {
				t.Fatal(n, err)
			}
			rest = rest[k:]
		}
		if err := h.Close(); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(b.Bytes(), want) {
			t.Fatal("cut into parts, the output differs")
		}
	}
}

// A stream of line breaks does not stay in memory.
func TestHideKeepsLittle(t *testing.T) {
	var b bytes.Buffer
	h := newHider(&b, []string{"first-secret-value"})
	for _, text := range []string{"\n", "first-secret-valu", "\n\nf"} {
		for range 200 {
			_, _ = h.Write(bytes.Repeat([]byte(text), 1000))
			if len(h.data) > 1000 {
				t.Fatalf("%q: %d bytes are kept", text, len(h.data))
			}
		}
	}
}
