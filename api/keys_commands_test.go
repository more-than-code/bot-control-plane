package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/google/uuid"

	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/kms/kmstest"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/internal/testuser"
	"github.com/more-than-code/product-kit/server/oauth/connect"
	kitseal "github.com/more-than-code/product-kit/server/seal"
)

const otherKMSKey = "arn:aws:kms:eu-central-1:444455556666:key/abcd1234-12ab-34cd-56ef-1234567890ab"

// keysHost is a host with a settings file, a database and AWS.
type keysHost struct {
	t        *testing.T
	mem      *memHost
	aws      map[string]*kmstest.Server
	key      *age.X25519Identity
	dir      string
	api, mig string
	old      *seal.Box
	pictures *kitseal.Box
	project  uuid.UUID
	user     uuid.UUID
	typed    string
	onScreen bool
	secrets  []string // every secret text there is
}

func newKeysHost(t *testing.T) *keysHost {
	t.Helper()
	ctx, now := t.Context(), time.Now().UTC()
	key, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	h := &keysHost{t: t, mem: &memHost{Mem: memstore.New()}, key: key, dir: t.TempDir(), typed: key.String(),
		aws: map[string]*kmstest.Server{kmstest.Key: kmstest.New(t), otherKMSKey: kmstest.NewNamed(t, otherKMSKey)}}
	raw := bytes.Repeat([]byte{7}, 32)
	secretsKey, sealKey := base64.StdEncoding.EncodeToString(raw), "a:"+base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{8}, 32))
	if h.old, err = seal.New(raw); err != nil {
		t.Fatal(err)
	}
	if h.pictures, err = kitseal.Parse(sealKey); err != nil {
		t.Fatal(err)
	}
	u, err := testuser.Google(ctx, h.mem.Mem, testuser.Person{Subject: "o", Email: "o@ex.com", Name: "O", At: now})
	if err != nil {
		t.Fatal(err)
	}
	org, err := h.mem.CreateOrg(ctx, u.ID, "Acme", "acme", "acme", now)
	if err != nil {
		t.Fatal(err)
	}
	p, err := h.mem.CreateProject(ctx, org.ID, u.ID, "Shop", "shop", now)
	if err != nil {
		t.Fatal(err)
	}
	h.project, h.user = p.ID, u.ID
	h.secrets = []string{"hunter-db", "hunter-migrate", "hunter-google", "hunter-mcp", secretsKey, sealKey, key.String()}
	h.api, h.mig = filepath.Join(h.dir, "api.env"), filepath.Join(h.dir, "migrate.env")
	h.writeFile(h.api, `# Deploybot's API
BOT_API_LISTEN=127.0.0.1:0

DATABASE_URL=postgres://api:hunter-db@example.invalid/deploybot
BOT_API_GOOGLE_CLIENT_ID=id
BOT_API_GOOGLE_CLIENT_SECRET=hunter-google
BOT_API_DEVICE_VERIFICATION_URI=http://127.0.0.1/device
BOT_API_AGENT_WS_URL=ws://127.0.0.1/agent/v1/ws
BOT_API_OAUTH_REDIRECT_URIS=http://127.0.0.1/callback
BOT_API_MCP_CLIENT_SECRET=hunter-mcp
BOT_SECRETS_KEY=`+secretsKey+`
BOT_SEAL_KEY=`+sealKey+`
BOT_KMS_KEY=`+kmstest.Key+`
BOT_KMS_ACCESS_KEY_ID=`+kmstest.AccessKeyID+`
BOT_KMS_SECRET_ACCESS_KEY=aws-login-secret
BOT_RECOVERY_RECIPIENT=`+key.Recipient().String()+"\n")
	h.writeFile(h.mig, "BOT_API_ORG_MAPPING_FILE=none\nBOT_API_MIGRATE_DATABASE_URL=postgres://mig:hunter-migrate@example.invalid/deploybot\n")
	return h
}

func (h *keysHost) writeFile(path, text string) {
	h.t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		h.t.Fatal(err)
	}
}

func (h *keysHost) text(path string) string {
	h.t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		h.t.Fatal(err)
	}
	return string(b)
}

