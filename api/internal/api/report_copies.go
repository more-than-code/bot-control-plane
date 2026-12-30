package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	deployseal "github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/seal"
	"github.com/more-than-code/product-kit/server/storage"
)

// The small copies of the pictures a person sent, for My reports (api-v1
// v1.136, docs/spec-report-picture-copies.md). The browser makes them; the API
// seals each with a key of its own and keeps the file in storage. Storage says
// "deleted" and "not there" also for what it does not let us see, so nothing
// is stored, read or deleted while the check of it fails.

// Guards of the container's memory and of the storage's own limits. What the
// copies may take in all is a setting (config.ReportCopies...).
const (
	// The names the setup gives (api/README.md, "Report pictures").
	reportFilesBucket = "deploybot-reports"
	reportFilesRole   = "deploybot_storage"

	// maxReportCopy is also in the console, which makes the copies that small
	// (console/src/lib/reports.ts).
	maxReportCopy     = 500 << 10
	maxReportCopySide = 2000
	// maxSealedCopy is a copy once sealed: base64 and the sealing's own bytes.
	maxSealedCopy = maxReportCopy/3*4 + 1<<10

	copyReadsPerPerson = 4
	copyReadsPerServer = 8
	copyReadWait       = 10 * time.Second
	copyWriteWait      = 30 * time.Second
	copyStoreWait      = 20 * time.Second
	// copyLate is how long a file whose upload failed may still arrive.
	copyLate = 15 * time.Minute

	copyRounds     = 15 * time.Minute // deletes that did not work are tried again
	copyCheckEvery = time.Hour
	copyBatch      = 100
	// A refused sign-in stays refused until someone changes something: the
	// checks after it wait longer each time, up to this.
	copyMaxWait = 4 * time.Hour

	msgCopiesOff = "the pictures are not available right now; try again later"
)

// reportFiles is where the sealed copies are: the kit's *storage.Bucket.
type reportFiles interface {
	Put(ctx context.Context, key string, body io.Reader, size int64, o storage.PutOptions) error
	Get(ctx context.Context, key string, limit int64) ([]byte, error)
	Delete(ctx context.Context, keys ...string) error
}

// ReportCopiesOptions are the settings of the copies.
type ReportCopiesOptions struct {
	Files reportFiles
	// SealKey is BOT_SEAL_KEY, or "" with a KMS key; it seals the key of each file.
	SealKey string
	// Secrets seals it instead, once the server writes the new form (api-v1
	// v1.144).
	Secrets *deployseal.Keeper
	Limits  store.ReportPictureLimits
	Log     *slog.Logger
	Now     func() time.Time
}

// ReportCopies keeps the copies. A nil one keeps none.
type ReportCopies struct {
	ReportCopiesOptions
	store store.ReportPictureStore
	box   *seal.Box
	reads chan struct{}
	wake  chan struct{}

	mu        sync.Mutex
	people    map[uuid.UUID]*personReads
	ready     bool      // the last check passed
	failing   time.Time // since when it fails, or zero
	full      time.Time // when the server's limit was last reached, or zero
	checkedAt time.Time
	wait      time.Duration // before the next check, after a refused sign-in
}

type personReads struct {
	slots chan struct{}
	users int
}

// ReportFiles is the bucket the copies are in. It sends nothing.
func ReportFiles(project, key, email, password string) (*storage.Bucket, error) {
	return storage.New(storage.Config{URL: config.FilesURL(project), Key: key, Email: email, Password: password,
		Role: reportFilesRole, Bucket: reportFilesBucket, BodyTimeout: copyStoreWait})
}

// ReportFilesCheck tries settings before they are saved.
func ReportFilesCheck(st store.ReportPictureStore, log *slog.Logger, now func() time.Time) func(context.Context, map[string]string) error {
	return func(ctx context.Context, values map[string]string) error {
		files, err := ReportFiles(values[config.FilesProjectName], values[config.FilesKeyName], values[config.FilesEmailName], values[config.FilesPasswordName])
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, copyStoreWait)
		defer cancel()
		if err := files.Check(ctx); err != nil {
			return err
		}
		c := &ReportCopies{ReportCopiesOptions: ReportCopiesOptions{Files: files, Log: log, Now: now}, store: st}
		return c.check(ctx)
	}
}

