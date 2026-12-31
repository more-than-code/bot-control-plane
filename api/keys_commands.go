package api

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"filippo.io/age"

	"github.com/more-than-code/bot-control-plane/api/internal/api"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/db"
	"github.com/more-than-code/bot-control-plane/api/internal/kms"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	kitseal "github.com/more-than-code/product-kit/server/seal"
)

// The commands about the server's keys, run by a person on the host
// (docs/spec-keys-in-kms.md; api/README.md, "Commands about the keys"). They
// print names and counts, never a value.

const (
	lockUsage   = "usage: deploybot-server lock-settings [--remove-old-keys] <the API's settings file> [<another settings file>...]"
	relockUsage = "usage: deploybot-server relock <the API's settings file> [<another settings file>...]"
	checkUsage  = "usage: deploybot-server check-secrets, with DATABASE_URL set and the recovery key typed or piped in"
)

// kmsSettings are what another file needs so that its locked settings open.
var kmsSettings = []string{"BOT_KMS_KEY", "BOT_KMS_ACCESS_KEY_ID", "BOT_KMS_SECRET_ACCESS_KEY", "BOT_RECOVERY_RECIPIENT"}

var oldKeySettings = []string{"BOT_SECRETS_KEY", "BOT_SECRETS_KEY_FILE", "BOT_SEAL_KEY", "BOT_SEAL_KEY_FILE"}

// hostTools is what the commands use of the machine.
type hostTools struct {
	getenv func(string) string
	open   func(context.Context, string) (hostStore, error)
	kms    func(config.Config) (seal.Locker, error)
	// readKey reads the recovery key. onScreen refuses anything but a terminal.
	readKey func(onScreen bool) (string, error)
	out     io.Writer
}

func newHostTools() hostTools {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	return hostTools{
		getenv: os.Getenv,
		open:   func(ctx context.Context, url string) (hostStore, error) { return db.Open(ctx, url) },
		kms:    kmsClient,
		readKey: func(onScreen bool) (string, error) {
			show, err := hideInput(os.Stdin)
			if errors.Is(err, errNoTerminal) && !onScreen {
				return readKeyLine(os.Stdin)
			}
			if errors.Is(err, errNoTerminal) {
				return "", errors.New("run this in a terminal (docker run -it), so that the recovery key is not shown")
			}
			if err != nil {
				return "", errors.New("the key can't be read without showing it")
			}
			defer show()
			fmt.Fprint(os.Stderr, "Recovery key (it is not shown): ")
			defer fmt.Fprintln(os.Stderr)
			return readKeyLine(os.Stdin)
		},
		out: os.Stdout,
	}
}

// readKeyLine is the first line that is neither empty nor a comment, as in the
// file that age-keygen writes.
func readKeyLine(r io.Reader) (string, error) {
	lines := bufio.NewReader(io.LimitReader(r, 4096))
	for {
		line, err := lines.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", errors.New("the recovery key could not be read")
		}
		line = strings.TrimSpace(line)
		if err != nil || line != "" && !strings.HasPrefix(line, "#") {
			return line, nil
		}
	}
}

// LockSettings is `deploybot-server lock-settings`.
func LockSettings(ctx context.Context, args []string) int {
	return exitCode(newHostTools().lockSettings(ctx, args))
}

// Relock is `deploybot-server relock`.
func Relock(ctx context.Context, args []string) int {
	return exitCode(newHostTools().relock(ctx, args))
}

// CheckSecrets is `deploybot-server check-secrets`.
func CheckSecrets(ctx context.Context, args []string) int {
	return exitCode(newHostTools().checkSecrets(ctx, args))
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	fmt.Fprintln(os.Stderr, "STOPPED: "+safeErr(err))
	return 1
}

func readSettingsFiles(paths []string) ([]*settingsFile, error) {
	var files []*settingsFile
	for _, path := range paths {
		f, err := readSettingsFile(path)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, nil
}

// copyKMS gives f the settings of the key in AWS that main has, in the same form,
// and returns the names of those it changed.
func copyKMS(main, f *settingsFile) []string {
	var names []string
	for _, name := range append([]string{"BOT_KMS_SECRET_ACCESS_KEY_FILE"}, kmsSettings...) {
		v := main.get(name)
		if f.get(name) == v {
			continue
		}
		if v == "" {
			f.remove(name)
		} else {
			f.set(name, v)
		}
		names = append(names, name)
	}
	return names
}

func writeAll(files []*settingsFile) error {
	for _, f := range files {
		if err := f.write(); err != nil {
			return err
		}
	}
	return nil
}

// openHostSettings opens the locked settings of a file with from.
func openHostSettings(ctx context.Context, getenv func(string) string, migrateOnly bool, from interface {
	Open(context.Context, seal.Ref, seal.Sealed) ([]byte, error)
}) (map[string]string, error) {
	locked, err := config.LockedSettings(getenv, migrateOnly)
	if err != nil {
		return nil, err
	}
	values := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(locked)) {
		plain, err := from.Open(ctx, seal.HostSettingAAD(name), locked[name])
		if err != nil {
			return nil, fmt.Errorf("%s is locked and does not open: %w", name, err)
		}
		values[name] = string(plain)
	}
	return values, nil
}

