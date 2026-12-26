package backup

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestParseJobRefuses(t *testing.T) {
	good := func() map[string]string { return newWorld(t, "postgres://u:p@db:5432/app", "public").env }
	if _, err := parseJob(func(k string) string { return good()[k] }); err != nil {
		t.Fatal(err)
	}
	oneKey := strings.SplitN(good()[EnvRecipients], ",", 2)[0] + "]"
	for name, c := range map[string]struct {
		key, value string
		want       Reason
	}{
		"mode":               {EnvMode, "restore", ReasonConfig},
		"no schemas":         {EnvSchemas, "[]", ReasonConfig},
		"system schema":      {EnvSchemas, `["pg_catalog"]`, ReasonConfig},
		"same schema twice":  {EnvSchemas, `["a","a"]`, ReasonConfig},
		"one key":            {EnvRecipients, oneKey, ReasonConfig},
		"the same key twice": {EnvRecipients, "[" + oneKey[1:len(oneKey)-1] + "," + oneKey[1:], ReasonConfig},
		"not a key":          {EnvRecipients, `["age1x","age1y"]`, ReasonConfig},
		"plain http":         {EnvDumpLink, "http://s3/x?sig=1", ReasonConfig},
		"unsigned":           {EnvDumpLink, "https://s3/x", ReasonConfig},
		"no time limit":      {EnvTimeoutSec, "0", ReasonConfig},
		"time limit too big": {EnvTimeoutSec, "1801", ReasonConfig},
		"no URL":             {EnvDatabaseURL, "", ReasonURL},
		"other scheme":       {EnvDatabaseURL, "mysql://u:p@db/app", ReasonURL},
		"no database":        {EnvDatabaseURL, "postgres://u:p@db", ReasonURL},
		"two hosts":          {EnvDatabaseURL, "postgres://u:p@a:1,b:2/app", ReasonURL},
		"key file":           {EnvDatabaseURL, "postgres://u:p@db/app?sslkey=/etc/x", ReasonURL},
		"marks of a backup":  {EnvMarks, MarksEmpty, ReasonConfig},
		"check without any":  {EnvMode, ModeCheck, ReasonConfig},
	} {
		env := good()
		env[c.key] = c.value
		var f failure
		if _, err := parseJob(func(k string) string { return env[k] }); !errors.As(err, &f) || f.reason != c.want {
			t.Errorf("%s: %v, want %s", name, err, c.want)
		}
	}
	env := good()
	env[EnvManifestLink] = env[EnvDumpLink]
	if _, err := parseJob(func(k string) string { return env[k] }); err == nil {
		t.Error("one link for both files was accepted")
	}
	w := newWorld(t, "postgres://u:p@db:5432/app", "public")
	sum := strings.Repeat("a", 64)
	w.reading(ModeRestore, "d", Result{Dump: &File{1, sum}, Manifest: &File{1, sum}}, w.project)
	for marks, good := range map[string]bool{"": true, MarksEmpty: true, sum: true, MarksTake: false, sum[1:]: false, strings.ToUpper(sum): false} {
		w.env[EnvMarks] = marks
		if _, err := parseJob(func(k string) string { return w.env[k] }); (err == nil) != good {
			t.Errorf("a restore with marks %q: %v", marks, err)
		}
	}
}

func TestParseTargetKeepsWhatLibpqNeeds(t *testing.T) {
	db, err := parseTarget("postgresql://us%40er:p%2Fw@[::1]/my%20db?sslmode=require&schema=public&pgbouncer=true")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"PGHOST=::1", "PGPORT=5432", "PGUSER=us@er", "PGPASSWORD=p/w", "PGDATABASE=my db", "PGSSLMODE=require", "PGCONNECT_TIMEOUT=15"}
	if !reflect.DeepEqual(db.env, want) {
		t.Fatalf("env %q", db.env)
	}
	if strings.Contains(db.url, "pgbouncer") || strings.Contains(db.url, "schema") {
		t.Fatal("another tool's setting is passed on")
	}
}

func TestParseTargetTLS(t *testing.T) {
	for query, want := range map[string]string{
		"sslmode=verify-full":                    "PGSSLMODE=verify-full PGSSLROOTCERT=system",
		"sslmode=verify-full&sslrootcert=system": "PGSSLMODE=verify-full PGSSLROOTCERT=system",
		"sslrootcert=system":                     "PGSSLMODE=verify-full PGSSLROOTCERT=system",
		"sslmode=verify-ca":                      "",
		"sslmode=require&sslrootcert=system":     "",
		"sslmode=verify-full&sslrootcert=/ca":    "",
	} {
		db, err := parseTarget("postgres://u:p@h/d?" + query)
		var got []string
		for _, kv := range db.env {
			if strings.HasPrefix(kv, "PGSSL") {
				got = append(got, kv)
			}
		}
		slices.Sort(got)
		if strings.Join(got, " ") != want || (err == nil) != (want != "") {
			t.Errorf("%s: %q, %v", query, got, err)
		}
	}
}

func TestResultLine(t *testing.T) {
	sum := strings.Repeat("a", 64)
	r := Result{OK: true, Dump: &File{1, sum}, Manifest: &File{2, sum}, Server: 180000, Tables: 3, Rows: 9, OtherTotal: 30}
	for range otherNames {
		r.Other = append(r.Other, strings.Repeat("é\"<", 15)) // a 60-byte name that JSON makes longer
	}
	line := r.line()
	if len(line) > maxLine {
		t.Fatalf("the line has %d bytes", len(line))
	}
	got, err := ParseResult([]string{"result {}", "step upload", line})
	if err != nil || got.Rows != 9 || got.OtherTotal != 30 || len(got.Other) == 0 {
		t.Fatalf("%+v, %v", got, err)
	}
	for _, bad := range []string{
		"", "step upload", "result {}", `result {"v":2,"ok":true}`, `result {"v":1,"ok":true}`, `result {"v":1,"ok":false,"reason":"x' OR 1"}`,
		`result {"v":1,"ok":false,"reason":"database","code":"<b>"}`, `result {"v":1,"ok":true,"mode":"check","marks":"<b>"}`,
		`result {"v":1,"ok":true,"dump":{"bytes":0,"sha256":"` + sum + `"},"manifest":{"bytes":1,"sha256":"` + sum + `"}}`,
	} {
		if _, err := ParseResult([]string{bad}); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