// NewReportCopies answers no picture until its first check has passed.
func NewReportCopies(o ReportCopiesOptions, st store.ReportPictureStore) (*ReportCopies, error) {
	var box *seal.Box
	if o.SealKey != "" || !o.Secrets.HasKMS() {
		var err error
		if box, err = seal.Parse(o.SealKey); err != nil {
			return nil, errors.New("BOT_SEAL_KEY must be <id>:<key>, the key 32 random bytes in base64")
		}
	}
	return &ReportCopies{
		ReportCopiesOptions: o, store: st, box: box, people: map[uuid.UUID]*personReads{},
		reads: make(chan struct{}, copyReadsPerServer), wake: make(chan struct{}, 1),
	}, nil
}

// on reports whether copies are kept right now.
func (c *ReportCopies) on() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ready
}

func fileBinding(id uuid.UUID) string { return "report_picture_file/" + id.String() }
func keyBinding(id uuid.UUID) string  { return "report_pictures/" + id.String() }

// fileBox seals one file with its own key.
func fileBox(key string) (*seal.Box, error) { return seal.Parse("f:" + key) }

func (c *ReportCopies) sealCopy(ctx context.Context, picture []byte) (kept store.NewReportPicture, file string, err error) {
	raw := make([]byte, seal.KeyBytes)
	if _, err := rand.Read(raw); err != nil {
		return kept, "", err
	}
	key := base64.StdEncoding.EncodeToString(raw)
	box, err := fileBox(key)
	if err != nil {
		return kept, "", err
	}
	id := uuid.New()
	file = box.Seal(string(picture), fileBinding(id))
	sealed, err := sealPictureKey(ctx, c.box, c.Secrets, id, key)
	if err != nil {
		return kept, "", err
	}
	return store.NewReportPicture{ID: id, Size: len(file), FileKey: sealed}, file, nil
}

// keep stores the copies of a report or an addition that has been sent. It
// never fails the request: a report without its copies is still a sent report.
func (c *ReportCopies) keep(ctx context.Context, userID uuid.UUID, reportID, additionID string, copies [][]byte) {
	if len(copies) == 0 || !c.on() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, copyStoreWait)
	defer cancel()
	rows, files := make([]store.NewReportPicture, len(copies)), make([]string, len(copies))
	for i, picture := range copies {
		var err error
		if rows[i], files[i], err = c.sealCopy(ctx, picture); err != nil {
			c.Log.Error("a report's picture could not be sealed")
			return
		}
	}
	err := c.store.SaveReportPictures(ctx, userID, reportID, additionID, rows, c.Limits, c.Now())
	switch {
	case errors.Is(err, store.ErrPicturesKept), errors.Is(err, store.ErrPicturesPersonFull):
		return
	case errors.Is(err, store.ErrPicturesFull):
		c.reachedLimit()
		return
	case err != nil:
		c.Log.Error("a report's pictures were not kept", "sqlstate", dbErrCode(err))
		return
	}
	for i, row := range rows {
		err := c.Files.Put(ctx, row.ID.String(), bytes.NewReader([]byte(files[i])), int64(len(files[i])),
			storage.PutOptions{ContentType: "application/octet-stream"})
		// The rest also when the time is up.
		after := context.WithoutCancel(ctx)
		if err != nil {
			c.Log.Warn("a report's picture was not stored", "err", err)
			err = c.store.DropReportPicture(after, row.ID, c.Now().Add(copyLate))
		} else if _, gone := c.store.ReportPictureKey(after, userID, reportID, row.ID); errors.Is(gone, store.ErrNotFound) {
			// The account was deleted while its file was on the way.
			err = c.store.DropReportPicture(after, row.ID, c.Now())
		}
		if err != nil {
			c.Log.Error("a report's picture could not be dropped", "sqlstate", dbErrCode(err))
		}
	}
}

