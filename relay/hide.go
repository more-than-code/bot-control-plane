package relay

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Before an approved command's output leaves Deploybot's own server, every
// value of the settings files is taken out of it (docs/spec-ssh-own-server.md,
// "Taking the passwords out").

const (
	hiddenMark = "[HIDDEN]"
	// minHidden is the shortest value that is hidden: with shorter ones, such
	// as on or 443, the output could not be read.
	minHidden = 8
	keyLen    = 4 // bytes of a pattern that hider.at looks up
	// maxBreaks is how many line-break bytes in a row may stand inside a value,
	// as in the output of base64, which breaks its lines.
	maxBreaks = 2
)

var (
	// equalLine is NAME=value.
	equalLine = regexp.MustCompile(`^(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=(.*)$`)
	// colonLine is NAME: value, as in a YAML file or in JSON with one pair on
	// a line. A name in quotes may hold anything.
	colonLine = regexp.MustCompile(`^("[^"]*"|'[^']*'|[\w.-]+)\s*:(?:\s+(.*))?$`)
	// capitals is a name that no line of a longer value in base64 looks like.
	capitals = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
	// brackets is a line of JSON that holds nothing else.
	brackets = regexp.MustCompile(`^[{}\[\],\s]+$`)
	// quoted is a part in quotes.
	quoted = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|'[^']*'`)
	// escaped is what a shell takes a backslash away from in double quotes.
	escaped = regexp.MustCompile("\\\\([$\"\\\\`])")
	// urlPassword is the password of a URL as it stands there, also where the
	// URL is written so badly that it cannot be read.
	urlPassword = regexp.MustCompile(`://[^:@/\s]*:(\S+)@`)
	// innerPassword is a password inside a longer value, as in
	// "host=… password=…".
	innerPassword = regexp.MustCompile(`(?i)\b\w*(?:pass|pwd|secret|token|key)\w*\s*=\s*('[^']*'|"[^"]*"|[^\s;,&"']+)`)
	// pair is user:password, or host:port:database:user:password.
	pair = regexp.MustCompile(`^[^:/\s]+:(.+)$`)
	// another is a further setting on the same line.
	another = regexp.MustCompile(`[\s;]([A-Za-z_][A-Za-z0-9_]*)=("[^"]*"|'[^']*'|[^\s;]*)`)
	// passwordName is the name of a setting that is mostly a password.
	passwordName = regexp.MustCompile(`(?i)pass|pwd|secret|token|key`)
)

const quotes = `"'`

// lineNote is what check-own-server says about one line. It never holds the
// line's text; name is the setting's name.
type lineNote struct {
	line int
	text string
	name string
}

// settings is what was read in a settings file.
type settings struct {
	values []string   // what must be hidden
	unread []lineNote // lines in a form that may hide a password from this program
	short  []lineNote // passwords that are too short to be hidden
}

func (s *settings) add(values ...string) {
	for _, v := range values {
		if v = strings.TrimSpace(v); len(v) >= minHidden {
			s.values = append(s.values, v)
		}
	}
}

// addValue adds one value in every way it may be printed: with and without its
// quotes, line by line, and each password inside it.
func (s *settings) addValue(value string) {
	bare := strings.Trim(value, quotes)
	texts := []string{value, bare, escaped.ReplaceAllString(bare, "$1")}
	if whole, err := strconv.Unquote(value); err == nil {
		texts = append(texts, whole)
	}
	if before, _, found := strings.Cut(value, " #"); found { // a remark after the value
		texts = append(texts, strings.Trim(strings.TrimSpace(before), quotes))
	}
	for _, part := range quoted.FindAllString(value, -1) {
		texts = append(texts, part[1:len(part)-1])
	}
	for _, text := range texts {
		s.add(text)
		s.add(passwords(text)...)
		if login := decodedLogin(text); login != "" {
			s.add(login)
			s.add(passwords(login)...)
		}
		// A key on one line is mostly printed on several.
		for part := range strings.Lines(strings.NewReplacer(`\r`, "\n", `\n`, "\n").Replace(text)) {
			s.addWhole(strings.Trim(part, quotes+"\\ \r\n\t"))
		}
	}
}

