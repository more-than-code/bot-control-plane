// Package seal encrypts env values, registry tokens, and secret project
// files at rest, and derives the keyed env hash of a resolved env
// (agent-protocol v1.14). Plaintext, keys, and nonces are never logged.
//
// There are two forms. In the old one (Box, key version 1) one key of the server
// seals everything. In the new one (envelope.go, key version 2,
// docs/spec-keys-in-kms.md) each value has a small key of its own, locked by AWS
// KMS and by the recovery key. Keeper is what the server uses: it opens both and
// writes the one the server is set up for.
package seal

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"sort"
	"strconv"
)

// envHashInfo is the HKDF info of the env hash key (agent-protocol v1.14).
const envHashInfo = "deploybot env hash v1"

// KeyVersion marks the old form: one key of the server.
const KeyVersion = 1

// Ref says which stored value a ciphertext belongs to. Text is the binding text:
// a ciphertext copied to another record does not open there. Kind and Owner (the
// id of a project, an organization or a host) are what AWS's log shows.
type Ref struct{ Text, Kind, Owner string }

// The kinds.
const (
	KindEnv             = "env"
	KindFile            = "file"
	KindRegistry        = "registry"
	KindRegistryRefresh = "registry-refresh"
	KindHostFile        = "host-file"
	KindBackupStorage   = "backup-storage"
	KindDatabaseKey     = "database-key"
	KindSQLResult       = "sql-result"
	KindHostCommand     = "host-command"
	KindServerSetting   = "server-setting"
	KindPictureKey      = "picture-key"
	KindConnection      = "connection"
	KindHostSetting     = "host-setting"
)

// ownerServer is the owner of what belongs to the server itself.
const ownerServer = "server"

var (
	// ErrNoKey: this server has no key to seal or open with.
	ErrNoKey = errors.New("secrets key not configured")
	// ErrOpen: the value does not open: another key, another record, or changed
	// bytes.
	ErrOpen = errors.New("decrypt failed")

	errEncrypt = errors.New("encrypt failed")
)

// Box is an AES-256-GCM key. A nil Box means the key is not configured.
type Box struct {
	key []byte
}

// New rejects a key that is not 32 bytes.
func New(key []byte) (*Box, error) {
	if len(key) != 32 {
		return nil, errors.New("invalid secrets key")
	}
	cp := make([]byte, 32)
	copy(cp, key)
	return &Box{key: cp}, nil
}

// EnvAAD binds a ciphertext to one env value.
func EnvAAD(projectID, setName, key string) Ref {
	return Ref{projectID + "|" + setName + "|" + key, KindEnv, projectID}
}

// RegistryAAD binds a ciphertext to one registry host.
func RegistryAAD(projectID, host string) Ref {
	return Ref{projectID + "|registry|" + host, KindRegistry, projectID}
}

// RegistryRefreshAAD binds a GitHub refresh token to one registry host
// (api-v1 v1.43). It differs from RegistryAAD, so the access token and the
// refresh token ciphertexts cannot be swapped.
func RegistryRefreshAAD(projectID, host string) Ref {
	return Ref{"registry-refresh|" + projectID + "|" + host, KindRegistryRefresh, projectID}
}

// BackupStorageAAD binds a ciphertext to the key of one backup storage row
// (api-v1 v1.91).
func BackupStorageAAD(orgID, storageID string) Ref {
	return Ref{"backup-storage|" + orgID + "|" + storageID, KindBackupStorage, orgID}
}

// DatabaseKeyAAD binds a ciphertext to the backup key of one database
// (api-v1 v1.91).
func DatabaseKeyAAD(projectID, databaseID string) Ref {
	return Ref{"database-key|" + projectID + "|" + databaseID, KindDatabaseKey, projectID}
}

// SQLResultAAD binds a ciphertext to the rows of one SQL run (api-v1 v1.129).
func SQLResultAAD(runID string) Ref {
	return Ref{"sql-result|" + runID, KindSQLResult, runID}
}