func (c *ReportCopies) reachedLimit() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if day := 24 * time.Hour; c.full.IsZero() || c.Now().Sub(c.full) >= day {
		c.full = c.Now()
		c.Log.Warn("the limit of all report pictures is reached; reports are sent without copies")
	}
}

// open reads one picture. Its error is store.ErrNotFound, or anything else for
// a storage that does not answer.
func (c *ReportCopies) open(ctx context.Context, id uuid.UUID, sealedKey string) ([]byte, error) {
	key, err := openPictureKey(ctx, c.box, c.Secrets, id, sealedKey)
	if err != nil {
		return nil, err
	}
	box, err := fileBox(key)
	if err != nil {
		return nil, err
	}
	file, err := c.Files.Get(ctx, id.String(), maxSealedCopy)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	picture, err := box.Open(string(file), fileBinding(id))
	return []byte(picture), err
}

// startRead takes a place among the person's and the server's reads.
func (c *ReportCopies) startRead(ctx context.Context, userID uuid.UUID) (done func(), ok bool) {
	ctx, cancel := context.WithTimeout(ctx, copyReadWait)
	defer cancel()
	c.mu.Lock()
	person := c.people[userID]
	if person == nil {
		person = &personReads{slots: make(chan struct{}, copyReadsPerPerson)}
		c.people[userID] = person
	}
	person.users++
	c.mu.Unlock()
	leave := func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if person.users--; person.users == 0 {
			delete(c.people, userID)
		}
	}
	select {
	case person.slots <- struct{}{}:
	case <-ctx.Done():
		leave()
		return nil, false
	}
	select {
	case c.reads <- struct{}{}:
		return func() { <-c.reads; <-person.slots; leave() }, true
	case <-ctx.Done():
		<-person.slots
		leave()
		return nil, false
	}
}