// openSettings is getenv with the locked settings opened. A server without any
// goes on as it is.
func openSettings(ctx context.Context, getenv func(string) string, migrateOnly bool, client func(config.Config) (seal.Locker, error), log *slog.Logger) (func(string) string, error) {
	locked, err := config.LockedSettings(getenv, migrateOnly)
	if err != nil || len(locked) == 0 {
		return getenv, err
	}
	cfg, err := config.KMSFromEnv(getenv)
	if err != nil {
		return nil, err
	}
	if !cfg.KMSConfigured() {
		return nil, fmt.Errorf("%s is locked, so BOT_KMS_KEY and its login must be set", slices.Min(slices.Collect(maps.Keys(locked))))
	}
	locker, err := client(cfg)
	if err != nil {
		return nil, err
	}
	keeper := seal.NewKeeper(nil, locker, 0)
	var values map[string]string
	err = checkKeys(ctx, func(ctx context.Context) (err error) {
		values, err = openHostSettings(ctx, getenv, migrateOnly, keeper)
		return err
	}, kmsWait, log)
	return config.WithValues(getenv, values), err
}

// oldLocks are the locked settings that are not for the keys in use, so that a
// recovery key confirmed later would not open them.
func oldLocks(getenv func(string) string, keeper *seal.Keeper) []string {
	if keeper.Mark() == nil {
		return nil
	}
	locked, _ := config.LockedSettings(getenv, false)
	maps.DeleteFunc(locked, func(_ string, v seal.Sealed) bool { return keeper.Current(v) })
	return slices.Sorted(maps.Keys(locked))
}

// oldBoxes are the server's old keys, nil where one is not set.
func oldBoxes(cfg config.Config) (*seal.Box, *kitseal.Box, error) {
	box, err := secretsBox(cfg)
	if err != nil || cfg.SealKey == "" && cfg.SealKeyFile == "" {
		return box, nil, err
	}
	key, err := config.LoadSealKey(cfg.SealKey, cfg.SealKeyFile)
	if err != nil {
		return nil, nil, err
	}
	pictures, err := kitseal.Parse(key)
	if err != nil {
		return nil, nil, errors.New("BOT_SEAL_KEY must be <id>:<key>, the key 32 random bytes in base64")
	}
	return box, pictures, nil
}