func (h *keysHost) edit(path, key, value string) {
	h.t.Helper()
	f, err := readSettingsFile(path)
	if err != nil {
		h.t.Fatal(err)
	}
	if value == "" {
		f.remove(key)
	} else {
		f.set(key, value)
	}
	if err := f.write(); err != nil {
		h.t.Fatal(err)
	}
}

func (h *keysHost) client(cfg config.Config) (seal.Locker, error) {
	return h.aws[cfg.KMSKey].Client(h.t), nil
}

// run is one command. Its output and error never hold a secret.
func (h *keysHost) run(do func(hostTools, context.Context, []string) error, args ...string) (string, error) {
	h.t.Helper()
	var out bytes.Buffer
	err := do(hostTools{getenv: func(string) string { return "postgres://api:hunter-db@example.invalid/deploybot" },
		open:    func(context.Context, string) (hostStore, error) { return h.mem, nil },
		kms:     h.client,
		readKey: func(onScreen bool) (string, error) { h.onScreen = onScreen; return h.typed, nil }, out: &out}, h.t.Context(), args)
	all := out.String()
	if err != nil {
		all += err.Error()
	}
	for _, s := range h.secrets {
		if strings.Contains(all, s) {
			h.t.Fatalf("a secret in the output: %s", all)
		}
	}
	return out.String(), err
}

func (h *keysHost) mustRun(do func(hostTools, context.Context, []string) error, args ...string) string {
	h.t.Helper()
	out, err := h.run(do, args...)
	if err != nil {
		h.t.Fatalf("%v\n%s", err, out)
	}
	return out
}

// refused is a command that says why and changes no file.
func (h *keysHost) refused(why string, do func(hostTools, context.Context, []string) error, args ...string) {
	h.t.Helper()
	before := h.text(h.api) + h.text(h.mig)
	if out, err := h.run(do, args...); err == nil || !strings.Contains(err.Error(), why) {
		h.t.Fatalf("got %v, want %q\n%s", err, why, out)
	}
	if h.text(h.api)+h.text(h.mig) != before {
		h.t.Fatal("a refused command changed a file")
	}
}

func (h *keysHost) keeper(arn string) *seal.Keeper {
	h.t.Helper()
	k := seal.NewKeeper(h.old, h.aws[arn].Client(h.t), 0)
	if err := k.UseRecovery(h.key.Recipient().String()); err != nil {
		h.t.Fatal(err)
	}
	return k
}

// confirm does what the owner does on Server settings.
func (h *keysHost) confirm() {
	h.t.Helper()
	to := h.key.Recipient().String()
	v, err := h.keeper(kmstest.Key).Seal(h.t.Context(), seal.ServerSettingAAD("internal.recovery-key"), []byte(to))
	if err != nil {
		h.t.Fatal(err)
	}
	if err := h.mem.SwapServerSettings(h.t.Context(), []store.SettingSwap{{Name: "internal.recovery-key", New: &v}}, uuid.Nil, time.Now().UTC(), nil); err != nil {
		h.t.Fatal(err)
	}
}

func (h *keysHost) envValue(k *seal.Keeper, name, value string) {
	h.t.Helper()
	v, err := k.Seal(h.t.Context(), seal.EnvAAD(h.project.String(), "app", name), []byte(value))
	if err != nil {
		h.t.Fatal(err)
	}
	if _, _, err := h.mem.PutEnvKey(h.t.Context(), h.project, "app", store.EnvKeyPut{Key: name, Plain: "x", Nonce: v.Nonce, Ciphertext: v.Ciphertext, KeyVersion: v.KeyVersion}, h.user, time.Now().UTC()); err != nil {
		h.t.Fatal(err)
	}
}

func (h *keysHost) envRows() map[string]store.SealedRow {
	h.t.Helper()
	rows, err := h.mem.ListOldSealed(h.t.Context(), store.SealedEnvValues, []byte{}, nil, 100)
	if err != nil {
		h.t.Fatal(err)
	}
	out := map[string]store.SealedRow{}
	for _, r := range rows {
		out[r.ID[2]] = r
	}
	return out
}

func (h *keysHost) opens(k *seal.Keeper, name, want string) {
	h.t.Helper()
	r := h.envRows()[name]
	got, err := k.Open(h.t.Context(), seal.EnvAAD(r.ID[0], r.ID[1], r.ID[2]), seal.Sealed{Nonce: r.Cells[0].Nonce, Ciphertext: r.Cells[0].Ciphertext, KeyVersion: r.KeyVersion})
	if err != nil || string(got) != want {
		h.t.Fatalf("%s: %q %v", name, got, err)
	}
}

