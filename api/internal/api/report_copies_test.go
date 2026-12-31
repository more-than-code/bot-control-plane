package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/storage"
)

// Sent pictures in My reports (api-v1 v1.136, docs/spec-report-picture-copies.md).

// memFiles is a bucket. down is every call's answer; blind is a storage that
// answers done and does nothing.
type memFiles struct {
	mu    sync.Mutex
	files map[string][]byte
	down  error
	blind bool
	hold  chan struct{} // when set, a Get waits for it
}

func (f *memFiles) Put(_ context.Context, key string, body io.Reader, size int64, o storage.PutOptions) error {
	raw, err := io.ReadAll(body)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down != nil {
		return f.down
	}
	if err != nil || int64(len(raw)) != size || o.ContentType != "application/octet-stream" || !storage.ValidKey(key) || !strings.HasPrefix(key, "report-pictures/") {
		return errors.New("bad put")
	}
	if f.files == nil {
		f.files = map[string][]byte{}
	}
	f.files[strings.TrimPrefix(key, "report-pictures/")] = raw
	return nil
}

func (f *memFiles) Get(ctx context.Context, key string, limit int64) ([]byte, error) {
	if f.hold != nil {
		select {
		case <-f.hold:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	raw, ok := f.files[strings.TrimPrefix(key, "report-pictures/")]
	switch {
	case f.down != nil:
		return nil, f.down
	case !ok || f.blind:
		return nil, storage.ErrNotFound
	case int64(len(raw)) > limit:
		return nil, storage.ErrTooLarge
	}
	return raw, nil
}

func (f *memFiles) Delete(_ context.Context, keys ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down != nil {
		return f.down
	}
	for _, key := range keys {
		if !f.blind {
			delete(f.files, strings.TrimPrefix(key, "report-pictures/"))
		}
	}
	return nil
}

func (f *memFiles) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

func (f *memFiles) names() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for name := range f.files {
		out = append(out, name)
	}
	return out
}

// testJPEG is a small copy with a comment, as a client of its own may send.
func testJPEG(t *testing.T, side int) (sent, plain []byte) {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, side, 30)), nil); err != nil {
		t.Fatal(err)
	}
	const place = "GPS -41.29,174.78"
	return append(append([]byte("\xff\xd8\xff\xfe\x00"+string(rune(2+len(place)))+place), b.Bytes()[2:]...), place...), b.Bytes()
}

type copyWorld struct {
	*reportWorld
	files *memFiles
	logs  *bytes.Buffer
}

func newCopyWorld(t *testing.T, limits store.ReportPictureLimits) *copyWorld {
	t.Helper()
	w := &copyWorld{reportWorld: newReportWorld(t), files: &memFiles{}, logs: &bytes.Buffer{}}
	w.connect(t)
	c, err := NewReportCopies(ReportCopiesOptions{Files: w.files, SealKey: testSealKey, Limits: limits,
		Log: slog.New(slog.NewTextHandler(w.logs, nil)), Now: func() time.Time { return w.at }}, w.mem)
	if err != nil {
		t.Fatal(err)
	}
	w.srv.ReportCopies = c
	return w
}

var roomy = store.ReportPictureLimits{Person: 50 << 20, All: 1 << 30}

// picture reads one, and says how it was answered.
func (w *copyWorld) picture(t *testing.T, tok, report, id string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, w.http.URL+"/v1/reports/"+report+"/pictures/"+id, nil)
	if err != nil {
		t.Fatal(err)
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	res, err := w.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res, body
}

func (w *copyWorld) refused(t *testing.T, tok, report, id string, status int, code string) {
	t.Helper()
	res, body := w.picture(t, tok, report, id)
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil || res.StatusCode != status || env.Code != code {
		t.Fatalf("%d %s, want %d %s", res.StatusCode, body, status, code)
	}
}

type listedPictures struct {
	ID        string
	Pictures  []struct{ ID string }
	Additions []struct {
		Note     string
		Pictures []struct{ ID string }
	}
}

func (w *copyWorld) list(t *testing.T, tok string) []listedPictures {
	t.Helper()
	raw, err := json.Marshal(w.call(t, tok, http.MethodGet, "/v1/reports", "", 200, "ok")["items"])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "null") {
		t.Fatalf("a null in %s", raw)
	}
	var out []listedPictures
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func (w *copyWorld) send(t *testing.T, tok string, copies ...[]byte) (id string) {
	t.Helper()
	id = uuid.NewString()
	parts := []formPart{{"report", []byte(reportJSON(id, "a", "b"))}}
	for range copies {
		parts = append(parts, formPart{"picture", testPNG(t)})
	}
	for _, c := range copies {
		parts = append(parts, formPart{"copy", c})
	}
	w.form(t, tok, "/v1/reports", 201, "ok", parts...)
	return id
}