func (h hostTools) lockSettings(ctx context.Context, args []string) error {
	removeOld := len(args) > 0 && args[0] == "--remove-old-keys"
	if removeOld {
		args = args[1:]
	}
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return errors.New(lockUsage)
	}
	files, err := readSettingsFiles(args)
	if err != nil {
		return err
	}
	main := files[0]
	kmsCfg, err := config.KMSFromEnv(main.get)
	if err != nil {
		return err
	}
	if !kmsCfg.KMSConfigured() {
		return errors.New("BOT_KMS_KEY is not in the API's settings file, so nothing can be locked")
	}
	locker, err := h.kms(kmsCfg)
	if err != nil {
		return err
	}
	keeper := seal.NewKeeper(nil, locker, time.Minute)
	if err := keeper.Check(ctx); err != nil {
		return err
	}
	opened, err := openHostSettings(ctx, main.get, false, keeper)
	if err != nil {
		return err
	}
	cfg, err := config.FromEnv(config.WithValues(main.get, opened), false)
	if err != nil {
		return fmt.Errorf("this is not a settings file that the API starts with: %w", err)
	}
	pool, err := h.open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	// A key that nobody confirmed must not be the only way into these.
	confirmed, err := api.ConfirmedRecoveryKey(ctx, pool, keeper)
	if err != nil {
		return err
	}
	if confirmed != cfg.RecoveryRecipient {
		return errors.New("the recovery key in the file is not confirmed; the server's owner confirms it on Server settings first")
	}
	if err := keeper.UseRecovery(confirmed); err != nil {
		return err
	}
	var report, notes []string
	if removeOld {
		n, err := pool.CountSealed(ctx, keeper.Mark())
		if err != nil {
			return err
		}
		if n.Old > 0 {
			return fmt.Errorf("%d of %d saved values are still on the old keys, so those stay; Server settings shows the count", n.Old, n.Total)
		}
		for _, name := range oldKeySettings {
			if main.remove(name) {
				report = append(report, filepath.Base(main.path)+": took out "+name)
				if strings.HasSuffix(name, "_FILE") {
					notes = append(notes, "Delete the file that "+name+" named yourself.")
				}
			}
		}
		if _, err := config.FromEnv(config.WithValues(main.get, opened), false); err != nil {
			return fmt.Errorf("without the old keys the API does not start: %w", err)
		}
	}
	for _, f := range files {
		names, err := lockFile(ctx, f, keeper)
		if err != nil {
			return err
		}
		for _, name := range names {
			report = append(report, filepath.Base(f.path)+": locked "+name)
		}
		if f != main && (len(names) > 0 || f.get("BOT_KMS_KEY") != "") {
			for _, name := range copyKMS(main, f) {
				report = append(report, filepath.Base(f.path)+": as in the API's file: "+name)
			}
		}
		for _, name := range config.LockableSettings() {
			if f.get(name+"_FILE") != "" {
				notes = append(notes, filepath.Base(f.path)+": "+name+"_FILE names a file, which stays as it is")
			}
		}
	}
	if err := writeAll(files); err != nil {
		return err
	}
	for _, line := range append(report, notes...) {
		fmt.Fprintln(h.out, line)
	}
	if len(report) == 0 {
		fmt.Fprintln(h.out, "Nothing to do: every setting of the files that can be locked is locked.")
		return nil
	}
	fmt.Fprintln(h.out, "Done. Deploy the API again and see that it is healthy. Then remove the container before it and the one of the last migration: they keep the settings they were started with.")
	return nil
}