// started is what a server that starts with this file has.
func (h *keysHost) started(path string, migrateOnly bool) (config.Config, error) {
	h.t.Helper()
	f, err := readSettingsFile(path)
	if err != nil {
		h.t.Fatal(err)
	}
	getenv, err := openSettings(h.t.Context(), f.get, migrateOnly, h.client, slog.New(slog.DiscardHandler))
	if err != nil {
		return config.Config{}, err
	}
	return config.FromEnv(getenv, migrateOnly)
}

func (h *keysHost) mustStart(path string, migrateOnly bool) config.Config {
	h.t.Helper()
	cfg, err := h.started(path, migrateOnly)
	if err != nil {
		h.t.Fatal(err)
	}
	return cfg
}

func TestLockSettings(t *testing.T) {
	h := newKeysHost(t)
	before, beforeMigrate := h.mustStart(h.api, false), h.mustStart(h.mig, true)
	lock := hostTools.lockSettings

	h.refused("usage:", lock)
	h.refused("usage:", lock, "--force", h.api)
	h.refused("can't be opened", lock, filepath.Join(h.dir, "nothing"))
	h.refused("BOT_KMS_KEY is not in", lock, h.mig)
	h.refused("not confirmed", lock, h.api, h.mig)
	h.confirm()
	h.aws[kmstest.Key].Fail("DisabledException")
	h.refused("refuses", lock, h.api, h.mig)
	h.aws[kmstest.Key].Fail("")

	out := h.mustRun(lock, h.api, h.mig)
	for _, want := range []string{"api.env: locked DATABASE_URL\n", "api.env: locked BOT_SECRETS_KEY\n", "migrate.env: locked BOT_API_MIGRATE_DATABASE_URL\n", "migrate.env: as in the API's file: BOT_KMS_KEY\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("%q is not in:\n%s", want, out)
		}
	}
	files := h.text(h.api) + h.text(h.mig)
	for _, s := range h.secrets {
		if strings.Contains(files, s) {
			t.Fatalf("a secret is still in the files")
		}
	}
	for _, line := range []string{"# Deploybot's API\nBOT_API_LISTEN=127.0.0.1:0\n\nDATABASE_URL=locked:v1:", "\nBOT_KMS_SECRET_ACCESS_KEY=aws-login-secret\n"} {
		if !strings.Contains(files, line) {
			t.Fatalf("missing: %q", line)
		}
	}
	if info, err := os.Stat(h.api); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal(info.Mode(), err)
	}
	if left, _ := filepath.Glob(filepath.Join(h.dir, ".settings-*")); len(left) > 0 {
		t.Fatal(left)
	}
	after := h.mustStart(h.api, false)
	if after.DatabaseURL != before.DatabaseURL || after.SecretsKey != before.SecretsKey || after.SealKey != before.SealKey ||
		after.GoogleClientSecret != before.GoogleClientSecret || after.MCPClientSecret != before.MCPClientSecret {
		t.Fatal("the API starts with other values")
	}
	if h.mustStart(h.mig, true).MigrateDatabaseURL != beforeMigrate.MigrateDatabaseURL {
		t.Fatal("--migrate starts with another address")
	}
	if out := h.mustRun(lock, h.api, h.mig); !strings.Contains(out, "Nothing to do") || h.text(h.api)+h.text(h.mig) != files {
		t.Fatal(out)
	}

	// A new login, in the other form: the other file follows, with one form only.
	login := filepath.Join(h.dir, "login")
	h.writeFile(login, "aws-login-secret\n")
	h.edit(h.api, "BOT_KMS_SECRET_ACCESS_KEY", "")
	h.edit(h.api, "BOT_KMS_SECRET_ACCESS_KEY_FILE", login)
	h.mustRun(lock, h.api, h.mig)
	if text := h.text(h.mig); strings.Contains(text, "BOT_KMS_SECRET_ACCESS_KEY=") || !strings.Contains(text, "BOT_KMS_SECRET_ACCESS_KEY_FILE="+login+"\n") {
		t.Fatal(text)
	}
	h.mustStart(h.mig, true)

	// A locked text belongs to its name.
	f, _ := readSettingsFile(h.api)
	google := f.get("BOT_API_GOOGLE_CLIENT_SECRET")
	h.edit(h.api, "BOT_API_MCP_CLIENT_SECRET", google)
	if _, err := h.started(h.api, false); err == nil || !strings.Contains(err.Error(), "BOT_API_MCP_CLIENT_SECRET is locked and does not open") {
		t.Fatal(err)
	}
	h.edit(h.api, "BOT_API_MCP_CLIENT_SECRET", google[:len(google)-5])
	if _, err := h.started(h.api, false); err == nil {
		t.Fatal("a damaged text was used")
	}
	h.edit(h.api, "BOT_API_MCP_CLIENT_SECRET", "")
	h.edit(h.api, "BOT_API_LISTEN", google)
	if _, err := h.started(h.api, false); err == nil || !strings.Contains(err.Error(), "BOT_API_LISTEN can't be locked") {
		t.Fatal(err)
	}
	h.edit(h.api, "BOT_API_LISTEN", "127.0.0.1:0")
	h.aws[kmstest.Key].Fail("AccessDeniedException")
	if _, err := h.started(h.api, false); err == nil || !strings.Contains(err.Error(), "refuses") {
		t.Fatal(err)
	}
}