func TestReportCopies(t *testing.T) {
	w := newCopyWorld(t, roomy)
	ctx := t.Context()
	mira := w.user("mira@ex.com", "Mira")
	tok := w.token(mira.ID)
	first, plain := testJPEG(t, 40)
	second, plainSecond := testJPEG(t, 41)

	// Before the first check nothing is kept, and the person is not told that it is.
	if got := fmt.Sprint(w.call(t, tok, http.MethodGet, "/v1/me", "", 200, "ok")["reports"]); got != "map[available:true]" {
		t.Fatal(got)
	}
	w.send(t, tok, first)
	if items := w.list(t, tok); len(items) != 1 || len(items[0].Pictures) != 0 || len(w.files.names()) != 0 {
		t.Fatalf("kept before the check: %+v", items)
	}
	w.srv.ReportCopies.round(ctx)
	if got := fmt.Sprint(w.call(t, tok, http.MethodGet, "/v1/me", "", 200, "ok")["reports"]); got != "map[available:true pictures:true]" || len(w.files.names()) != 0 {
		t.Fatalf("%s, %v left by the check", got, w.files.names())
	}

	w.at = w.at.Add(time.Minute)
	report := w.send(t, tok, first, second)
	addition := uuid.NewString()
	w.form(t, tok, "/v1/reports/"+report+"/additions", 201, "ok", formPart{"addition", []byte(`{"addition_id":"` + addition + `"}`)},
		formPart{"picture", testPNG(t)}, formPart{"copy", second})
	posts := w.dd.Posts()
	if len(posts[len(posts)-1].Pictures) != 1 || len(posts[len(posts)-2].Pictures) != 2 {
		t.Fatal("a copy went to Defect Drainer")
	}
	items := w.list(t, tok)
	if len(items) != 2 || items[0].ID != report || len(items[0].Pictures) != 2 || len(items[0].Additions) != 1 || len(items[0].Additions[0].Pictures) != 1 {
		t.Fatalf("%+v", items)
	}
	one, two := items[0].Pictures[0].ID, items[0].Pictures[1].ID
	for id, want := range map[string][]byte{one: plain, two: plainSecond, items[0].Additions[0].Pictures[0].ID: plainSecond} {
		res, body := w.picture(t, tok, report, id)
		if res.StatusCode != 200 || !bytes.Equal(body, want) {
			t.Fatalf("%d, %d bytes, want the copy without its metadata", res.StatusCode, len(body))
		}
		for name, value := range map[string]string{"Content-Type": "image/jpeg", "X-Content-Type-Options": "nosniff", "Content-Disposition": "inline",
			"Cache-Control": "private, no-store", "Cross-Origin-Resource-Policy": "same-origin", "Content-Security-Policy": "default-src 'none'; sandbox"} {
			if got := res.Header.Values(name); len(got) != 1 || got[0] != value {
				t.Errorf("%s: %q", name, got)
			}
		}
	}

	// A retry stores nothing twice.
	w.form(t, tok, "/v1/reports", 201, "ok", formPart{"report", []byte(reportJSON(report, "a", "b"))}, formPart{"picture", testPNG(t)}, formPart{"copy", first})
	if n := len(w.files.names()); n != 3 {
		t.Fatalf("%d files", n)
	}

	// Nobody else, also with the right id.
	w.refused(t, w.tok, report, one, 404, "not_found") // the server's owner
	w.refused(t, w.token(w.user("noor@ex.com", "Noor").ID), report, one, 404, "not_found")
	w.refused(t, tokenKind(t, w.world, mira.ID, store.KindDelegated), report, one, 403, "forbidden")
	w.refused(t, "", report, one, 401, "unauthorized")
	w.refused(t, tok, items[1].ID, one, 404, "not_found")
	w.refused(t, tok, report, uuid.NewString(), 404, "not_found")
	w.refused(t, tok, report, "x", 404, "not_found")

	// A file alone is no picture, and another row's key does not open it.
	file := w.files.files[one]
	if _, _, err := image.Decode(bytes.NewReader(file)); err == nil || bytes.Contains(file, plain[:20]) {
		t.Fatal("the file shows the picture")
	}
	w.files.set(func() { w.files.files[one], w.files.files[two] = w.files.files[two], file })
	w.refused(t, tok, report, one, 503, "unavailable")
	key, err := w.mem.ReportPictureKey(ctx, mira.ID, report, uuid.MustParse(two))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.srv.ReportCopies.open(ctx, uuid.MustParse(one), key); err == nil {
		t.Fatal("another row's key opened a file")
	}
	w.files.set(func() { delete(w.files.files, one) })
	w.refused(t, tok, report, one, 404, "not_found")

	// Deleted, with the storage down: it opens for nobody at once, and the files go later.
	foreign := uuid.NewString()
	w.files.set(func() { w.files.files[foreign] = []byte("not ours"); w.files.down = &storage.Error{Op: "delete"} })
	w.call(t, tok, http.MethodDelete, "/v1/reports/"+report, "", 200, "ok")
	w.refused(t, tok, report, two, 404, "not_found")
	w.at = time.Now().UTC().Add(time.Minute) // the queue has the store's own clock
	w.srv.ReportCopies.round(ctx)
	if n := len(w.files.names()); n != 3 {
		t.Fatalf("%d files", n)
	}
	w.files.set(func() { w.files.down = nil })
	w.srv.ReportCopies.round(ctx)
	if names := w.files.names(); len(names) != 1 || names[0] != foreign {
		t.Fatalf("left: %v, want only the file that has no row and never had one", names)
	}
	for _, secret := range []string{key, testSealKey, "Mira", mira.ID.String()} {
		if strings.Contains(w.logs.String(), secret) {
			t.Fatalf("logged %q", secret)
		}
	}
}