// addWhole adds a line that has no name, also without the = at the end of
// base64.
func (s *settings) addWhole(line string) { s.add(line, strings.TrimRight(line, "=")) }

// addUnnamed adds every part of a line whose form is not known, or that is
// part of a longer value.
func (s *settings) addUnnamed(line string) {
	line = strings.TrimPrefix(line, "- ") // an entry of a list in YAML
	s.addWhole(line)
	s.addValue(line)
	for _, sep := range []string{"=", ": "} {
		if before, after, found := strings.Cut(line, sep); found {
			s.add(strings.Trim(before, quotes))
			s.addValue(strings.TrimSpace(after))
		}
	}
}

// openQuote is the quote that value starts with and does not end, or 0.
func openQuote(value string) byte {
	if value == "" || !strings.ContainsRune(quotes, rune(value[0])) || closes(value[1:], value[0]) >= 0 {
		return 0
	}
	return value[0]
}

// closes is where text ends the quote, or -1.
func closes(text string, quote byte) int {
	for i := 0; i < len(text); i++ {
		switch {
		case text[i] == '\\' && quote == '"':
			i++
		case text[i] == quote:
			return i
		}
	}
	return -1
}

// readSettings reads a settings file: NAME=value or NAME: value, one on a
// line, where a value in quotes may go on over several lines. What is commented
// out counts too. A line in another form is hidden whole and in its parts, and
// noted, because a password may stand in it in a way that is not found.
func readSettings(text string) settings {
	var s settings
	var quote byte // the value of an earlier line goes on
	number, opened := 0, 0
	for line := range strings.Lines(text) {
		number++
		line = strings.TrimSpace(line)
		if quote != 0 {
			s.addUnnamed(line)
			if closes(line, quote) >= 0 {
				quote = 0
			}
			continue
		}
		if note, isRemark := strings.CutPrefix(line, "#"); isRemark {
			note = strings.TrimSpace(strings.TrimLeft(note, "#"))
			if !strings.Contains(note, " ") || strings.Contains(note, "=") || colonLine.MatchString(note) {
				s.readLine(note)
			}
			continue
		}
		if line == "" || brackets.MatchString(line) {
			continue
		}
		name, value, problem := s.readLine(line)
		if quote = openQuote(value); quote != 0 {
			opened = number
			continue
		}
		if problem != "" {
			s.unread = append(s.unread, lineNote{line: number, text: problem})
		}
		if bare := strings.Trim(value, quotes+","); passwordName.MatchString(name) && bare != "" && len(bare) < minHidden {
			s.short = append(s.short, lineNote{line: number, name: name})
		}
	}
	if quote != 0 {
		s.unread = append(s.unread, lineNote{line: opened, text: "its quote does not end"})
	}
	return s
}

// readLine adds what must be hidden in a line that starts a setting. It
// returns the setting's name and value, and what is wrong with the line's form.
func (s *settings) readLine(line string) (name, value, problem string) {
	if m := equalLine.FindStringSubmatch(line); m != nil {
		name, value = m[1], strings.TrimSpace(m[2])
		if strings.Trim(value, "=") == "" {
			if !capitals.MatchString(name) {
				s.addWhole(line) // the end of a longer value in base64
			}
			return name, "", ""
		}
	} else if m := colonLine.FindStringSubmatch(line); m != nil {
		name, value = strings.Trim(m[1], quotes), strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(m[2]), ","))
	} else {
		s.addUnnamed(line)
		return "", "", "it is neither NAME=value nor NAME: value"
	}
	s.addValue(value)
	more := moreSettings(value)
	for _, v := range more {
		s.addValue(v)
	}
	if next := another.FindStringIndex(value); len(more) > 0 && next != nil { // and the first one's value alone
		s.addValue(strings.TrimRight(value[:next[0]], "; "))
	}
	switch {
	case len(more) > 0:
		problem = "it holds more than one setting"
	case name == "Environment":
		s.addUnnamed(strings.Trim(value, quotes))
		problem = "it holds settings inside a value"
	case strings.ContainsAny(value[:min(1, len(value))], "{[") && !brackets.MatchString(value),
		strings.ContainsAny(value[:min(1, len(value))], "|>"), textAfterQuote(value):
		s.addUnnamed(value)
		problem = "it holds more than one plain value"
	case strings.Count(value, "://") > 1 && strings.Contains(value, "@"):
		problem = "it holds more than one address"
	}
	return name, value, problem
}