// After a new recovery key, the command locks the settings again for it.
func TestLockSettingsForANewRecoveryKey(t *testing.T) {
	h := newKeysHost(t)
	h.confirm()
	h.mustRun(hostTools.lockSettings, h.api)
	f, _ := readSettingsFile(h.api)
	if old := oldLocks(f.get, h.keeper(kmstest.Key)); len(old) != 0 {
		t.Fatal(old)
	}
	next, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	h.key = next
	h.edit(h.api, "BOT_RECOVERY_RECIPIENT", next.Recipient().String())
	h.refused("not confirmed", hostTools.lockSettings, h.api)
	if _, err := h.mem.ClearServerSettings(t.Context(), []string{"internal.recovery-key"}); err != nil {
		t.Fatal(err)
	}
	h.confirm()
	f, _ = readSettingsFile(h.api)
	if old := oldLocks(f.get, h.keeper(kmstest.Key)); len(old) != 5 {
		t.Fatal(old)
	}
	h.mustRun(hostTools.lockSettings, h.api)
	f, _ = readSettingsFile(h.api)
	if old := oldLocks(f.get, h.keeper(kmstest.Key)); len(old) != 0 {
		t.Fatal(old)
	}
	h.mustStart(h.api, false)
}

func TestLockSettingsTakesOutTheOldKeys(t *testing.T) {
	h := newKeysHost(t)
	h.confirm()
	h.envValue(seal.NewKeeper(h.old, nil, 0), "A", "one")
	h.refused("1 of 2 saved values are still on the old keys", hostTools.lockSettings, "--remove-old-keys", h.api)
	h.envValue(h.keeper(kmstest.Key), "A", "one")
	// The replaced value is kept in the old form until it is converted.
	h.refused("still on the old keys", hostTools.lockSettings, "--remove-old-keys", h.api)
	kept, err := h.mem.ListOldSealed(t.Context(), store.SealedRetiredValues, []byte{}, nil, 10)
	if err != nil || len(kept) != 1 {
		t.Fatal(kept, err)
	}
	next := kept[0]
	v, err := h.keeper(kmstest.Key).Seal(t.Context(), seal.EnvAAD(h.project.String(), "app", "A"), []byte("one"))
	if err != nil {
		t.Fatal(err)
	}
	next.Cells, next.KeyVersion = []store.SealedCell{{Nonce: v.Nonce, Ciphertext: v.Ciphertext}}, v.KeyVersion
	if ok, err := h.mem.ReplaceSealed(t.Context(), kept[0], next); !ok || err != nil {
		t.Fatal(ok, err)
	}
	out := h.mustRun(hostTools.lockSettings, "--remove-old-keys", h.api)
	if !strings.Contains(out, "took out BOT_SECRETS_KEY\n") || !strings.Contains(out, "took out BOT_SEAL_KEY\n") {
		t.Fatal(out)
	}
	if cfg := h.mustStart(h.api, false); cfg.SecretsKey != "" || cfg.SealKey != "" || cfg.DatabaseURL == "" {
		t.Fatal("the old keys are still there")
	}
}

