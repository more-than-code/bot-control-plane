package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/google/uuid"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/kms/kmstest"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/mail/mailtest"
	kitseal "github.com/more-than-code/product-kit/server/seal"
)

// The recovery key and the change to the new keys (api-v1 v1.144).

const recoveryPath = "/v1/server-settings/recovery-key"

func newRecoveryKey(t testing.TB) (*age.X25519Identity, string) {
	t.Helper()
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	return id, id.Recipient().String()
}

func firstBox(t testing.TB) *seal.Box {
	t.Helper()
	box, err := seal.New(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return box
}

// locksWorld is a server that gets a KMS key: the owner has a passkey.
type locksWorld struct {
	*keysWorld
	aws   *kmstest.Server
	mails *mailtest.Recorder
	sent  int
}

func newLocksWorld(t *testing.T) *locksWorld {
	w := &locksWorld{keysWorld: newKeysWorld(t), aws: kmstest.New(t), mails: &mailtest.Recorder{}}
	w.srv.Mail = w.mails
	w.srv.Secrets = seal.NewKeeper(firstBox(t), nil, 0)
	return w
}

// start does what a start of the server does, with this recovery key in its file.
func (w *locksWorld) start(box *seal.Box, recipient string) {
	w.t.Helper()
	w.srv.Secrets = seal.NewKeeper(box, w.aws.Client(w.t), 0)
	var err error
	w.srv.Locks, err = OpenLocks(w.t.Context(), LocksOptions{Store: w.mem, Secrets: w.srv.Secrets, Recipient: recipient, SealKey: testSealKey, Log: w.srv.Log, Now: w.srv.now})
	if err != nil {
		w.t.Fatal(err)
	}
	if err := w.srv.tellNewRecoveryKey(w.t.Context()); err != nil {
		w.t.Fatal(err)
	}
}

// keys is `keys` of the page.
func (w *locksWorld) keys() keysView {
	w.t.Helper()
	status, env, raw := pkCall(w.t, w.world, w.tok, http.MethodPost, settingsRead, `{"credential":`+w.check("")+`}`)
	mustHTTP(w.t, status, env, http.StatusOK, "ok", "ok")
	var got struct {
		Payload struct {
			Keys keysView `json:"keys"`
		} `json:"payload"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil || strings.Contains(raw, "internal.") {
		w.t.Fatalf("%v %s", err, raw)
	}
	return got.Payload.Keys
}

func (w *locksWorld) recoveryCheck() string { return w.check(`{"purpose":"recovery-key"}`) }

func (w *locksWorld) confirm(recipient string) {
	w.t.Helper()
	status, env, _ := pkCall(w.t, w.world, w.tok, http.MethodPost, recoveryPath, recoveryBody(w.recoveryCheck(), seal.Fingerprint(recipient)))
	mustHTTP(w.t, status, env, http.StatusOK, "ok", "ok")
}

func recoveryBody(credential, fingerprint string) string {
	return `{"credential":` + credential + `,"fingerprint":"` + fingerprint + `"}`
}

// mailed is the subjects since the last call. Each names the fingerprint.
func (w *locksWorld) mailed(fingerprint string) string {
	w.t.Helper()
	w.srv.protectionMails.runs.Wait()
	all := w.mails.Sent()
	var out []string
	for _, m := range all[w.sent:] {
		if m.To != w.owner.Email || !strings.Contains(m.Text, fingerprint) || !strings.Contains(m.Text, "/server-settings") {
			w.t.Fatalf("email %+v", m)
		}
		out = append(out, m.Subject)
	}
	w.sent = len(all)
	return strings.Join(out, " + ")
}

const (
	mailNewKey       = "A new recovery key waits for you on your Deploybot server"
	mailConfirmedKey = "A recovery key was confirmed on your Deploybot server"
)

func TestRecoveryKeyCountsOnceConfirmed(t *testing.T) {
	w := newLocksWorld(t)
	project := w.scene(w.owner, w.user("a@ex.com", "A"), w.user("v@ex.com", "V"), w.user("s@ex.com", "S"), w.user("e@ex.com", "E")).project.ID.String()
	putEnv(t, w.world, w.tok, project, "app", "A="+envSecret+"\n")
	if got := w.keys(); got.Service != "off" || got.Old != 0 || got.Total != 1 || got.Recovery != (recoveryView{}) {
		t.Fatalf("without a KMS key: %+v", got)
	}
	env := map[string]string{"A": "1"}
	hash, err := w.srv.Secrets.EnvHash(t.Context(), env)
	if err != nil {
		t.Fatal(err)
	}

	first, firstKey := newRecoveryKey(t)
	name := seal.Fingerprint(firstKey)
	w.start(firstBox(t), firstKey)
	if got := w.keys(); got.Service != "ready" || got.Old != got.Total || got.Total != 1 || got.Recovery.Fingerprint != nil || *got.Recovery.NewFingerprint != name {
		t.Fatalf("before the owner confirmed: %+v", got)
	}
	if w.mailed(name) != mailNewKey {
		t.Fatal("no email about the new key")
	}
	// Once in a process, and again at the next start.
	if err := w.srv.tellNewRecoveryKey(t.Context()); err != nil || w.mailed(name) != "" {
		t.Fatalf("told twice: %v", err)
	}
	w.start(firstBox(t), firstKey)
	if w.mailed(name) != mailNewKey {
		t.Fatal("no email at the next start")
	}
	// Until then everything is written as before, and nothing is converted.
	putEnv(t, w.world, w.tok, project, "second", "B="+envSecret+"\n")
	if err := w.srv.convertSealed(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n, err := w.mem.CountFirstForm(t.Context()); err != nil || n != 2 {
		t.Fatalf("%d values in the first form, %v", n, err)
	}

	// Who may not, and what does not count.
	mira := w.user("mira@ex.com", "Mira")
	w.refused("someone else", w.token(mira.ID), recoveryPath, recoveryBody(`{}`, name), http.StatusNotFound, "not_found")
	w.refused("an agent", tokenKind(t, w.world, w.owner.ID, store.KindDelegated), recoveryPath, recoveryBody(`{}`, name), http.StatusForbidden, "forbidden")
	w.refused("signed out", "", recoveryPath, recoveryBody(`{}`, name), http.StatusUnauthorized, "unauthorized")
	w.refused("no check", w.tok, recoveryPath, recoveryBody(`{}`, name), http.StatusForbidden, "forbidden")
	w.refused("a check to read", w.tok, recoveryPath, recoveryBody(w.check(""), name), http.StatusForbidden, "forbidden")
	w.refused("its check, to read", w.tok, settingsRead, `{"credential":`+w.recoveryCheck()+`}`, http.StatusForbidden, "forbidden")
	w.refused("another fingerprint", w.tok, recoveryPath, recoveryBody(w.recoveryCheck(), seal.Fingerprint("age1other")), http.StatusBadRequest, "validation")
	if w.srv.Secrets.Mark() != nil || w.mailed(name) != "" {
		t.Fatal("a refused confirmation counts")
	}

	w.confirm(firstKey)
	if w.mailed(name) != mailConfirmedKey {
		t.Fatal("no email about the confirmation")
	}
	w.refused("nothing to confirm", w.tok, settingsChallenge, `{"purpose":"recovery-key"}`, http.StatusConflict, "conflict")
	if n := settingsAudits(w.world, audit.ActionRecoveryKeyConfirm); n != 2 { // the wrong fingerprint and this one
		t.Fatalf("%d audit rows", n)
	}
	if err := w.srv.convertSealed(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := w.keys(); got.Old != 0 || got.Total != 6 || *got.Recovery.Fingerprint != name || got.Recovery.NewFingerprint != nil {
		// Two env values and the server's own four rows.
		t.Fatalf("after the conversion: %+v", got)
	}
	if retired, err := w.mem.ListOldSealed(t.Context(), store.SealedRetiredValues, []byte("none"), nil, 9); err != nil || len(retired) != 0 {
		t.Fatalf("%d replaced values kept, %v", len(retired), err)
	}
	openAll(t, w, first)
	sameHash := func(when string) {
		t.Helper()
		if got, err := w.srv.Secrets.EnvHash(t.Context(), env); err != nil || got != hash {
			t.Fatalf("%s: the env hash changed: %v", when, err)
		}
	}
	sameHash("after the confirmation")
	draft, err := w.srv.Locks.DraftKey(t.Context())
	if err != nil || len(draft) != draftKeyLen {
		t.Fatalf("draft key: %v", err)
	}

	// A start without the old key: everything goes on.
	w.start(nil, firstKey)
	sameHash("without the old key")
	if again, err := w.srv.Locks.DraftKey(t.Context()); err != nil || !bytes.Equal(again, draft) {
		t.Fatalf("another draft key: %v", err)
	}
	if got := w.keys(); got.Service != "ready" || got.Old != 0 || w.mailed(name) != "" {
		t.Fatalf("%+v", got)
	}

	// A new recovery key in the file changes nothing until it is confirmed.
	second, secondKey := newRecoveryKey(t)
	w.start(nil, secondKey)
	if got := w.keys(); *got.Recovery.Fingerprint != name || *got.Recovery.NewFingerprint != seal.Fingerprint(secondKey) || got.Old != 0 {
		t.Fatalf("a new key in the file: %+v", got)
	}
	if w.mailed(seal.Fingerprint(secondKey)) != mailNewKey {
		t.Fatal("no email about the second key")
	}
	putEnv(t, w.world, w.tok, project, "other", "C="+envSecret+"\n")
	openAll(t, w, first)
	// While it waits nothing is converted, not even an older value.
	before := w.srv.Locks.Secrets.Mark()
	third, thirdKey := newRecoveryKey(t)
	_ = third
	if v, err := w.srv.Secrets.SealTo(t.Context(), thirdKey, seal.ServerSettingAAD("OTHER"), []byte("x")); err != nil {
		t.Fatal(err)
	} else if err := w.mem.SaveServerSettings(t.Context(), map[string]seal.Sealed{"OTHER": v}, w.owner.ID, w.now); err != nil {
		t.Fatal(err)
	}
	if err := w.srv.convertSealed(t.Context()); err != nil {
		t.Fatal(err)
	}
	if rows, err := w.mem.ListOldSealed(t.Context(), store.SealedSettings, before, nil, 9); err != nil || len(rows) != 1 {
		t.Fatalf("%d values wait, %v", len(rows), err)
	}
	if _, err := w.mem.ClearServerSettings(t.Context(), []string{"OTHER"}); err != nil {
		t.Fatal(err)
	}
	w.confirm(secondKey)
	if got := w.keys(); got.Old != got.Total-1 {
		t.Fatalf("all but the new key's own row are old: %+v", got)
	}
	if err := w.srv.convertSealed(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := w.keys(); got.Old != 0 {
		t.Fatalf("%+v", got)
	}
	openAll(t, w, second)
	sameHash("under the second key")

	// AWS away: the page says so, and the start waits for it.
	for kind, want := range map[string]string{"DisabledException": "refused", "KMSInternalException": "unreachable"} {
		w.aws.Fail(kind)
		if got := w.keys(); got.Service != want {
			t.Fatalf("%s: %+v", kind, got)
		}
	}
	if _, err := OpenLocks(t.Context(), w.srv.Locks.LocksOptions); err == nil {
		t.Fatal("a start without AWS goes on without the recovery key")
	}
	w.aws.Fail("")
	if text := w.logs.String(); strings.Contains(text, envSecret) || strings.Contains(text, secondKey) || strings.Contains(text, "AGE-SECRET") {
		t.Fatal("a value or a key is in the log")
	}
}

// openAll opens every saved value with the recovery key alone.
func openAll(t *testing.T, w *locksWorld, key age.Identity) {
	t.Helper()
	for _, table := range store.SealedTables {
		rows, err := w.mem.ListOldSealed(t.Context(), table, []byte("none"), nil, 1000)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			for i, ref := range sealedRefs(row) {
				if _, err := openCell(t.Context(), nil, RecoveryOpener{Key: key}, row, i, ref); err != nil {
					t.Fatalf("%s %v with the recovery key: %v", table, row.ID, err)
				}
			}
		}
	}
}

// A row the database lost, or that another key made, never lets the server go on
// as if it were confirmed.
func TestRecoveryKeyRowIsNotEnough(t *testing.T) {
	w := newLocksWorld(t)
	_, key := newRecoveryKey(t)
	w.start(firstBox(t), key)
	w.confirm(key)
	rows, err := w.mem.ServerSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	own := w.aws
	w.aws = kmstest.New(t)
	w.start(firstBox(t), key)
	if w.srv.Locks.confirmedKey() != "" || w.srv.Secrets.Mark() != nil {
		t.Fatal("a row of another key counts")
	}
	w.aws = own
	if _, err := w.mem.ClearServerSettings(t.Context(), []string{lockRecoveryKey}); err != nil {
		t.Fatal(err)
	}
	// The row of another setting in its place.
	if err := w.mem.SaveServerSettings(t.Context(), map[string]seal.Sealed{lockRecoveryKey: rows[lockDraftKey].Value()}, w.owner.ID, w.now); err != nil {
		t.Fatal(err)
	}
	w.mailed(seal.Fingerprint(key))
	w.start(firstBox(t), key)
	if w.srv.Locks.confirmedKey() != "" {
		t.Fatal("a moved row counts")
	}
	// Values in the new form exist, so nothing is saved in the old one, and the
	// owner hears of it.
	if _, err := w.srv.Secrets.Seal(t.Context(), seal.ServerSettingAAD("NAME"), []byte("x")); keysDown(err) != msgKeysUnconfirmed {
		t.Fatalf("saved: %v", err)
	}
	box, err := kitseal.Parse(testSealKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sealPictureKey(t.Context(), box, w.srv.Secrets, uuid.New(), "k"); keysDown(err) != msgKeysUnconfirmed {
		t.Fatalf("a picture's key saved: %v", err)
	}
	if w.mailed(seal.Fingerprint(key)) != mailNewKey {
		t.Fatal("no email")
	}
	w.confirm(key)
	if _, err := w.srv.Secrets.Seal(t.Context(), seal.ServerSettingAAD("NAME"), []byte("x")); err != nil {
		t.Fatal(err)
	}
}

// An earlier confirmed key that somebody puts back in the database moves no value
// back, and the owner hears of it at the next start.
func TestAnEarlierRecoveryKeyPutBack(t *testing.T) {
	w := newLocksWorld(t)
	_, first := newRecoveryKey(t)
	w.start(firstBox(t), first)
	w.confirm(first)
	rows, err := w.mem.ServerSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	second, secondKey := newRecoveryKey(t)
	w.start(firstBox(t), secondKey)
	w.confirm(secondKey)
	if err := w.srv.convertSealed(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.srv.protectionMails.runs.Wait()
	w.sent = len(w.mails.Sent())
	if err := w.mem.SaveServerSettings(t.Context(), map[string]seal.Sealed{lockRecoveryKey: rows[lockRecoveryKey].Value()}, w.owner.ID, w.now); err != nil {
		t.Fatal(err)
	}
	w.start(firstBox(t), secondKey)
	if w.mailed(seal.Fingerprint(secondKey)) != mailNewKey {
		t.Fatal("no email")
	}
	if err := w.srv.convertSealed(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := w.mem.ClearServerSettings(t.Context(), []string{lockRecoveryKey}); err != nil {
		t.Fatal(err)
	}
	openAll(t, w, second)
}

// A server that never had the old key saves nothing before the confirmation.
func TestFirstRecoveryKeyWithoutOldKey(t *testing.T) {
	w := newLocksWorld(t)
	_, key := newRecoveryKey(t)
	w.start(nil, key)
	if w.mailed(seal.Fingerprint(key)) != mailNewKey {
		t.Fatal("no email")
	}
	if _, err := w.srv.Secrets.EnvHash(t.Context(), nil); keysDown(err) != msgKeysUnconfirmed {
		t.Fatalf("env hash %v", err)
	}
	w.confirm(key)
	if _, err := w.srv.Secrets.EnvHash(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if err := w.srv.convertSealed(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := w.keys(); got.Old != 0 {
		t.Fatalf("%+v", got)
	}
}

// convertStore holds rows of every table, without the database's own rules.
type convertStore struct {
	store.Store
	rows     map[store.SealedTable][]store.SealedRow
	replaced int
	before   func(store.SealedRow) // called before a replacement
	refuse   error                 // the database's answer to a replacement of BAD
}

func (c *convertStore) ListOldSealed(_ context.Context, table store.SealedTable, mark []byte, after []string, limit int) ([]store.SealedRow, error) {
	var out []store.SealedRow
	for _, r := range c.rows[table] {
		if (len(mark) == 0 || !c.current(r, mark)) && (after == nil || slices.Compare(r.ID, after) > 0) && len(out) < limit {
			out = append(out, r)
		}
	}
	return out, nil
}

func (c *convertStore) current(r store.SealedRow, mark []byte) bool {
	if v, ok := seal.ParseText(string(r.Cells[0].Ciphertext)); ok {
		return bytes.HasPrefix(v.Ciphertext, mark)
	}
	return r.KeyVersion == seal.EnvelopeVersion && !slices.ContainsFunc(r.Cells, func(v store.SealedCell) bool { return !bytes.HasPrefix(v.Ciphertext, mark) })
}

func (c *convertStore) ReplaceSealed(_ context.Context, old, next store.SealedRow) (bool, error) {
	if c.before != nil {
		c.before(old)
	}
	if c.refuse != nil && old.ID[len(old.ID)-1] == "BAD" {
		return false, c.refuse
	}
	rows := c.rows[old.Table]
	i := slices.IndexFunc(rows, func(r store.SealedRow) bool { return slices.Equal(r.ID, old.ID) })
	if !bytes.Equal(rows[i].Cells[0].Ciphertext, old.Cells[0].Ciphertext) {
		return false, nil
	}
	rows[i] = next
	c.replaced++
	return true, nil
}

func (c *convertStore) CountFirstForm(context.Context) (int, error) {
	n := 0
	for _, rows := range c.rows {
		for _, r := range rows {
			if !c.current(r, nil) {
				n++
			}
		}
	}
	return n, nil
}

func TestConvertEveryTable(t *testing.T) {
	w := newLocksWorld(t)
	id, key := newRecoveryKey(t)
	w.start(firstBox(t), key)
	w.confirm(key)
	pictures, err := kitseal.Parse(testSealKey)
	if err != nil {
		t.Fatal(err)
	}
	// Every table with the records its values belong to.
	p, x := uuid.NewString(), uuid.NewString()
	refs := map[store.SealedTable]struct {
		id   []string
		refs []seal.Ref
	}{
		store.SealedEnvValues:     {[]string{p, "app", "KEY"}, []seal.Ref{seal.EnvAAD(p, "app", "KEY")}},
		store.SealedRetiredValues: {[]string{"17", p, "app", "KEY"}, []seal.Ref{seal.EnvAAD(p, "app", "KEY")}},
		store.SealedProjectFiles:  {[]string{p, "f.json"}, []seal.Ref{seal.FileAAD(p, "f.json")}},
		store.SealedRegistries:    {[]string{p, "ghcr.io"}, []seal.Ref{seal.RegistryAAD(p, "ghcr.io"), seal.RegistryRefreshAAD(p, "ghcr.io")}},
		store.SealedHostFiles:     {[]string{x, "caddy", "3"}, []seal.Ref{seal.HostFileAAD(x, "caddy", 3)}},
		store.SealedBackupStorage: {[]string{p, x}, []seal.Ref{seal.BackupStorageAAD(p, x)}},
		store.SealedDatabases:     {[]string{p, x}, []seal.Ref{seal.DatabaseKeyAAD(p, x)}},
		store.SealedSQLResults:    {[]string{x}, []seal.Ref{seal.SQLResultAAD(x)}},
		store.SealedOwnCommands:   {[]string{x}, []seal.Ref{seal.HostCommandAAD(x)}},
		store.SealedSettings:      {[]string{"NAME"}, []seal.Ref{seal.ServerSettingAAD("NAME")}},
		store.SealedPictureKeys:   {[]string{x}, []seal.Ref{seal.PictureKeyAAD(x)}},
	}
	if len(refs)+1 != len(store.SealedTables) { // the connection: TestConnectionMovesToTheNewKeys
		t.Fatal("a table is missing here")
	}
	box := seal.NewKeeper(firstBox(t), nil, 0)
	c := &convertStore{Store: w.mem, rows: map[store.SealedTable][]store.SealedRow{}}
	for table, r := range refs {
		row := store.SealedRow{Table: table, ID: r.id, KeyVersion: seal.KeyVersion}
		if table == store.SealedPictureKeys {
			row.KeyVersion, row.Cells = 0, []store.SealedCell{{Ciphertext: []byte(pictures.Seal("plain 0", keyBinding(uuid.MustParse(x))))}}
		} else {
			for i, ref := range r.refs {
				v, err := box.Seal(t.Context(), ref, fmt.Appendf(nil, "plain %d", i))
				if err != nil {
					t.Fatal(err)
				}
				row.Cells = append(row.Cells, store.SealedCell{Nonce: v.Nonce, Ciphertext: v.Ciphertext})
			}
		}
		c.rows[table] = []store.SealedRow{row}
	}
	// More than one batch, and one value that does not open.
	for i := range convertBatch + 5 {
		name := fmt.Sprintf("K%03d", i)
		v, err := box.Seal(t.Context(), seal.EnvAAD(p, "many", name), []byte("many"))
		if err != nil {
			t.Fatal(err)
		}
		c.rows[store.SealedEnvValues] = append(c.rows[store.SealedEnvValues], store.SealedRow{Table: store.SealedEnvValues, ID: []string{p, "many", name}, KeyVersion: 1, Cells: []store.SealedCell{{Nonce: v.Nonce, Ciphertext: v.Ciphertext}}})
	}
	broken := store.SealedRow{Table: store.SealedEnvValues, ID: []string{p, "many", "A-BROKEN"}, KeyVersion: 1, Cells: []store.SealedCell{{Nonce: make([]byte, 12), Ciphertext: make([]byte, 20)}}}
	c.rows[store.SealedEnvValues] = append(c.rows[store.SealedEnvValues], broken)
	slices.SortFunc(c.rows[store.SealedEnvValues], func(a, b store.SealedRow) int { return slices.Compare(a.ID, b.ID) })
	total := 0
	for _, rows := range c.rows {
		total += len(rows)
	}
	w.srv.Locks.Store = c

	// AWS goes away in the middle: what is done stays, the rest is left.
	c.before = func(store.SealedRow) {
		if c.replaced == 4 {
			w.aws.Fail("DisabledException")
		}
	}
	if err := w.srv.convertSealed(t.Context()); keysDown(err) != msgKeysRefused || c.replaced != 5 {
		t.Fatalf("stopped after %d: %v", c.replaced, err)
	}
	w.aws.Fail("")
	// A value saved while its old one is converted keeps the change.
	var changed bool
	mine := seal.EnvAAD(p, "many", "K030")
	c.before = func(old store.SealedRow) {
		if old.Table != store.SealedEnvValues || old.ID[2] != "K030" || changed {
			return
		}
		changed = true
		v, err := w.srv.Secrets.Seal(t.Context(), mine, []byte("changed"))
		if err != nil {
			t.Fatal(err)
		}
		rows := c.rows[store.SealedEnvValues]
		i := slices.IndexFunc(rows, func(r store.SealedRow) bool { return r.ID[2] == "K030" })
		rows[i] = store.SealedRow{Table: old.Table, ID: old.ID, KeyVersion: v.KeyVersion, Cells: []store.SealedCell{{Nonce: v.Nonce, Ciphertext: v.Ciphertext}}}
	}
	for range 2 {
		if err := w.srv.convertSealed(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if !changed || c.replaced != total-2 {
		t.Fatalf("%d of %d replaced", c.replaced, total)
	}
	if n, _ := c.CountFirstForm(t.Context()); n != 1 {
		t.Fatalf("%d left", n)
	}
	if strings.Count(w.logs.String(), "A-BROKEN") != 1 {
		t.Fatal("the value that does not open is not named once")
	}
	if rows, err := w.mem.ServerSettingRows(t.Context(), []string{lockConverted}); err != nil || len(rows) != 0 {
		t.Fatalf("done, with a value left: %v", err)
	}
	for table, r := range refs {
		row := c.rows[table][slices.IndexFunc(c.rows[table], func(row store.SealedRow) bool { return slices.Equal(row.ID, r.id) })]
		for i, ref := range r.refs {
			v := seal.Sealed{Nonce: row.Cells[i].Nonce, Ciphertext: row.Cells[i].Ciphertext, KeyVersion: row.KeyVersion}
			if table == store.SealedPictureKeys {
				var ok bool
				if v, ok = seal.ParseText(string(row.Cells[i].Ciphertext)); !ok {
					t.Fatal("a picture's key keeps its form")
				}
			}
			if got, err := seal.OpenWithRecovery(id, ref, v); err != nil || string(got) != fmt.Sprintf("plain %d", i) {
				t.Fatalf("%s: %q %v", table, got, err)
			}
		}
	}
	i := slices.IndexFunc(c.rows[store.SealedEnvValues], func(r store.SealedRow) bool { return r.ID[2] == "K030" })
	cell := c.rows[store.SealedEnvValues][i].Cells[0]
	if got, err := w.srv.Secrets.Open(t.Context(), mine, seal.Sealed{Nonce: cell.Nonce, Ciphertext: cell.Ciphertext, KeyVersion: seal.EnvelopeVersion}); err != nil || string(got) != "changed" {
		t.Fatalf("the change was lost: %q %v", got, err)
	}

	// Without the broken one it is done, and the time stays the first one's.
	c.rows[store.SealedEnvValues] = slices.DeleteFunc(c.rows[store.SealedEnvValues], func(r store.SealedRow) bool { return r.ID[2] == "A-BROKEN" })
	at := w.srv.now()
	for range 2 {
		if err := w.srv.convertSealed(t.Context()); err != nil {
			t.Fatal(err)
		}
		w.advance(time.Hour)
	}
	if rows, err := w.mem.ServerSettingRows(t.Context(), []string{lockConverted}); err != nil || len(rows) != 1 || !rows[0].At.Equal(at) {
		t.Fatalf("%+v %v", rows, err)
	}

	// A value under the old keys again: the time is taken anew. One row that the
	// database refuses does not keep the others.
	add := func(key string) {
		v, err := box.Seal(t.Context(), seal.EnvAAD(p, "many", key), []byte("late"))
		if err != nil {
			t.Fatal(err)
		}
		c.rows[store.SealedEnvValues] = append(c.rows[store.SealedEnvValues], store.SealedRow{Table: store.SealedEnvValues, ID: []string{p, "many", key}, KeyVersion: 1, Cells: []store.SealedCell{{Nonce: v.Nonce, Ciphertext: v.Ciphertext}}})
	}
	add("BAD")
	add("LATE")
	slices.SortFunc(c.rows[store.SealedEnvValues], func(a, b store.SealedRow) int { return slices.Compare(a.ID, b.ID) })
	done := c.replaced
	for _, code := range []string{"40001", "57P01"} {
		c.refuse = sqlStateError(code)
		if err := w.srv.convertSealed(t.Context()); err == nil || c.replaced != done {
			t.Fatalf("%s: goes on: %v", code, err)
		}
	}
	c.refuse = sqlStateError("23514")
	if err := w.srv.convertSealed(t.Context()); err != nil || c.replaced != done+1 {
		t.Fatalf("%d replaced, %v", c.replaced-done, err)
	}
	converted := func() []store.SealedSetting {
		t.Helper()
		rows, err := w.mem.ServerSettingRows(t.Context(), []string{lockConverted})
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	if len(converted()) != 0 {
		t.Fatal("done, with a value left")
	}
	c.refuse, at = nil, w.srv.now()
	if err := w.srv.convertSealed(t.Context()); err != nil {
		t.Fatal(err)
	}
	if rows := converted(); len(rows) != 1 || !rows[0].At.Equal(at) {
		t.Fatalf("%+v", rows)
	}

	// The KMS key is lost: the recovery key moves every table to another one, and
	// then away from AWS.
	w.aws.Fail("DisabledException")
	all := func(box *kitseal.Box, from sealedOpener) {
		t.Helper()
		for table, r := range refs {
			row := c.rows[table][slices.IndexFunc(c.rows[table], func(row store.SealedRow) bool { return slices.Equal(row.ID, r.id) })]
			for i, ref := range r.refs {
				if got, err := openCell(t.Context(), box, from, row, i, ref); err != nil || string(got) != fmt.Sprintf("plain %d", i) {
					t.Fatalf("%s: %q %v", table, got, err)
				}
			}
		}
	}
	if got, err := CheckRecovery(t.Context(), c, id); err != nil || len(got.Closed) != 0 || len(got.Opened) != len(refs) || got.Old != 0 {
		t.Fatalf("%+v %v", got, err)
	}
	const other = "arn:aws:kms:eu-central-1:444455556666:key/abcd1234-12ab-34cd-56ef-1234567890ab"
	next := seal.NewKeeper(nil, kmstest.NewNamed(t, other).Client(t), 0)
	if err := next.UseRecovery(key); err != nil {
		t.Fatal(err)
	}
	stranger, _ := newRecoveryKey(t)
	if _, err := RelockSaved(t.Context(), c, stranger, nil, next); err != ErrOtherRecovery {
		t.Fatal(err)
	}
	if got, err := RelockSaved(t.Context(), c, id, nil, next); err != nil || !got.Whole() {
		t.Fatalf("%+v %v", got, err)
	}
	all(nil, next)
	if got, err := RelockSaved(t.Context(), c, id, pictures, box); err != nil || !got.Whole() {
		t.Fatalf("%+v %v", got, err)
	}
	all(pictures, box)
	// Again changes nothing, and finds a value that the key does not open.
	c.rows[store.SealedEnvValues] = append(c.rows[store.SealedEnvValues], broken)
	slices.SortFunc(c.rows[store.SealedEnvValues], func(a, b store.SealedRow) int { return slices.Compare(a.ID, b.ID) })
	if got, err := RelockSaved(t.Context(), c, id, pictures, box); err != nil || got.Done != 0 || !slices.Equal(got.Closed, []string{"env_values/" + p + "/many/A-BROKEN"}) {
		t.Fatalf("%+v %v", got, err)
	}
}

type sqlStateError string

func (e sqlStateError) Error() string    { return "database: " + string(e) }
func (e sqlStateError) SQLState() string { return string(e) }

// A login that is being renewed is left alone: the renewal looks for the row as
// it read it.
func TestConvertLeavesALoginInUse(t *testing.T) {
	w := newLocksWorld(t)
	_, key := newRecoveryKey(t)
	w.start(firstBox(t), key)
	w.confirm(key)
	project := uuid.New()
	row := store.SealedRow{Table: store.SealedRegistries, ID: []string{project.String(), "ghcr.io"}, KeyVersion: 1, Cells: []store.SealedCell{{}}}
	st, unlock, err := w.srv.refresh.lock(t.Context(), registrySubject(project, "ghcr.io"), w.srv.now)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := w.srv.convertRow(ctx, row); err == nil {
		t.Fatal("it did not wait")
	}
	w.srv.refresh.setPending(st, &pendingPair{})
	unlock()
	if ok, err := w.srv.convertRow(t.Context(), row); ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
}

// Until when the old keys open a backup of Deploybot's own database.
func TestOldKeysNeededUntil(t *testing.T) {
	f := newMVFixture(t)
	f.backUp()
	f.sweep()
	f.took()
	until := func() *time.Time {
		t.Helper()
		got, unknown, err := f.srv.oldKeysNeededUntil(t.Context())
		if err != nil || unknown {
			t.Fatal(err)
		}
		return got
	}
	db, err := f.mem.GetDatabase(t.Context(), f.sc.project.ID, "shop")
	if err != nil {
		t.Fatal(err)
	}
	runs, err := f.mem.ListStoredRuns(t.Context(), db.ID)
	if err != nil || len(runs) == 0 {
		t.Fatalf("%d backups, %v", len(runs), err)
	}
	f.srv.ServerHostID, f.srv.OwnDatabase.Name = db.HostID, "shop"
	if until() != nil {
		t.Fatal("before the conversion is done")
	}
	mark := func(at time.Time) {
		t.Helper()
		if err := f.mem.SaveServerSettings(t.Context(), map[string]seal.Sealed{lockConverted: {Nonce: make([]byte, 12), Ciphertext: make([]byte, 20), KeyVersion: 2}}, f.owner.ID, at); err != nil {
			t.Fatal(err)
		}
	}
	mark(runs[len(runs)-1].CreatedAt.Add(-time.Second))
	if got := until(); got != nil {
		t.Fatalf("only later backups: %v", got)
	}
	mark(runs[0].CreatedAt.Add(time.Second))
	if got, want := until(), runs[0].CreatedAt.Add(30*24*time.Hour); got == nil || !got.Equal(want) {
		t.Fatalf("%v, want %v", got, want)
	}
	f.srv.OwnDatabase.Name = "deploybot"
	if got := until(); got != nil {
		t.Fatalf("another database: %v", got)
	}
	// Its address does not open: nobody can tell.
	f.srv.Secrets = seal.NewKeeper(nil, kmstest.New(t).Client(t), 0)
	if got, unknown, err := f.srv.oldKeysNeededUntil(t.Context()); err != nil || got != nil || !unknown {
		t.Fatalf("%v %v %v", got, unknown, err)
	}
	mark(runs[len(runs)-1].CreatedAt.Add(-time.Second))
	if got, unknown, err := f.srv.oldKeysNeededUntil(t.Context()); err != nil || got != nil || unknown {
		t.Fatalf("only later backups: %v %v %v", got, unknown, err)
	}
}

func TestPictureKeyForms(t *testing.T) {
	aws := kmstest.New(t)
	_, key := newRecoveryKey(t)
	box, err := kitseal.Parse("k:" + base64.StdEncoding.EncodeToString(make([]byte, kitseal.KeyBytes)))
	if err != nil {
		t.Fatal(err)
	}
	k, id := seal.NewKeeper(nil, aws.Client(t), 0), uuid.New()
	texts := map[string]bool{}
	for range 2 {
		text, err := sealPictureKey(t.Context(), box, k, id, "file key")
		if err != nil {
			t.Fatal(err)
		}
		texts[text[:min(len(text), len(seal.TextPrefix))]] = true
		if got, err := openPictureKey(t.Context(), box, k, id, text); err != nil || got != "file key" {
			t.Fatalf("%q %v", got, err)
		}
		if _, err := openPictureKey(t.Context(), box, k, uuid.New(), text); err == nil {
			t.Fatal("opens for another picture")
		}
		if err := k.UseRecovery(key); err != nil {
			t.Fatal(err)
		}
	}
	if len(texts) != 2 || !texts[seal.TextPrefix] {
		t.Fatalf("%v", slices.Collect(maps.Keys(texts)))
	}
}
