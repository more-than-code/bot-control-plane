package backup

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// Limits of one SQL run's text.
const (
	MaxSQLChars   = 20_000
	MaxStatements = 20
)

// Piece is one statement of a run's text.
type Piece struct {
	SQL     string
	Keyword string // its first keyword, in lower case; empty when it does not start with a word
	Offset  int    // characters of the whole text before SQL
}

// TextError says why a run's text is refused before anything is sent.
type TextError struct {
	Reason    Reason // empty, too_long, too_many or not_allowed
	Statement int    // the refused statement, from 1, for not_allowed
	Keyword   string // its first keyword
}

func (e TextError) Error() string {
	return fmt.Sprintf("sql text: %s (statement %d %q)", e.Reason, e.Statement, e.Keyword)
}

var (
	readKeywords = []string{"select", "with", "values", "table", "show", "explain"}
	// changeKeywords run besides readKeywords in a try and a change. None
	// ends a transaction, changes a setting or reads and writes the client's
	// connection. A keyword that is not here is refused: that is what keeps
	// a try from being kept.
	changeKeywords = []string{
		"insert", "update", "delete", "merge", "truncate", "create", "alter", "drop", "comment",
		"grant", "revoke", "refresh", "reindex", "analyze", "do", "call",
	}
)

// CheckSQL splits a run's text into its statements and refuses one that may
// not run in this kind of run. The program sends each piece alone, through the
// extended protocol, in which Postgres takes one command only. So a wrong
// split is a syntax error, never a second command that was not checked.
func CheckSQL(kind, text string) ([]Piece, error) {
	if utf8.RuneCountInString(text) > MaxSQLChars {
		return nil, TextError{Reason: ReasonTextLong}
	}
	pieces := splitSQL(text)
	switch {
	case len(pieces) == 0:
		return nil, TextError{Reason: ReasonTextEmpty}
	case len(pieces) > MaxStatements:
		return nil, TextError{Reason: ReasonTextMany}
	}
	for i, p := range pieces {
		allowed := slices.Contains(readKeywords, p.Keyword) ||
			(kind == QueryTry || kind == QueryChange) && slices.Contains(changeKeywords, p.Keyword)
		// Postgres takes no zero byte, and text that is not UTF-8 could read
		// differently there.
		if !allowed || !utf8.ValidString(p.SQL) || strings.ContainsRune(p.SQL, 0) {
			return nil, TextError{Reason: ReasonNotAllowed, Statement: i + 1, Keyword: p.Keyword}
		}
	}
	return pieces, nil
}

// splitSQL cuts the text at each semicolon outside quotes, comments and
// brackets. Pieces without anything but white space and comments are dropped.
func splitSQL(text string) []Piece {
	var pieces []Piece
	start, depth := 0, 0
	add := func(end int) {
		sql := text[start:end]
		if body := skipBlank(sql); body < len(sql) {
			lead := len(sql) - len(strings.TrimLeft(sql, sqlSpace))
			pieces = append(pieces, Piece{
				SQL:     strings.TrimRight(sql[lead:], sqlSpace),
				Keyword: lowerASCII(sql[body : body+wordLen(sql[body:])]),
				Offset:  utf8.RuneCountInString(text[:start+lead]),
			})
		}
	}
	for i := 0; i < len(text); {
		switch c := text[i]; {
		case c == ';' && depth == 0:
			add(i)
			i++
			start = i
		case c == '(':
			depth++
			i++
		case c == ')':
			depth = max(depth-1, 0)
			i++
		case c == '\'' || c == '"':
			i += quotedLen(text[i:], false)
		case c == '$':
			i += dollarLen(text[i:])
		case commentLen(text[i:]) > 0:
			i += commentLen(text[i:])
		case wordLen(text[i:]) > 0:
			n := wordLen(text[i:])
			escaped := n == 1 && (c == 'e' || c == 'E') && strings.HasPrefix(text[i+1:], "'")
			i += n
			if escaped {
				i += quotedLen(text[i:], true)
			}
		default:
			i++
		}
	}
	add(len(text))
	return pieces
}

// lowerASCII folds only the letters that Postgres folds in a keyword.
func lowerASCII(s string) string {
	return strings.Map(func(c rune) rune {
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		return c
	}, s)
}

// sqlSpace is Postgres's own white space (space in scan.l).
const sqlSpace = " \t\n\r\f\v"

// skipBlank counts the bytes of white space and comments at the start.
func skipBlank(s string) int {
	i := 0
	for i < len(s) {
		if strings.IndexByte(sqlSpace, s[i]) >= 0 {
			i++
		} else if n := commentLen(s[i:]); n > 0 {
			i += n
		} else {
			break
		}
	}
	return i
}

// commentLen is the length of the comment at the start, 0 when there is none.
// Block comments nest, as in Postgres. One that never ends takes the rest.
func commentLen(s string) int {
	if strings.HasPrefix(s, "--") {
		if end := strings.IndexAny(s, "\n\r"); end >= 0 {
			return end
		}
		return len(s)
	}
	if !strings.HasPrefix(s, "/*") {
		return 0
	}
	depth, i := 1, 2
	for i < len(s) && depth > 0 {
		switch {
		case strings.HasPrefix(s[i:], "/*"):
			depth++
			i += 2
		case strings.HasPrefix(s[i:], "*/"):
			depth--
			i += 2
		default:
			i++
		}
	}
	return i
}

// wordLen is the length of the keyword or name at the start. A byte over 127
// belongs to a name, as in Postgres, so no letter that only looks like
// another makes a keyword.
func wordLen(s string) int {
	i := 0
	for i < len(s) {
		c := s[i]
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c >= 0x80
		if !letter && (i == 0 || c != '$' && (c < '0' || c > '9')) {
			break
		}
		i++
	}
	return i
}

// quotedLen is the length of the quoted text at the start. A doubled quote
// reads as two quoted texts, which ends at the same place.
func quotedLen(s string, backslash bool) int {
	for i := 1; i < len(s); i++ {
		switch {
		case s[i] == '\\' && backslash:
			i++
		case s[i] == s[0]:
			if backslash && strings.HasPrefix(s[i+1:], "'") {
				i++ // a doubled quote: the escapes go on
				continue
			}
			return i + 1
		}
	}
	return len(s)
}

// dollarLen is the length of the dollar-quoted text at the start, or 1 for a
// dollar sign that starts none.
func dollarLen(s string) int {
	tag := 1 + wordLen(s[1:])
	if i := strings.IndexByte(s[1:tag], '$'); i >= 0 {
		tag = 1 + i // wordLen takes the closing dollar sign for a part of the name
	}
	if tag >= len(s) || s[tag] != '$' {
		return 1
	}
	quote := s[:tag+1]
	if end := strings.Index(s[len(quote):], quote); end >= 0 {
		return end + 2*len(quote)
	}
	return len(s)
}