// connection is the one to Defect Drainer, saved with k and bound to binding, as
// the API saves it.
func (h *keysHost) connection(k *seal.Keeper, binding, token string) {
	h.t.Helper()
	plain, err := json.Marshal(map[string][]byte{"Binding": []byte(binding), "Secret": []byte(token)})
	if err != nil {
		h.t.Fatal(err)
	}
	v, err := k.Seal(h.t.Context(), seal.FeedbackConnectionAAD(), plain)
	if err != nil {
		h.t.Fatal(err)
	}
	h.connectionText(v.Text())
}

func (h *keysHost) connectionText(text string) {
	h.t.Helper()
	if _, err := h.mem.FeedbackConnection().Connect(h.t.Context(), connect.Connection{ID: "c1", ClientID: "c", SealedToken: text}); err != nil {
		h.t.Fatal(err)
	}
}

func (h *keysHost) connectionNow() string {
	h.t.Helper()
	c, err := h.mem.FeedbackConnection().Connection(h.t.Context())
	if err != nil || c == nil || c.ID != "c1" {
		h.t.Fatal(c, err)
	}
	return c.SealedToken
}

// The connection to Defect Drainer goes with the other values: to another key in
// AWS, and back to the seal key. One that is still on the seal key stays there.
func TestRelockMovesTheConnection(t *testing.T) {
	h := newKeysHost(t)
	h.savedValues()
	const binding, token = "connect\x00token\x00c1", "hunter-token"
	h.secrets = append(h.secrets, token)
	h.connection(h.keeper(kmstest.Key), binding, token)
	if out := h.mustRun(hostTools.checkSecrets); !strings.Contains(out, "feedback_connection: 1\n") {
		t.Fatal(out)
	}
	before := h.connectionNow()
	h.edit(h.api, "BOT_KMS_KEY", otherKMSKey)
	h.mustRun(hostTools.relock, h.api)
	moved, ok := seal.ParseText(h.connectionNow())
	if !ok || h.connectionNow() == before || !h.keeper(otherKMSKey).Current(moved) {
		t.Fatal("the connection is not on the new key")
	}
	for _, name := range kmsSettings {
		h.edit(h.api, name, "")
	}
	h.mustRun(hostTools.relock, h.api)
	text := h.connectionNow()
	if got, err := h.pictures.Open(text, binding); err != nil || got != token {
		t.Fatalf("%q %v", got, err)
	}

	h = newKeysHost(t)
	h.savedValues()
	h.connectionText(text)
	h.edit(h.api, "BOT_KMS_KEY", otherKMSKey)
	if out := h.mustRun(hostTools.relock, h.api); h.connectionNow() != text || !strings.Contains(out, "is on BOT_SEAL_KEY") || !strings.Contains(out, "The API moves it") {
		t.Fatal(out)
	}
	for _, name := range kmsSettings {
		h.edit(h.api, name, "")
	}
	if out := h.mustRun(hostTools.relock, h.api); h.connectionNow() != text || !strings.Contains(out, "is on BOT_SEAL_KEY") || strings.Contains(out, "The API moves it") {
		t.Fatal(out)
	}
}

func (h *keysHost) savedValues() {
	h.t.Helper()
	h.confirm()
	h.envValue(seal.NewKeeper(h.old, nil, 0), "OLD", "one")
	h.envValue(h.keeper(kmstest.Key), "NEW", "two")
}

