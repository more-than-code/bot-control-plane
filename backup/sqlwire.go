package backup

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"slices"
	"time"
	"unicode/utf8"
)

// The kinds of a SQL run (docs/spec-sql-runs.md).
const (
	QueryRead   = "read"   // in a read-only transaction
	QueryTry    = "try"    // in a transaction that is always rolled back
	QueryChange = "change" // committed when every statement succeeded
	QueryTables = "tables" // the tables this login can read; it has no text
)

// Limits of a SQL run. Both sides check the ones about the answer.
const (
	StatementLimit = 30 * time.Second
	RunLimit       = 60 * time.Second // from the connection to the last statement
	LockLimit      = 5 * time.Second

	MaxAnswerRows  = 500
	MaxAnswerBytes = 256 << 10 // of columns and rows, or of tables, as JSON
	MaxValueChars  = 2000
	MaxTables      = 500
	// MaxAnswerBody caps the whole answer as it is sent.
	MaxAnswerBody = 300 << 10

	maxColumns = 1664 // Postgres's own limit
)

// Query is what the API gives to the one that shows a run's token.
type Query struct {
	V    int    `json:"v"`
	Kind string `json:"kind"`
	SQL  string `json:"sql,omitempty"`
	// RefusePrivileged stops the run before its first statement when the
	// login is privileged. The API sets it for an agent's run.
	RefusePrivileged bool `json:"refuse_privileged,omitempty"`
	// RefuseDeploybot stops the run before its first statement in the
	// database of a Deploybot when the login can read its accounts or
	// sign-ins. The API sets it for an agent's run.
	RefuseDeploybot bool `json:"refuse_deploybot,omitempty"`
}

// Reasons of an Answer, besides ReasonConnect, ReasonLogin, ReasonVersion,
// ReasonDatabase, ReasonTimeout (the run's limit), ReasonStopped,
// ReasonDeploybot (RefuseDeploybot; no statement was sent) and ReasonUnknown
// (the connection was lost at the commit).
const (
	ReasonTextEmpty        Reason = "empty"       // the text holds no statement
	ReasonTextLong         Reason = "too_long"    // over MaxSQLChars
	ReasonTextMany         Reason = "too_many"    // over MaxStatements
	ReasonNotAllowed       Reason = "not_allowed" // a statement's first keyword is not on the list; nothing was sent
	ReasonPrivileged       Reason = "privileged"  // RefusePrivileged; no statement was sent
	ReasonFailed           Reason = "failed"      // Postgres refused a statement, or the commit when Statement is 0
	ReasonStatementTimeout Reason = "statement_timeout"
	ReasonRowTooBig        Reason = "row_too_big" // one row is bigger than the program can hold
	ReasonLost             Reason = "lost"        // the connection broke before the end; nothing of it was committed
	// ReasonEnded means a statement ended the transaction. The run stopped
	// there; what ran before may be kept, also in a try.
	ReasonEnded Reason = "ended"
	// ReasonEncoding means a statement changed the client encoding, in which
	// the check of the text no longer holds. Nothing was kept.
	ReasonEncoding Reason = "encoding"
)

var answerReasons = map[Reason]bool{
	"": true, ReasonConnect: true, ReasonLogin: true, ReasonVersion: true, ReasonDatabase: true, ReasonTimeout: true,
	ReasonStopped: true, ReasonDeploybot: true, ReasonUnknown: true, ReasonTextEmpty: true, ReasonTextLong: true, ReasonTextMany: true,
	ReasonNotAllowed: true, ReasonPrivileged: true, ReasonFailed: true, ReasonStatementTimeout: true,
	ReasonRowTooBig: true, ReasonLost: true, ReasonEnded: true, ReasonEncoding: true,
}

// Answer is what a SQL run found. Without a Reason every statement succeeded.
type Answer struct {
	V      int    `json:"v"`
	Reason Reason `json:"reason,omitempty"`
	Code   string `json:"code,omitempty"` // SQLSTATE
	// Statement is the one Reason is about, from 1.
	Statement int `json:"statement,omitempty"`
	// Message is Postgres's own text for ReasonFailed. It can quote a row.
	Message string `json:"message,omitempty"`
	// Position is where in the whole text the error is, in characters from 1.
	Position int `json:"position,omitempty"`
	// Privileged says that the login can reach outside the database: a
	// superuser, or one that may run programs or read and write files on the
	// database server.
	Privileged bool `json:"privileged,omitempty"`
	// Unguarded says that a try ran without the trigger that makes a commit
	// fail, because the login may not create it.
	Unguarded  bool        `json:"unguarded,omitempty"`
	Kept       bool        `json:"kept,omitempty"` // a change was committed
	Statements []Statement `json:"statements,omitempty"`
	Tables     []SQLTable  `json:"tables,omitempty"`
	TablesCut  bool        `json:"tables_cut,omitempty"`
}