func TestReportCopiesRefused(t *testing.T) {
	w := newCopyWorld(t, roomy)
	w.srv.ReportCopies.round(t.Context())
	copied, _ := testJPEG(t, 40)
	wide, _ := testJPEG(t, maxReportCopySide+1)
	sent := len(w.dd.Posts())
	report := formPart{"report", []byte(reportJSON(uuid.NewString(), "a", "b"))}
	picture := formPart{"picture", testPNG(t)}
	for name, parts := range map[string][]formPart{
		"fewer":         {report, picture, picture, {"copy", copied}},
		"more":          {report, picture, {"copy", copied}, {"copy", copied}},
		"no picture":    {report, {"copy", copied}},
		"a PNG":         {report, picture, {"copy", testPNG(t)}},
		"nothing":       {report, picture, {"copy", nil}},
		"too wide":      {report, picture, {"copy", wide}},
		"over the size": {report, picture, {"copy", append(bytes.Clone(copied), make([]byte, maxReportCopy)...)}},
	} {
		t.Run(name, func(t *testing.T) { w.form(t, w.tok, "/v1/reports", 400, "invalid_pictures", parts...) })
	}
	w.form(t, w.tok, "/v1/reports", 400, "invalid_body", report, picture, formPart{"copy", copied}, picture)
	if len(w.dd.Posts()) != sent || len(w.files.names()) != 0 {
		t.Fatal("something was sent or stored")
	}
}

// Without storage, with one that is down, and past a limit the report is sent.
func TestReportCopiesLimits(t *testing.T) {
	copied, _ := testJPEG(t, 40)
	size := int64(len(sealedSize(t, copied)))
	w := newCopyWorld(t, store.ReportPictureLimits{Person: 2 * size, All: 3 * size})
	ctx := t.Context()
	mira, noor := w.token(w.user("mira@ex.com", "Mira").ID), w.token(w.user("noor@ex.com", "Noor").ID)
	pictures := func(tok string) int { return len(w.list(t, tok)[0].Pictures) }
	round := func() { w.at = w.at.Add(time.Hour); w.srv.ReportCopies.round(ctx) }
	bell := func(tok, kind string) int {
		_, _, raw := pkCall(t, w.world, tok, http.MethodGet, "/v1/me/notifications", "")
		return strings.Count(raw, `"kind":"`+kind+`"`)
	}
	round()
	w.send(t, mira, copied, copied)
	w.send(t, noor, copied)
	round()
	if pictures(mira) != 2 || pictures(noor) != 1 || bell(w.tok, "report_pictures_full") != 0 {
		t.Fatal("under the limits")
	}
	w.at = w.at.Add(time.Minute)
	w.send(t, mira, copied) // the person's
	if pictures(mira) != 0 || bell(w.tok, "report_pictures_full") != 0 {
		t.Fatal("over the person's limit")
	}
	w.send(t, noor, copied) // the server's
	w.send(t, noor, copied)
	if pictures(noor) != 0 || bell(w.tok, "report_pictures_full") != 1 || bell(noor, "report_pictures_full") != 0 {
		t.Fatal("over the server's limit")
	}
	if n := strings.Count(w.logs.String(), "limit of all report pictures"); n != 1 {
		t.Fatalf("%d log lines", n)
	}
}

