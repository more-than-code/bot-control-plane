// Package relay is the program deploybot-relay (docs/spec-ssh-relay.md). It
// takes requests from the API and opens a session on a host only when a
// passkey of its own file approved exactly that session.
package relay

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"regexp"
	"strings"

	"github.com/go-webauthn/webauthn/protocol/webauthncose"
	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/relay/wire"
	"golang.org/x/crypto/ssh"
)

// File is what the relay knows. The person puts it on the server; nothing that
// comes over the connection changes it. None of it is secret.
type File struct {
	API      string    `json:"api"` // the API's origin
	RelayID  uuid.UUID `json:"relay_id"`
	RPID     string    `json:"rp_id"`  // the approval page's host
	Origin   string    `json:"origin"` // and its origin
	Passkeys []Passkey `json:"passkeys"`
	CAKey    string    `json:"ca_key"`  // the key version in Google Cloud KMS
	Address  string    `json:"address"` // the relay's own
	Hosts    []Host    `json:"hosts"`

	sum string // of the file's bytes
}

// Passkey is one that may approve sessions.
type Passkey struct {
	ID  string `json:"id"`  // the credential's id, unpadded base64url
	Key string `json:"key"` // its COSE public key, the same way
	raw []byte
}

// Fingerprint is the short name of the passkey, as the approval page shows it.
func (p Passkey) Fingerprint() string { return fingerprint(p.raw) }

func fingerprint(b []byte) string {
	sum := sha256.Sum256(b)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}

// Host is one host the relay may open a session on.
type Host struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Address string    `json:"address"` // ip:port
	HostKey string    `json:"host_key"`
	// Only is "", or wire.OnlyCommand for the server that runs Deploybot itself.
	Only string `json:"only,omitempty"`
	key  ssh.PublicKey
}

// maxFile bounds the relay's file.
const maxFile = 256 << 10

var caKeyPattern = regexp.MustCompile(`^projects/[a-z0-9-]+/locations/[a-z0-9-]+/keyRings/[A-Za-z0-9_-]+/cryptoKeys/[A-Za-z0-9_-]+/cryptoKeyVersions/[0-9]+$`)

// ParseFile reads and checks the relay's file. A field it does not know is an
// error: the person meant something by it.
func ParseFile(data []byte) (*File, error) {
	f := &File{}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(f); err != nil {
		return nil, fmt.Errorf("not the relay's file: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("not the relay's file: more than one value")
	}
	f.sum = fingerprint(data)
	if err := secureOrigin("api", f.API); err != nil {
		return nil, err
	}
	if err := secureOrigin("origin", f.Origin); err != nil {
		return nil, err
	}
	u, _ := url.Parse(f.Origin)
	addr, err := netip.ParseAddr(f.Address)
	switch {
	case f.RelayID == uuid.Nil:
		return nil, errors.New("relay_id is missing")
	case u.Hostname() != f.RPID:
		return nil, errors.New("rp_id must be the host of origin")
	case !caKeyPattern.MatchString(f.CAKey):
		return nil, errors.New("ca_key must be a key version of Google Cloud KMS")
	case err != nil || !addr.Is4():
		return nil, errors.New("address must be the relay's IPv4 address")
	case len(f.Passkeys) == 0:
		return nil, errors.New("passkeys is empty")
	case len(f.Hosts) == 0:
		return nil, errors.New("hosts is empty")
	}
	for i := range f.Passkeys {
		if err := f.Passkeys[i].read(); err != nil {
			return nil, fmt.Errorf("passkey %d: %w", i+1, err)
		}
	}
	seen := map[uuid.UUID]bool{}
	for i := range f.Hosts {
		h := &f.Hosts[i]
		if err := h.read(); err != nil {
			return nil, fmt.Errorf("host %d: %w", i+1, err)
		}
		if seen[h.ID] {
			return nil, fmt.Errorf("host %d is there twice", i+1)
		}
		seen[h.ID] = true
	}
	return f, nil
}

// secureOrigin accepts https://<host> and nothing after it.
func secureOrigin(field, text string) error {
	u, err := url.Parse(text)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Scheme+"://"+u.Host != text {
		return fmt.Errorf("%s must be https://<host>", field)
	}
	return nil
}

func (p *Passkey) read() error {
	id, err := base64.RawURLEncoding.DecodeString(p.ID)
	if err != nil || len(id) == 0 {
		return errors.New("id must be base64url")
	}
	if p.raw, err = base64.RawURLEncoding.DecodeString(p.Key); err != nil {
		return errors.New("key must be base64url")
	}
	if _, err := webauthncose.ParsePublicKey(p.raw); err != nil {
		return errors.New("key is not the public key of a passkey")
	}
	return nil
}

func (h *Host) read() error {
	addr, err := netip.ParseAddrPort(h.Address)
	if h.ID == uuid.Nil || err != nil || addr.Port() == 0 || addr.String() != h.Address {
		return errors.New("id or address (ip:port) is missing")
	}
	if h.Only != "" && h.Only != wire.OnlyCommand {
		return fmt.Errorf("only must be %q or left out", wire.OnlyCommand)
	}
	if !wire.Readable(h.Name, 100) {
		return errors.New("name is missing")
	}
	key, _, _, rest, err := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(h.HostKey)))
	if err != nil || key.Type() != ssh.KeyAlgoED25519 || len(rest) != 0 {
		return errors.New("host_key must be the host's ssh-ed25519 key")
	}
	h.key = key
	return nil
}

func (f *File) host(id uuid.UUID) *Host {
	for i := range f.Hosts {
		if f.Hosts[i].ID == id {
			return &f.Hosts[i]
		}
	}
	return nil
}
