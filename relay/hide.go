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
	// colonLine is NAME: value, as in a YAML file.
	colonLine = regexp.MustCompile(`^["']?[\w.-]+["']?\s*:\s+(.+)$`)
	// plainName is how a setting without a value is named. The last line of a
	// key in base64 may end in = too.
	plainName = regexp.MustCompile(`^(export\s+)?[A-Z][A-Z0-9_]*$`)
	// urlPassword is the password of a URL as it stands there, also where the
	// URL is written so badly that it cannot be read.
	urlPassword = regexp.MustCompile(`://[^:@/\s]*:(\S+)@`)
	// innerPassword is a password inside a longer value, as in
	// "host=… password=…".
	innerPassword = regexp.MustCompile(`(?i)\b\w*(?:pass|pwd|secret|token|key)\w*\s*=\s*('[^']*'|"[^"]*"|[^\s;,&"']+)`)
)

// settingsValues returns the values in a settings file: what stands after the
// = or the colon of a line, also of a line that is commented out, and otherwise
// the whole line, which is part of a longer value. A password inside a value is
// a value of its own.
func settingsValues(text string) []string {
	var out []string
	add := func(values ...string) {
		for _, v := range values {
			if len(v) >= minHidden {
				out = append(out, v)
			}
		}
	}
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if note, isNote := strings.CutPrefix(line, "#"); isNote {
			line = strings.TrimSpace(strings.TrimLeft(note, "#"))
			if strings.Contains(line, " ") && !strings.Contains(line, "=") && !colonLine.MatchString(line) {
				continue // a sentence
			}
		}
		for _, value := range lineValues(line) {
			bare := strings.Trim(value, quotes)
			add(value, bare)
			if whole, err := strconv.Unquote(value); err == nil {
				add(whole)
				// A key on one line is mostly printed on several.
				for part := range strings.Lines(whole) {
					add(strings.TrimSpace(part))
				}
			}
			if before, _, found := strings.Cut(value, " #"); found { // a remark after the value
				add(strings.Trim(strings.TrimSpace(before), quotes))
			}
			add(passwords(bare)...)
		}
	}
	return out
}

const quotes = `"'`

// lineValues is what may be the value of one line.
func lineValues(line string) []string {
	name, value, found := strings.Cut(line, "=")
	if m := colonLine.FindStringSubmatch(line); m != nil && !(found && plainName.MatchString(name)) {
		value := strings.TrimSpace(m[1])
		return []string{value, strings.TrimSuffix(value, ",")}
	}
	switch {
	case !found:
		return []string{line}
	case strings.Trim(value, "="+quotes+" ") == "" && !plainName.MatchString(strings.TrimSpace(name)):
		// The end of a longer value in base64: its = is no sign of a name.
		return []string{line, name}
	}
	return []string{strings.TrimSpace(value)}
}

// passwords is the passwords inside a value.
func passwords(value string) []string {
	var out []string
	if u, err := url.Parse(value); err == nil && u.User != nil {
		password, ok := u.User.Password()
		if !ok {
			password = u.User.Username() // a token
		}
		out = append(out, password)
	}
	if m := urlPassword.FindStringSubmatch(value); m != nil {
		out = append(out, m[1])
		if plain, err := url.PathUnescape(m[1]); err == nil {
			out = append(out, plain)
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