func TestRelockWithAnotherKMSKey(t *testing.T) {
	h := newKeysHost(t)
	relock := hostTools.relock
	h.refused("not the recovery key in use", relock, h.api, h.mig)
	h.savedValues()
	h.mustRun(hostTools.lockSettings, h.api, h.mig)
	h.aws[kmstest.Key].Fail("DisabledException")
	h.edit(h.api, "BOT_KMS_KEY", otherKMSKey)

	h.refused("usage:", relock)
	h.typed = "not a key"
	h.refused("not a recovery key", relock, h.api)
	stranger, _ := age.GenerateX25519Identity()
	h.typed = stranger.String()
	h.refused("does not belong to this recovery key", relock, h.api)
	h.edit(h.api, "BOT_RECOVERY_RECIPIENT", stranger.Recipient().String())
	h.refused("does not open", relock, h.api)
	h.edit(h.api, "BOT_RECOVERY_RECIPIENT", h.key.Recipient().String())
	h.typed = h.key.String()

	if out := h.mustRun(relock, h.api, h.mig); !strings.Contains(out, "3 saved values are on the new keys") {
		t.Fatal(out)
	}
	k := h.keeper(otherKMSKey)
	h.opens(k, "OLD", "one")
	h.opens(k, "NEW", "two")
	if n, err := h.mem.CountSealed(t.Context(), k.Mark()); err != nil || n.Old != 0 || n.Total != 3 {
		t.Fatal(n, err)
	}
	if cfg := h.mustStart(h.api, false); !strings.Contains(cfg.DatabaseURL, "hunter-db") {
		t.Fatal("the API starts with another address")
	}
	h.mustStart(h.mig, true)
	// Again is harmless.
	if out := h.mustRun(relock, h.api, h.mig); !strings.Contains(out, "0 saved values") {
		t.Fatal(out)
	}
}

func TestRelockLeavesAWS(t *testing.T) {
	h := newKeysHost(t)
	h.savedValues()
	h.mustRun(hostTools.lockSettings, h.api, h.mig)
	h.aws[kmstest.Key].Fail("DisabledException")
	for _, name := range kmsSettings {
		h.edit(h.api, name, "")
	}
	out := h.mustRun(hostTools.relock, h.api, h.mig)
	if !strings.Contains(out, "2 saved values") || !strings.Contains(out, "plain text again") {
		t.Fatal(out)
	}
	k := seal.NewKeeper(h.old, nil, 0)
	h.opens(k, "OLD", "one")
	h.opens(k, "NEW", "two")
	if rows, err := h.mem.ServerSettings(t.Context()); err != nil || len(rows) != 0 {
		t.Fatal(slices.Collect(maps.Keys(rows)), err)
	}
	if strings.Contains(h.text(h.api)+h.text(h.mig), "locked:") || strings.Contains(h.text(h.mig), "BOT_KMS") {
		t.Fatal(h.text(h.mig))
	}
	h.mustStart(h.api, false)
	h.mustStart(h.mig, true)
}

// strangeValue saves app/ODD, which this recovery key does not open.
func (h *keysHost) strangeValue() {
	h.t.Helper()
	stranger, _ := age.GenerateX25519Identity()
	v, err := h.keeper(kmstest.Key).SealTo(h.t.Context(), stranger.Recipient().String(), seal.EnvAAD(h.project.String(), "app", "ODD"), []byte("three"))
	if err != nil {
		h.t.Fatal(err)
	}
	if _, _, err := h.mem.PutEnvKey(h.t.Context(), h.project, "app", store.EnvKeyPut{Key: "ODD", Plain: "x", Nonce: v.Nonce, Ciphertext: v.Ciphertext, KeyVersion: v.KeyVersion}, h.user, time.Now().UTC()); err != nil {
		h.t.Fatal(err)
	}
}

// A value that does not open is named, stays, and fails the command.
func TestRelockAndCheckNameWhatDoesNotOpen(t *testing.T) {
	h := newKeysHost(t)
	h.savedValues()
	h.strangeValue()
	name := "env_values/" + h.project.String() + "/app/ODD\n"
	before := h.envRows()
	out, err := h.run(hostTools.checkSecrets)
	if err == nil || !strings.Contains(out, "does not open: "+name) || !strings.Contains(out, "opens 2 of 4 saved values") || !strings.Contains(out, "1 are still on the server's old keys") {
		t.Fatalf("%v\n%s", err, out)
	}
	if after := h.envRows(); !bytes.Equal(after["NEW"].Cells[0].Ciphertext, before["NEW"].Cells[0].Ciphertext) {
		t.Fatal("a check changed a value")
	}
	h.edit(h.api, "BOT_KMS_KEY", otherKMSKey)
	if out, err := h.run(hostTools.relock, h.api); err == nil || !strings.Contains(out, "left as it is: "+name) {
		t.Fatalf("%v\n%s", err, out)
	}
	if !bytes.Equal(h.envRows()["ODD"].Cells[0].Ciphertext, before["ODD"].Cells[0].Ciphertext) {
		t.Fatal("the value was changed")
	}
	h.opens(h.keeper(otherKMSKey), "NEW", "two")
}