// Statement is the result of one statement that succeeded.
type Statement struct {
	Columns []string `json:"columns,omitempty"` // empty when it returns no rows
	// Rows hold values as Postgres prints them, null for NULL. A value that
	// was cut is MaxValueChars long and has an ellipsis after that, so it is
	// the only one longer than MaxValueChars.
	Rows [][]*string `json:"rows,omitempty"`
	Cut  bool        `json:"cut,omitempty"` // it returned more rows than these
	// Affected is the count Postgres reports. Nil when the statement has
	// none, or when it was stopped after enough rows.
	Affected *int64 `json:"affected,omitempty"`
	MS       int64  `json:"ms"`
}

// SQLTable is a table or view that the login can read.
type SQLTable struct {
	Schema  string   `json:"schema"`
	Name    string   `json:"name"`
	Columns []string `json:"columns"`
}

// ErrAnswer means an answer is not one the program could have sent.
var ErrAnswer = errors.New("backup: not a valid answer")

// ParseAnswer reads the answer to q. It comes from a host, so its shape and
// every limit are checked here again.
func ParseAnswer(body []byte, q Query) (Answer, error) {
	if len(body) > MaxAnswerBody {
		return Answer{}, ErrAnswer
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	var a Answer
	if dec.Decode(&a) != nil || dec.Decode(&struct{}{}) != io.EOF || !a.valid(q) {
		return Answer{}, ErrAnswer
	}
	return a, nil
}

func (a Answer) valid(q Query) bool {
	count := 0
	if q.Kind != QueryTables {
		pieces, err := CheckSQL(q.Kind, q.SQL)
		if bad := (TextError{}); errors.As(err, &bad) {
			// A text that cannot run has this one answer.
			return reflect.DeepEqual(a, Answer{V: resultVersion, Reason: bad.Reason, Statement: bad.Statement})
		}
		count = len(pieces)
	}
	switch a.Reason {
	case ReasonTextEmpty, ReasonTextLong, ReasonTextMany, ReasonNotAllowed:
		return false
	}
	// The run stopped at the statement after the last good one, or, with no
	// number, before the first or after the last.
	if a.Statement != 0 && (a.Statement != len(a.Statements)+1 || a.Statement > count) ||
		a.Statement == 0 && len(a.Statements) != 0 && len(a.Statements) != count {
		return false
	}
	switch {
	case a.V != resultVersion, !answerReasons[a.Reason], !validCode(a.Code),
		len(a.Statements) > count,
		a.Position < 0, a.Position > MaxSQLChars+1, !shown(a.Message),
		a.Reason != ReasonFailed && (a.Message != "" || a.Position != 0),
		a.Reason == "" && (a.Code != "" || a.Statement != 0 || len(a.Statements) != count),
		a.Unguarded && q.Kind != QueryTry,
		a.Kept != (q.Kind == QueryChange && a.Reason == ""),
		q.RefusePrivileged && a.Privileged && a.Reason != ReasonPrivileged,
		a.Reason == ReasonDeploybot && !q.RefuseDeploybot,
		(a.Reason == ReasonPrivileged || a.Reason == ReasonDeploybot) && len(a.Statements)+len(a.Tables) > 0,
		q.Kind != QueryTables && (a.Tables != nil || a.TablesCut):
		return false
	}
	rows, size := 0, 0
	for _, s := range a.Statements {
		if len(s.Columns) > maxColumns || s.MS < 0 || s.MS > 10*RunLimit.Milliseconds() || s.Affected != nil && *s.Affected < 0 {
			return false
		}
		rows += len(s.Rows)
		size += jsonSize(s.Columns)
		if !allShown(s.Columns) {
			return false
		}
		for _, row := range s.Rows {
			if len(row) != len(s.Columns) {
				return false
			}
			for _, v := range row {
				if v != nil && !shown(*v) {
					return false
				}
			}
			size += jsonSize(row)
		}
	}
	for _, t := range a.Tables {
		if !shown(t.Schema) || !shown(t.Name) || !allShown(t.Columns) {
			return false
		}
		size += jsonSize(t)
	}
	return rows <= MaxAnswerRows && size <= MaxAnswerBytes && len(a.Tables) <= MaxTables
}

// shown says whether a value is within what cutValue leaves.
func shown(s string) bool {
	n := utf8.RuneCountInString(s)
	return n <= MaxValueChars || n == MaxValueChars+1 && s[len(s)-len(cutMark):] == cutMark
}

func allShown(names []string) bool {
	return !slices.ContainsFunc(names, func(n string) bool { return !shown(n) })
}

const cutMark = "…"

// jsonSize is how much of the answer v takes, with the comma after it.
func jsonSize(v any) int {
	b, err := encode(v)
	if err != nil {
		return MaxAnswerBytes + 1
	}
	return len(b)
}

// encode is json.Marshal without its longer form of <, > and &, and with a
// line end.
func encode(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	err := enc.Encode(v)
	return buf.Bytes(), err
}