func sealedSize(t *testing.T, picture []byte) string {
	t.Helper()
	c, err := NewReportCopies(ReportCopiesOptions{SealKey: testSealKey}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, plain := testJPEG(t, 40)
	_, file, err := c.sealCopy(t.Context(), plain)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func TestReportCopiesStorageDown(t *testing.T) {
	w := newCopyWorld(t, roomy)
	ctx := t.Context()
	copied, _ := testJPEG(t, 40)
	c := w.srv.ReportCopies
	w.at = time.Now().UTC()
	c.round(ctx)
	kept := w.send(t, w.tok, copied)
	id := w.list(t, w.tok)[0].Pictures[0].ID

	// It fails between two checks: no row without a file, and the file that may
	// still arrive is deleted later, not now.
	w.files.set(func() { w.files.down = &storage.Error{Op: "put"} })
	w.at = w.at.Add(time.Minute)
	w.send(t, w.tok, copied)
	if n := len(w.list(t, w.tok)[0].Pictures); n != 0 {
		t.Fatalf("%d pictures without a file", n)
	}
	w.refused(t, w.tok, kept, id, 503, "unavailable")
	due := func() int {
		files, err := w.mem.FilesToDelete(ctx, w.at, 10)
		if err != nil {
			t.Fatal(err)
		}
		return len(files)
	}
	if due() != 0 {
		t.Fatal("deleted while it may still arrive")
	}

	// A storage that does nothing says done. The check finds it, and nothing leaves the list.
	w.files.set(func() { w.files.down, w.files.blind = nil, true })
	w.at = w.at.Add(copyCheckEvery)
	before := due()
	c.round(ctx)
	w.at = w.at.Add(copyRounds)
	c.round(ctx)
	if due() <= before || before != 1 {
		t.Fatalf("%d files to delete, before %d", due(), before)
	}
	w.refused(t, w.tok, kept, id, 503, "unavailable")
	if fmt.Sprint(w.call(t, w.tok, http.MethodGet, "/v1/me", "", 200, "ok")["reports"]) != "map[available:true]" {
		t.Fatal("still says that copies are kept")
	}
	if n := strings.Count(w.logs.String(), "check of the report pictures' storage failed"); n != 1 {
		t.Fatalf("%d log lines", n)
	}
	_, _, raw := pkCall(t, w.world, w.tok, http.MethodGet, "/v1/me/notifications", "")
	if strings.Count(raw, `"kind":"report_pictures_failing"`) != 1 {
		t.Fatalf("bell %s", raw)
	}
	w.files.set(func() { w.files.blind = false })
	w.at = w.at.Add(copyRounds)
	c.round(ctx)
	if due() != 0 || len(w.files.names()) != 1 {
		t.Fatalf("%d to delete, files %v", due(), w.files.names())
	}
	if res, _ := w.picture(t, w.tok, kept, id); res.StatusCode != 200 {
		t.Fatalf("%d", res.StatusCode)
	}

	// A refused key is tried again every 15 minutes.
	w.files.set(func() { w.files.down = &storage.Error{Op: "put", Status: 403, Code: "AccessDenied"} })
	var tries []time.Duration
	start := w.at.Add(copyCheckEvery)
	for w.at = start; w.at.Sub(start) < time.Hour; w.at = w.at.Add(copyRounds) {
		if c.round(ctx); c.checkedAt.Equal(w.at) {
			tries = append(tries, w.at.Sub(start))
		}
	}
	if got := fmt.Sprint(tries); got != "[0s 15m0s 30m0s 45m0s]" {
		t.Fatal(got)
	}
}

// An account deleted while its file is on the way leaves no file.
func TestReportCopiesGoneMeanwhile(t *testing.T) {
	w := newCopyWorld(t, roomy)
	w.srv.ReportCopies.round(t.Context())
	w.srv.ReportCopies.store = goneStore{w.mem}
	copied, _ := testJPEG(t, 40)
	w.send(t, w.tok, copied)
	if files, err := w.mem.FilesToDelete(t.Context(), w.at, 10); err != nil || len(files) != 1 || files[0].String() != w.files.names()[0] {
		t.Fatalf("%v %v", files, err)
	}
}

type goneStore struct{ store.ReportPictureStore }

func (goneStore) ReportPictureKey(context.Context, uuid.UUID, string, uuid.UUID) (string, error) {
	return "", store.ErrNotFound
}

func TestReportCopyReadSlots(t *testing.T) {
	c, err := NewReportCopies(ReportCopiesOptions{SealKey: testSealKey}, nil)
	if err != nil {
		t.Fatal(err)
	}
	soon := func() context.Context {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		t.Cleanup(cancel)
		return ctx
	}
	var done []func()
	for range 2 {
		person := uuid.New()
		for range copyReadsPerPerson {
			leave, ok := c.startRead(soon(), person)
			if !ok {
				t.Fatal("no place")
			}
			done = append(done, leave)
		}
		if _, ok := c.startRead(soon(), person); ok {
			t.Fatal("a fifth read of one person")
		}
	}
	if _, ok := c.startRead(soon(), uuid.New()); ok {
		t.Fatal("a ninth read")
	}
	for _, leave := range done {
		leave()
	}
	if len(c.people) != 0 || len(c.reads) != 0 {
		t.Fatalf("%d people, %d places held", len(c.people), len(c.reads))
	}
}

func fileValues() map[string]string {
	return map[string]string{config.FilesAccountName: strings.Repeat("0f", 16), config.FilesBucketName: "deploybot",
		config.FilesAccessKeyIDName: "0123456789abcdef", config.FilesSecretAccessKeyName: "marker-files-secret-7Qx9"}
}

func TestSaveReportFiles(t *testing.T) {
	k := newKeysWorld(t)
	var answer error
	asked := 0
	k.srv.CheckReportFiles = func(_ context.Context, values map[string]string) error {
		if asked++; values[config.FilesSecretAccessKeyName] != fileValues()[config.FilesSecretAccessKeyName] {
			t.Error("another secret")
		}
		return answer
	}
	k.refused("without reports", k.tok, settingsChallenge, `{"purpose":"save","group":"report-pictures"}`, 503, "unavailable")
	k.srv.Feedback = &Feedback{}
	save := func() string { return k.saveCheck("report-pictures") }
	for name, change := range map[string]string{
		config.FilesAccountName: "https://evil.example.com/", config.FilesBucketName: "a/b", config.FilesAccessKeyIDName: "a b", config.FilesSecretAccessKeyName: "a b",
	} {
		values := fileValues()
		values[name] = change
		k.refused(name, k.tok, settingsSave, saveBody(save(), values, ""), 400, "validation")
	}
	k.refused("the old names", k.tok, settingsSave, saveBody("{}", map[string]string{"BOT_FILES_PROJECT": "abcdefghijabcdefghij", "BOT_FILES_KEY": "x",
		"BOT_FILES_EMAIL": "files@example.com", "BOT_FILES_PASSWORD": "x"}, ""), 400, "validation")
	if asked != 0 {
		t.Fatal("R2 was asked with bad values")
	}
	refusal := func(status int, code string) error {
		return &storage.Error{Op: "put", Status: status, Code: code}
	}
	for _, c := range []struct {
		err       error
		code, msg string
	}{
		{refusal(401, "Unauthorized"), "validation", msgFilesKey}, {refusal(403, "SignatureDoesNotMatch"), "validation", msgFilesKey},
		{refusal(403, "AccessDenied"), "validation", msgFilesNoAccess}, {errors.New("storage did not delete a file"), "validation", msgFilesNoAccess},
		{refusal(404, "NoSuchBucket"), "validation", msgFilesNoBucket}, {errEveryBucket, "validation", msgFilesEveryBucket},
		{refusal(0, ""), "unavailable", msgFilesUnavailable}, {refusal(502, ""), "unavailable", msgFilesUnavailable}, {refusal(429, "SlowDown"), "unavailable", msgFilesUnavailable},
	} {
		answer = c.err
		if code, msg := k.srv.proveReportFiles(t.Context(), fileValues()); code != c.code || msg != c.msg {
			t.Errorf("%v: %s %q", c.err, code, msg)
		}
	}
	// The console finds its own words by these (console/src/lib/owner-settings.ts).
	if msgFilesKey != "Cloudflare did not accept this key; check its ID and its secret" ||
		msgFilesNoAccess != "this key cannot use this bucket; check the bucket's name, and that the key has Object Read & Write for it" ||
		msgFilesNoBucket != "this account has no bucket with this name" ||
		msgFilesEveryBucket != "This key opens every bucket. Make one for this bucket only." {
		t.Error("change the console's list of these messages too")
	}
	answer = errEveryBucket
	k.refused("a key for every bucket", k.tok, settingsSave, saveBody(save(), fileValues(), ""), 400, "validation")
	if len(k.restart()) != 0 {
		t.Fatal("a refused group was saved")
	}

	// Values of the storage before R2 are not read, and the first save deletes them.
	old, err := k.srv.Secrets.Seal(t.Context(), seal.ServerSettingAAD("BOT_FILES_PASSWORD"), []byte("old"))
	if err != nil {
		t.Fatal(err)
	}
	if err := k.mem.SaveServerSettings(t.Context(), map[string]seal.Sealed{"BOT_FILES_PASSWORD": old}, k.owner.ID, k.srv.now()); err != nil {
		t.Fatal(err)
	}
	if use := k.restart(); len(use) != 0 {
		t.Fatalf("%d old values in use", len(use))
	}
	k.want(k.list()[config.FilesSecretAccessKeyName], false, "", true, "", "")

	answer = nil
	saved := func() string {
		k.advance(time.Minute)
		_, env, _ := pkCall(t, k.world, k.tok, http.MethodPost, settingsChallenge, `{"purpose":"save","group":"report-pictures"}`)
		payload := env.Payload.(map[string]any)
		if _, ok := payload["project"]; ok {
			t.Error("still answers a project")
		}
		return fmt.Sprint(payload["account"], " ", payload["bucket"])
	}
	if got := saved(); got != " " {
		t.Fatalf("%q before the first save", got)
	}
	got := k.ok(settingsSave, saveBody(save(), fileValues(), ""))
	if got := saved(); got != fileValues()[config.FilesAccountName]+" deploybot" {
		t.Fatalf("%q after the save", got)
	}
	k.want(got[config.FilesSecretAccessKeyName], false, "console", true, "restart", "")
	if rows, err := k.mem.ServerSettings(t.Context()); err != nil || len(rows) != 4 || rows["BOT_FILES_PASSWORD"].Name != "" {
		t.Fatalf("%d rows, %v: the old value is still there", len(rows), err)
	}
	if use := k.restart(); len(use) != 4 || use[config.FilesSecretAccessKeyName] != fileValues()[config.FilesSecretAccessKeyName] {
		t.Fatalf("%d values in use", len(use))
	}
	k.want(k.list()[config.FilesAccountName], true, "console", true, "", "")
	all := k.logs.String()
	for _, row := range k.mem.AllAudits() {
		all += string(row.Detail)
	}
	_, _, bell := pkCall(t, k.world, k.tok, http.MethodGet, "/v1/me/notifications", "")
	_, _, settings := pkCall(t, k.world, k.tok, http.MethodPost, "/v1/server-settings/read", `{"credential":`+k.check(`{}`)+`}`)
	if !strings.Contains(bell, `"label":"report-pictures"`) || strings.Contains(all+bell+settings, fileValues()[config.FilesSecretAccessKeyName]) {
		t.Fatal("the bell lacks it, or the secret is somewhere")
	}
}

type bucketCheck struct{ err error }

func (b bucketCheck) Check(context.Context) error { return b.err }

// A key made for every bucket is told that a bucket does not exist; one for a
// single bucket is refused.
func TestOnlyItsBucket(t *testing.T) {
	down := &storage.Error{Op: "check", Status: 503}
	for _, c := range []struct{ answer, want error }{
		{&storage.Error{Op: "check", Status: 403, Code: "AccessDenied"}, nil}, {&storage.Error{Op: "check", Status: 401}, nil},
		{&storage.Error{Op: "check", Status: 404, Code: "NoSuchBucket"}, errEveryBucket}, {nil, errEveryBucket}, {down, down},
	} {
		if err := onlyItsBucket(t.Context(), bucketCheck{c.answer}); err != c.want {
			t.Errorf("%v: %v, want %v", c.answer, err, c.want)
		}
	}
}