// Leaving AWS with a value that does not open: it is named, and the rest is done.
func TestRelockLeavesAWSWithoutOneValue(t *testing.T) {
	h := newKeysHost(t)
	h.savedValues()
	h.mustRun(hostTools.lockSettings, h.api)
	h.strangeValue()
	for _, name := range kmsSettings {
		h.edit(h.api, name, "")
	}
	out, err := h.run(hostTools.relock, h.api)
	if err == nil || !strings.Contains(err.Error(), "save those again") || !strings.Contains(out, "plain text again") || !strings.Contains(out, "/app/ODD\n") {
		t.Fatalf("%v\n%s", err, out)
	}
	if rows, err := h.mem.ServerSettings(t.Context()); err != nil || len(rows) != 0 {
		t.Fatal(slices.Collect(maps.Keys(rows)), err)
	}
	h.opens(seal.NewKeeper(h.old, nil, 0), "NEW", "two")
	h.mustStart(h.api, false)
}

// The recovery key may come as the file that age-keygen writes.
func TestReadKeyLine(t *testing.T) {
	for in, want := range map[string]string{
		"KEY\n": "KEY", " KEY ": "KEY", "": "", "# only a comment": "# only a comment",
		"# created: 2026-12-30T00:00:00Z\n# public key: age1x\nKEY\n": "KEY", "\n\r\nKEY\r\nmore\n": "KEY",
	} {
		if got, err := readKeyLine(strings.NewReader(in)); err != nil || got != want {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
}

// A pipe is no terminal, so relock does not read the key from it.
func TestHideInputNeedsATerminal(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if _, err := hideInput(r); !errors.Is(err, errNoTerminal) {
		t.Fatal(err)
	}
	h := newKeysHost(t)
	h.savedValues()
	h.edit(h.api, "BOT_KMS_KEY", otherKMSKey)
	if h.mustRun(hostTools.relock, h.api); !h.onScreen {
		t.Fatal("relock takes the key from a pipe")
	}
	if h.mustRun(hostTools.checkSecrets); h.onScreen {
		t.Fatal("check-secrets refuses a pipe")
	}
}

func TestCheckSecrets(t *testing.T) {
	h := newKeysHost(t)
	h.confirm()
	h.envValue(h.keeper(kmstest.Key), "A", "one")
	h.aws[kmstest.Key].Fail("DisabledException") // AWS is not asked
	if out := h.mustRun(hostTools.checkSecrets); out != "env_values: 1\nserver_settings: 1\nThe recovery key alone opens 2 of 2 saved values.\n" {
		t.Fatal(out)
	}
	h.refused("usage:", hostTools.checkSecrets, "x")
	h.typed = "x"
	h.refused("not a recovery key", hostTools.checkSecrets)
}

func TestSettingsFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.env")
	for _, bad := range []string{"A=1\nA=2\n", "A\n", " A=1\n", "A=1\r\n", "1A=1\n", "A=\x00\n", strings.Repeat("#", maxSettingsFile+1)} {
		if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := readSettingsFile(path); err == nil {
			t.Fatalf("read %.20q", bad)
		}
	}
	if err := os.WriteFile(path, []byte("A= x=y \n# B=1\nC=2"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.env")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readSettingsFile(link); err == nil {
		t.Fatal("followed a link")
	}
	f, err := readSettingsFile(path)
	if err != nil || f.get("A") != " x=y " || f.get("B") != "" || f.get("C") != "2" {
		t.Fatal(f, err)
	}
	f.set("C", "3")
	f.set("D", "4")
	if !f.remove("A") || f.remove("A") {
		t.Fatal("remove")
	}
	if err := os.WriteFile(path, []byte("A=other-text"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.write(); err == nil || !strings.Contains(err.Error(), "changed in the meantime") {
		t.Fatal(err)
	}
	if f, err = readSettingsFile(path); err != nil {
		t.Fatal(err)
	}
	f.set("C", "3")
	if err := f.write(); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "A=other-text\nC=3\n" {
		t.Fatalf("%q", got)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readSettingsFile(path); err == nil {
		t.Fatal("read a file that others can read")
	}
}
