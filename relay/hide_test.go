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
	got := readSettings(`# Settings of the API
DATABASE_URL=postgres://app:db-pass%2Fword@127.0.0.1:5432/app?sslmode=disable
ON=true
export QUOTED="quoted value"
ESCAPED="with \"marks\" in it"
REMARKED=remarked-value # a note
#OLD=commented-out-value
KEY="-----BEGIN KEY-----
bGluZSB0d28gb2YgYSBrZXk
-----END KEY-----"
`).values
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
BARE_KEY=-----BEGIN KEY-----\nYmFyZS1maXJzdA\r\nYmFyZS1zZWNvbmQ=\n-----END KEY-----
SINGLE_KEY='-----BEGIN KEY-----\nc2luZ2xlLWZpcnN0\nc2luZ2xl=bWlkZGxl\n-----END KEY-----'
DOLLAR_KEY="-----BEGIN KEY-----\nZG9sbGFyLWZpcnN0\nwith\$dollar\n-----END KEY-----"
LONG="first-part-of-it
YWFhYWFhYWE=YmJiYmJiYmI
lowername=also-in-the-value
"
USERS=joe:joes-password,ann:anns-password
PGPASS=127.0.0.1:5432:app:user:pgpass-password
URLS=https://a:first-url-pw@a.example,https://b:second-url-pw@b.example
"auths": {
  "https://index.example.com/v1/": {
    "auth": "am9lOmRvY2tlci1sb2dpbg=="
  }
}
{"one": "line-json-one", "two": "line-json-two"}
- yaml-list-item
Environment="A=systemd-value"
FIRST=first-of-line SECOND=second-of-line; THIRD='third of line'
FOURTH= FIFTH=fifth-of-line
SIXTH=SEVENTH=seventh-of-line EIGHTH=eighth-of-line
PADDED=QUJDREVGR0hJ==
plain-text-password-9
#OLD_KEY=old-value-one
#b2xkLWtleS1saW5l
# This sentence is a remark and stays readable
EMPTY_SETTING=
`
	values := readSettings(file).values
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
		"\\n without quotes":                  "YmFyZS1maXJzdA\nYmFyZS1zZWNvbmQ=",
		"\\n in single quotes":                "c2luZ2xlLWZpcnN0",
		"a = in the middle, on one line":      "c2luZ2xl=bWlkZGxl",
		"\\n beside \\$":                      "ZG9sbGFyLWZpcnN0",
		"\\$ as a shell reads it":             "with$dollar",
		"a = in the middle":                   "YWFhYWFhYWE=YmJiYmJiYmI",
		"only what is before it":              "YWFhYWFhYWE",
		"like a name inside a value":          "lowername=also-in-the-value",
		"the first of two users":              "joes-password",
		"the second":                          "anns-password",
		"host:port:database:user:password":    "pgpass-password",
		"the first of two URLs":               "first-url-pw",
		"the second URL":                      "second-url-pw",
		"a login of Docker":                   "am9lOmRvY2tlci1sb2dpbg==",
		"the same login, decoded":             "joe:docker-login",
		"its password":                        "docker-login",
		"the first of three on a line":        "first-of-line",
		"the second of three":                 "second-of-line",
		"the third":                           "third of line",
		"after an empty one":                  "fifth-of-line",
		"after a name":                        "seventh-of-line",
		"after that":                          "eighth-of-line",
		"JSON on one line":                    "line-json-one",
		"JSON on one line, the second":        "line-json-two",
		"a list in YAML":                      "yaml-list-item",
		"systemd":                             "systemd-value",
		"a line without a name":               "plain-text-password-9",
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

// check-own-server names each line that it cannot be sure about, never its text.
func TestSettingsNotes(t *testing.T) {
	good := readSettings(`# A remark
export A=1
b = two words
KEY="-----BEGIN KEY-----
abc=def
-----END KEY-----" # a remark
DSN="host=127.0.0.1 password=inner-pass-1"
DSN2=host=127.0.0.1 user=app
NOTE=two words # old: A=b
ORIGINS=https://a.example,https://b.example
C='x' # a remark
name.with-dots: value
{
  "https://index.example.com/v1/": {
    "auth": "am9l",
    "list": []
  },
}
EMPTY=
PADDED=QUJDREVGR0hJ==
parent:
`)
	if len(good.unread) != 0 {
		t.Errorf("noted without a reason: %+v", good.unread)
	}
	for line, text := range map[string]string{
		"JSON on one line": `{"auths": {"a": {"auth": "x"}}}`, "two pairs": `"a": "b", "c": "d"`, "an object as a value": `"a": {"b": "c"}`,
		"a list": "- item", "pgpass": "127.0.0.1:5432:app:user:password", "systemd": `Environment="A=b"`, "a block": "key: |",
		"two settings": "A=1 B=2", "an empty first one": "A= P=b", "a name as the first value": "A=B=1 P=b", "a later one in capitals": "A=host=x P=b", "two with a semicolon": "A=1; B=2",
		"two addresses": "URLS=https://a:b@c.example,https://d:e@f.example", "an odd name": "a.b=c", "text": "some words", "an open quote": `A="b`,
	} {
		notes := readSettings("OK=1\n" + text + "\n").unread
		if len(notes) != 1 || notes[0].line != 2 || strings.Contains(notes[0].text, text) {
			t.Errorf("%s: %+v", line, notes)
		}
	}
	short := readSettings("PORT=443\nDB_PASSWORD=\"short\"\nAPI_TOKEN=long-enough-1\nEMPTY_KEY=\n").short
	if len(short) != 1 || short[0].line != 2 || short[0].name != "DB_PASSWORD" {
		t.Errorf("%+v", short)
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