// lockFile locks every secret of f that is plain, or locked for other keys than
// those in use, and returns their names.
func lockFile(ctx context.Context, f *settingsFile, keeper *seal.Keeper) ([]string, error) {
	locked, err := config.LockedSettings(f.get, false)
	if err != nil {
		return nil, err
	}
	opened, err := openHostSettings(ctx, f.get, false, keeper)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, name := range config.LockableSettings() {
		plain := strings.TrimSpace(f.get(name))
		if v, ok := locked[name]; ok {
			if keeper.Current(v) {
				continue
			}
			plain = opened[name]
		}
		if plain == "" {
			continue
		}
		if err := sealSetting(ctx, f, keeper, name, plain); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, nil
}

// sealSetting puts plain into f, locked, after opening it once.
func sealSetting(ctx context.Context, f *settingsFile, keeper *seal.Keeper, name, plain string) error {
	ref := seal.HostSettingAAD(name)
	v, err := keeper.Seal(ctx, ref, []byte(plain))
	if err != nil {
		return err
	}
	again, err := keeper.Open(ctx, ref, v)
	if err != nil {
		return err
	}
	if string(again) != plain {
		return seal.ErrOpen
	}
	f.set(name, v.Text())
	return nil
}

func (h hostTools) recoveryKey(onScreen bool) (*age.X25519Identity, error) {
	text, err := h.readKey(onScreen)
	if err != nil {
		return nil, err
	}
	key, err := age.ParseX25519Identity(text)
	if err != nil {
		return nil, errors.New("this is not a recovery key; it begins with AGE-SECRET-KEY-1")
	}
	return key, nil
}

func (h hostTools) relock(ctx context.Context, args []string) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return errors.New(relockUsage)
	}
	files, err := readSettingsFiles(args)
	if err != nil {
		return err
	}
	main := files[0]
	kmsCfg, err := config.KMSFromEnv(main.get)
	if err != nil {
		return err
	}
	key, err := h.recoveryKey(true)
	if err != nil {
		return err
	}
	leave := !kmsCfg.KMSConfigured()
	if !leave && kmsCfg.RecoveryRecipient != key.Recipient().String() {
		return errors.New("BOT_RECOVERY_RECIPIENT in the file does not belong to this recovery key; a new one comes afterwards, on Server settings")
	}
	// Everything is opened before anything is changed.
	opened := make([]map[string]string, len(files))
	for i, f := range files {
		if opened[i], err = openHostSettings(ctx, f.get, false, api.RecoveryOpener{Key: key}); err != nil {
			return err
		}
	}
	cfg, err := config.FromEnv(config.WithValues(main.get, opened[0]), false)
	if err != nil {
		return fmt.Errorf("this is not a settings file that the API starts with: %w", err)
	}
	box, pictures, err := oldBoxes(cfg)
	if err != nil {
		return err
	}
	var locker seal.Locker
	if !leave {
		if locker, err = h.kms(kmsCfg); err != nil {
			return err
		}
	} else if box == nil || pictures == nil {
		return errors.New("without BOT_KMS_KEY the file needs BOT_SECRETS_KEY and BOT_SEAL_KEY")
	}
	keeper := seal.NewKeeper(box, locker, 0)
	if !leave {
		if err := errors.Join(keeper.Check(ctx), keeper.UseRecovery(kmsCfg.RecoveryRecipient)); err != nil {
			return err
		}
	}
	pool, err := h.open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	done, err := api.RelockSaved(ctx, pool, key, pictures, keeper)
	if err != nil {
		return fmt.Errorf("%w (%d values done; run this again to go on)", err, done.Done)
	}
	for i, f := range files {
		for _, name := range slices.Sorted(maps.Keys(opened[i])) {
			if leave {
				f.set(name, opened[i][name])
			} else if err := sealSetting(ctx, f, keeper, name, opened[i][name]); err != nil {
				return err
			}
		}
		if f == main || f.get("BOT_KMS_KEY") == "" {
			continue
		}
		copyKMS(main, f)
	}
	if err := writeAll(files); err != nil {
		return err
	}
	fmt.Fprintf(h.out, "%d saved values are on the new keys, and so are the locked settings of the files.\n", done.Done)
	for _, name := range done.Closed {
		fmt.Fprintln(h.out, "does not open, left as it is: "+name)
	}
	for _, name := range done.Changed {
		fmt.Fprintln(h.out, "changed in the meantime: "+name)
	}
	if done.SealKey {
		text := "The connection to Defect Drainer is on BOT_SEAL_KEY, stays there and was not opened: keep the key it was made with."
		if !leave {
			text += " The API moves it when it runs with BOT_FEEDBACK_URL."
		}
		fmt.Fprintln(h.out, text)
	}
	if leave {
		fmt.Fprintln(h.out, "Secrets are in the files in plain text again, because no AWS key opens them.")
	}
	if len(done.Changed) > 0 {
		return errors.New("the API was running; stop it and run this again")
	}
	if leave {
		if err := api.ForgetLocks(ctx, pool, time.Now().UTC()); err != nil {
			return err
		}
	}
	if !done.Whole() {
		return errors.New("some values are left, by the names above; everything else is done, so start the API and save those again")
	}
	fmt.Fprintln(h.out, "Done. Start the API, then make a new recovery key: this one was typed on a server.")
	return nil
}

func (h hostTools) checkSecrets(ctx context.Context, args []string) error {
	if len(args) > 0 {
		return errors.New(checkUsage)
	}
	key, err := h.recoveryKey(false)
	if err != nil {
		return err
	}
	url := strings.TrimSpace(h.getenv("DATABASE_URL"))
	if url == "" {
		return errors.New(checkUsage)
	}
	pool, err := h.open(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()
	got, err := api.CheckRecovery(ctx, pool, key)
	if err != nil {
		return err
	}
	opened := 0
	for _, table := range slices.Sorted(maps.Keys(got.Opened)) {
		fmt.Fprintf(h.out, "%s: %d\n", table, got.Opened[table])
		opened += got.Opened[table]
	}
	for _, name := range got.Closed {
		fmt.Fprintln(h.out, "does not open: "+name)
	}
	fmt.Fprintf(h.out, "The recovery key alone opens %d of %d saved values.\n", opened, opened+len(got.Closed)+got.Old)
	if got.Old > 0 {
		fmt.Fprintf(h.out, "%d are still on the server's old keys, which no recovery key opens.\n", got.Old)
	}
	if len(got.Closed) > 0 {
		return errors.New("some values do not open with this recovery key")
	}
	return nil
}

// kmsClient calls AWS with the login of cfg.
func kmsClient(cfg config.Config) (seal.Locker, error) {
	secret, err := config.LoadKMSSecret(cfg.KMSSecret, cfg.KMSSecretFile)
	if err != nil {
		return nil, err
	}
	c, err := kms.New(kms.Options{Key: cfg.KMSKey, AccessKeyID: cfg.KMSAccessKeyID, Secret: secret, Program: kmsProgram})
	if err != nil {
		return nil, err // never a nil client in the interface
	}
	return c, nil
}
