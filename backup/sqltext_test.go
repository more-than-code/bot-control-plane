package backup

import (
	"errors"
	"strings"
	"testing"
)

func TestSplitSQL(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		"select 1":                             "select:select 1",
		" ;; select 1 ; ;\n":                   "select:select 1",
		"select ';' ; values (1)":              "select:select ';'|values:values (1)",
		`select 'it''s;' ; select ";""x"`:      `select:select 'it''s;'|select:select ";""x"`,
		`select E'\';' ; select e'\\' ; show`:  `select:select E'\';'|select:select e'\\'|show:show`,
		`select 'a\' ; select 1`:               `select:select 'a\'|select:select 1`,
		`select E'a''\';b' ; select 1`:         `select:select E'a''\';b'|select:select 1`,
		"do $$ begin; end $$; select 1":        "do:do $$ begin; end $$|select:select 1",
		"do $a$ $$;$b$ $a$; select 1":          "do:do $a$ $$;$b$ $a$|select:select 1",
		"select a$b$;select 1":                 "select:select a$b$|select:select 1",
		"select $1;select 1":                   "select:select $1|select:select 1",
		"create rule r do (select 1;select 2)": "create:create rule r do (select 1;select 2)",
		"select 1 -- ; no\n; select 2":         "select:select 1 -- ; no|select:select 2",
		"/* a /* ; */ ; */ select 1;select 2":  "select:/* a /* ; */ ; */ select 1|select:select 2",
		"-- only a comment\n; /* and */":       "",
		"SeLeCt 1; \f\vWITH x":                 "select:SeLeCt 1|with:WITH x",
		"(select 1)":                           ":(select 1)",
		"/* open select 1":                     "",
		"select 'open ; select 1":              "select:select 'open ; select 1",
		"select $$open ; select 1":             "select:select $$open ; select 1",
	} {
		var got []string
		for _, p := range splitSQL(text) {
			got = append(got, p.Keyword+":"+p.SQL)
			if runes := []rune(text); !strings.HasPrefix(string(runes[p.Offset:]), p.SQL) {
				t.Errorf("%q: %q is not at %d", text, p.SQL, p.Offset)
			}
		}
		if g := strings.Join(got, "|"); g != want {
			t.Errorf("%q: got %q, want %q", text, g, want)
		}
	}
}

// forbidden never reach the server, in any kind of run.
var forbidden = []string{
	"begin", "start transaction", "commit", "commit and chain", "commit prepared 'x'", "end", "rollback", "rollback and chain",
	"abort", "abort and chain", "prepare transaction 'x'", "savepoint s", "release s", "set transaction read write",
	"set session characteristics as transaction read write", "set constraints all immediate", "set statement_timeout = 0",
	"set local role x", "reset all", "discard all", "listen x", "unlisten x", "notify x", "load 'x'", "lock t", "copy t to stdout",
	"copy t from program 'x'", "vacuum", "cluster", "checkpoint", "execute x", "declare c cursor for select 1", "import foreign schema x",
	"security label on table t is 'x'", "reassign owned by a to b",
}

// disguises hide the first keyword of a statement.
func disguises(sql string) []string {
	mixed := []byte(sql)
	for i := 0; i < len(mixed); i += 2 {
		mixed[i] = strings.ToUpper(string(mixed[i]))[0]
	}
	return []string{
		sql, strings.ToUpper(sql), string(mixed), "-- select 1\n" + sql, "--\r" + sql, "/* select */" + sql, "/* a /* b */ select */ " + sql,
		"/**/--/*\n" + sql, "\f" + sql, "\v\t\r\n" + sql, ";" + sql, "; ;/* ; */;" + sql, sql + ";", sql + "/**/",
		"select 1;" + sql, "select 1;;\f" + sql + ";select 2", "select ';'/*;*/;" + sql,
		"\u00a0" + sql, "\ufeff" + sql, "(" + sql + ")", "\x00" + sql,
	}
}

func TestForbiddenStatementsAreRefused(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{QueryRead, QueryTry, QueryChange} {
		for _, sql := range forbidden {
			for _, text := range disguises(sql) {
				_, err := CheckSQL(kind, text)
				if bad := (TextError{}); !errors.As(err, &bad) || bad.Reason != ReasonNotAllowed {
					t.Errorf("%s of %q: %v", kind, text, err)
				}
			}
		}
	}
	for _, sql := range changeKeywords {
		if _, err := CheckSQL(QueryRead, sql+" x"); err == nil {
			t.Errorf("a read takes %s", sql)
		}
		for _, kind := range []string{QueryTry, QueryChange} {
			if _, err := CheckSQL(kind, "/**/ "+strings.ToUpper(sql)+" x"); err != nil {
				t.Errorf("%s of %s: %v", kind, sql, err)
			}
		}
	}
}

func TestTextLimits(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]Reason{
		"": ReasonTextEmpty, " ;-- x": ReasonTextEmpty,
		strings.Repeat("select 1;", 20):                "",
		strings.Repeat("select 1;", 21):                ReasonTextMany,
		"select '" + strings.Repeat("é", 19_991) + "'": "",
		"select '" + strings.Repeat("é", 19_992) + "'": ReasonTextLong,
		"select '\xff'": ReasonNotAllowed,
		"select '\x00'": ReasonNotAllowed,
		"select$$x$$":   ReasonNotAllowed,
		"selectx":       ReasonNotAllowed,
		"\u017felect 1": ReasonNotAllowed, // a long s, which folds to s
	} {
		_, err := CheckSQL(QueryRead, text)
		var bad TextError
		if errors.As(err, &bad); bad.Reason != want {
			t.Errorf("%.20q: %q, want %q", text, bad.Reason, want)
		}
	}
}
