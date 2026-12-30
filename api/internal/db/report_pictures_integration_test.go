package db

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

// Sent pictures in My reports (api-v1 v1.136, migration 0084).

const (
	picturesMigration     = "0084_report_pictures.sql"
	picturesMigrationDown = "0084_report_pictures.down.sql"
)

// dropPicturesSchema undoes 0084, which references the tables of 0071.
func dropPicturesSchema(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	dropSealedSchema(t, ctx, conn) // 0086 grants a column of it
	down, err := migrations.FS.ReadFile(picturesMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{string(down), `DELETE FROM app.schema_migrations WHERE name = '` + picturesMigration + `'`} {
		if _, err := conn.PgConn().Exec(ctx, sql).ReadAll(); err != nil {
			t.Fatalf("0084 down: %v", err)
		}
	}
}

func ownerConn(t *testing.T, ctx context.Context) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(ctx, os.Getenv("DEPLOYBOT_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal("connect failed")
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	return conn
}

func TestPicturesMigrationText(t *testing.T) {
	if !numberedSQL(picturesMigration) || numberedSQL(picturesMigrationDown) {
		t.Fatal("0084 numbering")
	}
	body, err := migrations.FS.ReadFile(picturesMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	// Two tables, the function, its revoke, the trigger, two revokes and the grant.
	if stmts := splitSQL(string(body)); len(stmts) != 8 {
		t.Fatalf("0084 splits into %d statements, want 8", len(stmts))
	}
}

// TestPicturesMigration runs 0084 up, down and up again on a test database.
func TestPicturesMigration(t *testing.T) {
	ctx, d, _ := reportStores(t)
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	t.Cleanup(func() {
		if err := Migrate(context.Background(), url); err != nil {
			t.Errorf("restore 0084: %v", err)
		}
	})
	applied := func(want bool) {
		t.Helper()
		var got int
		if err := d.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM information_schema.tables WHERE table_schema = 'app' AND table_name IN ('report_pictures', 'files_to_delete'))
 + (SELECT count(*) FROM pg_proc WHERE proname = 'report_picture_deleted')`).Scan(&got); err != nil || (got == 3) != want || (got == 0) == want {
			t.Fatalf("0084 applied %v: %d, %v", want, got, err)
		}
	}
	applied(true)
	assertTablePrivs(t, d, ctx, "report_pictures", true, true, false, true, []string{"file_key"})
	assertTablePrivs(t, d, ctx, "files_to_delete", true, true, false, true, nil)
	dropPicturesSchema(t, ctx, ownerConn(t, ctx))
	applied(false)
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("up again: %v", err)
	}
	applied(true)
}

func TestParityReportPictures(t *testing.T) { runParity(t, reportPictures) }

func TestReportPicturesAsAPIRole(t *testing.T) {
	ctx, owner, api := reportStores(t)
	if _, err := owner.pool.Exec(ctx, `DELETE FROM app.report_pictures; DELETE FROM app.files_to_delete`); err != nil {
		t.Fatal(err)
	}
	p := parity{t: t, st: api, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: newTag()}
	reportPictures(p)

	// An account that is deleted takes its pictures along, and their files are
	// listed: the API's role cannot delete a user, the owner of the tables can.
	gone := p.user("gone")
	p.report(gone.ID, "r", "", p.at)
	kept := p.pictures(1, 10)
	if err := api.SaveReportPictures(ctx, gone.ID, "r", "", kept, manyPictures, p.at); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.pool.Exec(ctx, `DELETE FROM app.reports WHERE user_id = $1::uuid`, gone.ID.String()); err != nil {
		t.Fatal(err)
	}
	if files := p.filesToDelete(time.Now().Add(time.Minute)); !files[kept[0].ID] {
		t.Fatal("the file of a deleted account is not listed")
	}
}

var manyPictures = store.ReportPictureLimits{Person: 1 << 40, All: 1 << 40}

func (p parity) pictures(n, size int) []store.NewReportPicture {
	out := make([]store.NewReportPicture, n)
	for i := range out {
		out[i] = store.NewReportPicture{ID: uuid.New(), Size: size, FileKey: "key-" + uuid.NewString()}
	}
	return out
}

func (p parity) filesToDelete(now time.Time) map[uuid.UUID]bool {
	p.t.Helper()
	files, err := p.st.FilesToDelete(p.ctx, now, 1000)
	if err != nil {
		p.t.Fatal(err)
	}
	out := map[uuid.UUID]bool{}
	for _, id := range files {
		out[id] = true
	}
	return out
}

func reportPictures(p parity) {
	t := p.t
	mine, theirs := p.user("mine"), p.user("theirs")
	save := func(user uuid.UUID, report, addition string, pictures []store.NewReportPicture, limits store.ReportPictureLimits, want error) {
		t.Helper()
		if err := p.st.SaveReportPictures(p.ctx, user, report, addition, pictures, limits, p.at); !errors.Is(err, want) {
			t.Fatalf("%v, want %v", err, want)
		}
	}
	ids := func(pictures []store.NewReportPicture) (out []uuid.UUID) {
		for _, x := range pictures {
			out = append(out, x.ID)
		}
		return out
	}
	p.report(mine.ID, "one", "", p.at)
	p.report(mine.ID, "two", "", p.at.Add(-time.Minute))
	p.report(theirs.ID, "one", "", p.at) // the same id from two people
	addition := p.addition(mine.ID, "one", "more", p.at.Add(time.Minute))

	first, added, other := p.pictures(3, 100), p.pictures(2, 100), p.pictures(1, 100)
	save(mine.ID, "one", "", first, manyPictures, nil)
	save(mine.ID, "one", addition, added, manyPictures, nil)
	save(theirs.ID, "one", "", other, manyPictures, nil)
	save(mine.ID, "one", "", p.pictures(1, 1), manyPictures, store.ErrPicturesKept)       // a retry
	save(mine.ID, "one", addition, p.pictures(1, 1), manyPictures, store.ErrPicturesKept) // and of an addition
	save(mine.ID, "one", "none", p.pictures(1, 1), manyPictures, store.ErrPicturesKept)
	save(mine.ID, "none", "", p.pictures(1, 1), manyPictures, store.ErrPicturesKept)
	save(theirs.ID, "two", "", p.pictures(1, 1), manyPictures, store.ErrPicturesKept)

	list, _, err := p.st.ListReports(p.ctx, mine.ID, 10, nil)
	if err != nil || len(list) != 2 || !reflect.DeepEqual(list[0].Pictures, ids(first)) || len(list[0].Additions) != 1 ||
		!reflect.DeepEqual(list[0].Additions[0].Pictures, ids(added)) || len(list[1].Pictures) != 0 {
		t.Fatalf("%+v %v", list, err)
	}
	if list, _, err = p.st.ListReports(p.ctx, theirs.ID, 10, nil); err != nil || len(list) != 1 || !reflect.DeepEqual(list[0].Pictures, ids(other)) {
		t.Fatalf("%+v %v", list, err)
	}

	key := func(user uuid.UUID, report string, id uuid.UUID, want string) {
		t.Helper()
		got, err := p.st.ReportPictureKey(p.ctx, user, report, id)
		if got != want || (want == "") != errors.Is(err, store.ErrNotFound) {
			t.Fatalf("key %q %v, want %q", got, err, want)
		}
	}
	key(mine.ID, "one", first[1].ID, first[1].FileKey)
	key(mine.ID, "one", added[0].ID, added[0].FileKey)
	key(mine.ID, "two", first[1].ID, "")
	key(theirs.ID, "one", first[1].ID, "")
	key(mine.ID, "one", uuid.New(), "")

	// The person has 500 bytes. A limit counts what is there and what is new.
	save(mine.ID, "two", "", p.pictures(2, 100), store.ReportPictureLimits{Person: 699, All: 1 << 40}, store.ErrPicturesPersonFull)
	save(mine.ID, "two", "", p.pictures(2, 100), store.ReportPictureLimits{Person: 700, All: 699}, store.ErrPicturesFull)
	key(mine.ID, "one", first[0].ID, first[0].FileKey)

	// Two at once: only one of them fits.
	p.report(mine.ID, "three", "", p.at.Add(-time.Hour))
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, report := range []string{"two", "three"} {
		wg.Go(func() {
			errs[i] = p.st.SaveReportPictures(p.ctx, mine.ID, report, "", p.pictures(1, 100), store.ReportPictureLimits{Person: 600, All: 1 << 40}, p.at)
		})
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs...), store.ErrPicturesPersonFull) {
		t.Fatalf("two at once: %v", errs)
	}

	// A picture whose upload failed is gone at once, its file not before since.
	since := p.at.Add(time.Hour)
	if err := p.st.DropReportPicture(p.ctx, first[2].ID, since); err != nil {
		t.Fatal(err)
	}
	key(mine.ID, "one", first[2].ID, "")
	if p.filesToDelete(since.Add(-time.Second))[first[2].ID] || !p.filesToDelete(since)[first[2].ID] {
		t.Fatal("the file of a dropped picture is listed at the wrong time")
	}

	// A deleted report: none of its pictures opens, and their files are listed.
	switch st := p.st.(type) {
	case *DB:
		err = eraseReport(p.ctx, st.FeedbackReports(), mine.ID.String(), "one")
	case *memstore.Mem:
		err = eraseReport(p.ctx, st.FeedbackReports(), mine.ID.String(), "one")
	}
	if err != nil {
		t.Fatal(err)
	}
	soon := time.Now().UTC().Add(time.Minute)
	files := p.filesToDelete(soon)
	for _, x := range append(append([]store.NewReportPicture{}, first[:2]...), added...) {
		key(mine.ID, "one", x.ID, "")
		if !files[x.ID] {
			t.Fatal("a deleted report's file is not listed")
		}
	}
	if files[other[0].ID] || files[first[2].ID] {
		t.Fatal("too many files listed")
	}
	key(theirs.ID, "one", other[0].ID, other[0].FileKey)
	save(mine.ID, "one", "", p.pictures(1, 1), manyPictures, store.ErrPicturesKept)
	if some, err := p.st.FilesToDelete(p.ctx, soon, 2); err != nil || len(some) != 2 {
		t.Fatalf("%v %v", some, err)
	}
	if err := p.st.FilesDeleted(p.ctx, ids(first[:2])); err != nil {
		t.Fatal(err)
	}
	if files = p.filesToDelete(soon); files[first[0].ID] || files[first[1].ID] || !files[added[0].ID] {
		t.Fatal("the list after two files were deleted")
	}
}