// moreSettings returns the values of further settings on a line, which stand in
// value after the first one's. A value that starts with a name of its own is one
// value when all its names are written like "host=… password=…", and holds
// settings when one is in capitals, as in "A= B=…".
func moreSettings(value string) []string {
	value, _, _ = strings.Cut(value, " #") // a remark
	if value == "" || strings.ContainsRune(quotes, rune(value[0])) {
		return nil
	}
	var out []string
	several := !equalLine.MatchString(value)
	for _, m := range another.FindAllStringSubmatch(" "+value, -1) {
		if strings.Trim(m[2], "=") == "" && !several {
			continue // the end of a value in base64
		}
		out = append(out, strings.Trim(m[2], quotes))
		several = several || capitals.MatchString(m[1])
	}
	if !several {
		return nil
	}
	return out
}

// decodedLogin is the user:password that text holds in base64, as Docker's
// login file does, or "".
func decodedLogin(text string) string {
	plain, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(text, "="))
	if err != nil || !utf8.Valid(plain) || !bytes.ContainsRune(plain, ':') || bytes.ContainsFunc(plain, unicode.IsControl) {
		return ""
	}
	return string(plain)
}

// textAfterQuote says that something other than a remark follows a value in
// quotes.
func textAfterQuote(value string) bool {
	if value == "" || !strings.ContainsRune(quotes, rune(value[0])) {
		return false
	}
	end := closes(value[1:], value[0])
	if end < 0 {
		return false
	}
	rest := strings.TrimSpace(value[end+2:])
	return rest != "" && !strings.HasPrefix(rest, "#")
}

// passwords is the passwords inside a value.
func passwords(value string) []string {
	var out []string
	parts := []string{value}
	if strings.ContainsAny(value, ", ") {
		parts = append(parts, strings.FieldsFunc(value, func(c rune) bool { return c == ',' || c == ' ' })...)
	}
	for _, part := range parts {
		if u, err := url.Parse(part); err == nil && u.User != nil {
			password, ok := u.User.Password()
			if !ok {
				password = u.User.Username() // a token
			}
			out = append(out, password)
		}
		if m := urlPassword.FindStringSubmatch(part); m != nil {
			out = append(out, m[1])
			if plain, err := url.PathUnescape(m[1]); err == nil {
				out = append(out, plain)
			}
		}
		if m := pair.FindStringSubmatch(part); m != nil && !strings.Contains(part, "://") {
			out = append(out, m[1], m[1][strings.LastIndexByte(m[1], ':')+1:])
		}
	}
	for _, m := range innerPassword.FindAllStringSubmatch(value, -1) {
		out = append(out, strings.Trim(m[1], quotes))
	}
	return out
}