// HostCommandAAD binds a ciphertext to one approved command on Deploybot's own
// server, with its output (api-v1 v1.145).
func HostCommandAAD(commandID string) Ref {
	return Ref{"host-command|" + commandID, KindHostCommand, commandID}
}

// ServerSettingAAD binds a ciphertext to one setting of the server saved in the
// console (api-v1 v1.118).
func ServerSettingAAD(name string) Ref {
	return Ref{"server-setting|" + name, KindServerSetting, ownerServer}
}

// HostSettingAAD binds a locked setting of the host's file to its name.
func HostSettingAAD(name string) Ref {
	return Ref{"host-setting|" + name, KindHostSetting, ownerServer}
}

// PictureKeyAAD binds a ciphertext to the key of one report picture (api-v1
// v1.144).
func PictureKeyAAD(pictureID string) Ref {
	return Ref{"picture-key|" + pictureID, KindPictureKey, ownerServer}
}

// FeedbackConnectionAAD binds a ciphertext to the connection to Defect Drainer.
// What Product Kit binds it to as well is inside.
func FeedbackConnectionAAD() Ref {
	return Ref{"connection|defect_drainer", KindConnection, ownerServer}
}

// FileAAD binds a ciphertext to one project file.
func FileAAD(projectID, name string) Ref {
	return Ref{projectID + "|file|" + name, KindFile, projectID}
}

// HostFileAAD binds a ciphertext to one version of one host config file
// (api-v1 v1.44).
func HostFileAAD(hostID, name string, version int) Ref {
	return Ref{"host-file|" + hostID + "|" + name + "|" + strconv.Itoa(version), KindHostFile, hostID}
}

// Seal returns a fresh 12-byte nonce and the ciphertext. The nonce is not
// inside the ciphertext.
func (b *Box) Seal(ref Ref, plain []byte) (nonce, ciphertext []byte, err error) {
	if b == nil {
		return nil, nil, ErrNoKey
	}
	return sealWith(b.key, []byte(ref.Text), plain)
}

// Open fails closed. The error does not include plaintext or the binding text.
func (b *Box) Open(ref Ref, nonce, ciphertext []byte) ([]byte, error) {
	if b == nil {
		return nil, ErrNoKey
	}
	return openWith(b.key, []byte(ref.Text), nonce, ciphertext)
}

func gcm(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func sealWith(key, bound, plain []byte) (nonce, ciphertext []byte, err error) {
	aead, err := gcm(key)
	if err != nil {
		return nil, nil, errEncrypt
	}
	nonce = make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, nil, errEncrypt
	}
	return nonce, aead.Seal(nil, nonce, plain, bound), nil
}

func openWith(key, bound, nonce, ciphertext []byte) ([]byte, error) {
	aead, err := gcm(key)
	if err != nil || len(nonce) != aead.NonceSize() {
		return nil, ErrOpen
	}
	plain, err := aead.Open(nil, nonce, ciphertext, bound)
	if err != nil {
		return nil, ErrOpen
	}
	return plain, nil
}

// EnvHash is the agent-protocol v1.14 env_hash of a resolved env: lowercase
// hex HMAC-SHA256 over "KEY=value\n" lines in byte order of KEY, keyed by
// HKDF-SHA256(secrets key, no salt, info envHashInfo). The key is derived
// from the secrets key, so the hash cannot be checked offline against a
// guessed value.
func (b *Box) EnvHash(env map[string]string) (string, error) {
	key, err := b.envHashKey()
	if err != nil {
		return "", err
	}
	return envHash(key, env), nil
}

func (b *Box) envHashKey() ([]byte, error) {
	if b == nil {
		return nil, ErrNoKey
	}
	key, err := hkdf.Key(sha256.New, b.key, nil, envHashInfo, sha256.Size)
	if err != nil {
		return nil, errors.New("env hash failed")
	}
	return key, nil
}

func envHash(key []byte, env map[string]string) string {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	mac := hmac.New(sha256.New, key)
	for _, k := range keys {
		mac.Write([]byte(k))
		mac.Write([]byte{'='})
		mac.Write([]byte(env[k]))
		mac.Write([]byte{'\n'})
	}
	return hex.EncodeToString(mac.Sum(nil))
}