// handleReportPicture is GET /v1/reports/{id}/pictures/{picture_id}: a copy of
// a picture the caller sent.
func (s *Server) handleReportPicture(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	report, err := uuid.Parse(r.PathValue("id"))
	id, err2 := uuid.Parse(r.PathValue("picture_id"))
	if err != nil || err2 != nil {
		s.fail(w, store.ErrNotFound)
		return
	}
	key, err := s.Store.ReportPictureKey(r.Context(), p.User.ID, report.String(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	c := s.ReportCopies
	if !c.on() {
		writeCode(w, "unavailable", msgCopiesOff)
		return
	}
	done, ok := c.startRead(r.Context(), p.User.ID)
	if !ok {
		writeCode(w, "unavailable", msgCopiesOff)
		return
	}
	defer done()
	picture, err := c.open(r.Context(), id, key)
	if errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	if err != nil {
		if r.Context().Err() == nil {
			c.Log.Warn("a report's picture could not be read", "err", err)
		}
		writeCode(w, "unavailable", msgCopiesOff)
		return
	}
	// A slow browser must not hold the place.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(copyWriteWait))
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("Content-Length", strconv.Itoa(len(picture)))
	h.Set("Content-Disposition", "inline")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, no-store")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(picture)
}

// check puts, reads and deletes a small file, and reads it again: only that
// shows that the sign-in and the bucket's rules are right.
func (c *ReportCopies) check(ctx context.Context) error {
	id := uuid.New()
	want := []byte("deploybot storage check " + id.String())
	err := c.Files.Put(ctx, id.String(), bytes.NewReader(want), int64(len(want)), storage.PutOptions{ContentType: "application/octet-stream"})
	var refused *storage.Error
	if errors.As(err, &refused) && refused.Status != 0 {
		return err // nothing was stored
	}
	if err == nil {
		err = c.checkFile(ctx, id, want)
	}
	if err != nil {
		if err := c.store.DropReportPicture(context.WithoutCancel(ctx), id, c.Now()); err != nil {
			c.Log.Error("a file to delete was not noted", "sqlstate", dbErrCode(err))
		}
	}
	return err
}

func (c *ReportCopies) checkFile(ctx context.Context, id uuid.UUID, want []byte) error {
	got, err := c.Files.Get(ctx, id.String(), int64(len(want)))
	if err != nil {
		return err
	}
	if !bytes.Equal(got, want) {
		return errors.New("storage answered another file")
	}
	if err := c.Files.Delete(ctx, id.String()); err != nil {
		return err
	}
	if _, err := c.Files.Get(ctx, id.String(), int64(len(want))); !errors.Is(err, storage.ErrNotFound) {
		if err == nil {
			err = errors.New("storage did not delete a file")
		}
		return err
	}
	return nil
}

// round checks the storage when that is due or there is something to delete,
// and deletes the files that no picture needs any more.
func (c *ReportCopies) round(ctx context.Context) {
	c.mu.Lock()
	early := c.Now().Sub(c.checkedAt) < c.wait
	c.mu.Unlock()
	if early {
		return
	}
	files, err := c.store.FilesToDelete(ctx, c.Now(), copyBatch)
	if err != nil {
		c.Log.Error("the files to delete were not read", "sqlstate", dbErrCode(err))
		return
	}
	c.mu.Lock()
	due := !c.ready || c.Now().Sub(c.checkedAt) >= copyCheckEvery
	c.mu.Unlock()
	if len(files) == 0 && !due {
		return
	}
	err = c.check(ctx)
	if ctx.Err() != nil {
		return
	}
	c.checked(err)
	for err == nil && len(files) > 0 {
		keys := make([]string, len(files))
		for i, id := range files {
			keys[i] = id.String()
		}
		if err = c.Files.Delete(ctx, keys...); err != nil {
			c.Log.Warn("files were not deleted; trying again later", "err", err)
			return
		}
		if err = c.store.FilesDeleted(ctx, files); err == nil {
			files, err = c.store.FilesToDelete(ctx, c.Now(), copyBatch)
		}
		if err != nil {
			c.Log.Error("the files to delete were not updated", "sqlstate", dbErrCode(err))
		}
	}
}

func (c *ReportCopies) checked(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.checkedAt, c.ready = c.Now(), err == nil
	if errors.Is(err, storage.ErrSignIn) || errors.Is(err, storage.ErrRole) {
		c.wait = min(max(2*c.wait, copyRounds), copyMaxWait)
	} else {
		c.wait = 0
	}
	switch {
	case err != nil && c.failing.IsZero():
		c.failing = c.Now()
		c.Log.Error("the check of the report pictures' storage failed; no picture is kept or shown until it passes", "err", err)
	case err == nil && !c.failing.IsZero():
		c.failing = time.Time{}
		c.Log.Info("the check of the report pictures' storage passes again")
	}
}

// deleteSoon starts a round now.
func (c *ReportCopies) deleteSoon() {
	if c == nil {
		return
	}
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// Run checks the storage and deletes files until ctx ends.
func (c *ReportCopies) Run(ctx context.Context) {
	tick := time.NewTicker(copyRounds)
	defer tick.Stop()
	for {
		c.round(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-c.wake:
		}
	}
}

// reportCopiesNotices tell the server's owner that no copy is kept, once for
// each time it starts.
func (s *Server) reportCopiesNotices(ctx context.Context, userID uuid.UUID) ([]notification, error) {
	c := s.ReportCopies
	if c == nil {
		return nil, nil
	}
	c.mu.Lock()
	failing, full := c.failing, c.full
	c.mu.Unlock()
	if failing.IsZero() && full.IsZero() {
		return nil, nil
	}
	isOwner, err := s.Store.IsServerOwner(ctx, userID)
	if err != nil || !isOwner {
		return nil, err
	}
	var out []notification
	add := func(kind, title, detail string, at time.Time) {
		if !at.IsZero() {
			out = append(out, notification{Key: kind + ":" + at.UTC().Format("20060102"), Kind: kind, Title: title, Detail: detail,
				Href: serverSettingsPage, At: at.UTC()})
		}
	}
	add("report_pictures_failing", "Pictures of reports are not kept",
		"The storage for them does not work. Reports still arrive, with their pictures. Check Report pictures in Server settings.", failing)
	add("report_pictures_full", "The space for pictures of reports is full",
		"New reports still arrive, with their pictures, but the people who send them no longer see the pictures in My reports.", full)
	return out, nil
}