// forms are the ways a value is written that are hidden.
func forms(value string) []string {
	out := []string{value, url.QueryEscape(value), url.PathEscape(value)}
	for _, html := range []bool{true, false} {
		var b strings.Builder
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(html)
		if enc.Encode(value) == nil {
			out = append(out, strings.Trim(strings.TrimSuffix(b.String(), "\n"), `"`))
		}
	}
	// Inside a longer base64 text the value starts at one of three places in a
	// group of three bytes. Characters that also hold a bit of what stands
	// before or after it are left out.
	for before := range 3 {
		text := base64.RawStdEncoding.EncodeToString([]byte(strings.Repeat("\x00", before) + value))
		from, to := (before*8+5)/6, (before+len(value))*8/6
		out = append(out, text[from:to], strings.NewReplacer("+", "-", "/", "_").Replace(text[from:to]))
	}
	return out
}

// hider writes to w what is written to it, with every pattern replaced. Its
// memory is bounded by the longest pattern, however much goes through it.
type hider struct {
	w        io.Writer
	patterns map[string][]string // by their first keyLen bytes
	longest  int

	data    []byte // what is not decided yet
	covered []bool // for each byte of data, whether it is part of a value
	inside  bool   // the last byte that was passed on was part of a value
}

var noBreaks = strings.NewReplacer("\n", "", "\r", "")

func newHider(w io.Writer, values []string) *hider {
	h := &hider{w: w, patterns: map[string][]string{}}
	seen := map[string]bool{}
	for _, v := range values {
		for _, form := range forms(v) {
			form = noBreaks.Replace(form) // as pass looks at the output
			if len(form) < keyLen || seen[form] {
				continue
			}
			seen[form] = true
			h.patterns[form[:keyLen]] = append(h.patterns[form[:keyLen]], form)
			h.longest = max(h.longest, len(form))
		}
	}
	return h
}

func (h *hider) Write(p []byte) (int, error) {
	n := len(p)
	const step = 32 << 10
	for len(p) > 0 {
		k := min(step, len(p))
		h.data = append(h.data, p[:k]...)
		h.covered = append(h.covered, make([]bool, k)...)
		p = p[k:]
		if err := h.pass(false); err != nil {
			return 0, err
		}
	}
	return n, nil
}

// Close passes on the rest.
func (h *hider) Close() error { return h.pass(true) }

// pass finds the values in data and hands on every byte that can no longer be
// part of one: all but as many as the longest pattern.
func (h *hider) pass(last bool) error {
	// flat is data without its line breaks, and place says where each of its
	// bytes stands in data.
	flat, place := make([]byte, 0, len(h.data)), make([]int, 0, len(h.data))
	breaks := 0
	for i, c := range h.data {
		if c == '\n' || c == '\r' {
			if breaks++; breaks <= maxBreaks {
				continue
			}
		} else {
			breaks = 0
		}
		flat, place = append(flat, c), append(place, i)
	}
	for i := 0; i+keyLen <= len(flat); i++ {
		for _, pattern := range h.patterns[string(flat[i:i+keyLen])] {
			if len(flat)-i < len(pattern) || string(flat[i:i+len(pattern)]) != pattern {
				continue
			}
			for k := place[i]; k <= place[i+len(pattern)-1]; k++ {
				h.covered[k] = true
			}
		}
	}
	done := len(h.data)
	if !last {
		// A pattern that starts here may go on in what comes next.
		if open := len(flat) - h.longest; open < 0 {
			done = 0
		} else if open < len(place) {
			done = place[open]
		}
	}
	var out []byte
	for i := range done {
		switch {
		case !h.covered[i]:
			out = append(out, h.data[i])
		case !h.inside:
			out = append(out, hiddenMark...)
		}
		h.inside = h.covered[i]
	}
	h.data = append(h.data[:0], h.data[done:]...)
	h.covered = append(h.covered[:0], h.covered[done:]...)
	if len(out) == 0 {
		return nil
	}
	_, err := h.w.Write(out)
	return err
}

// hide returns text with every value replaced.
func hide(text []byte, values []string) []byte {
	var b bytes.Buffer
	h := newHider(&b, values)
	_, _ = h.Write(text) // a buffer takes everything
	_ = h.Close()
	return b.Bytes()
}
