// Package passkeytest is a software WebAuthn authenticator for tests: it
// answers the creation and request options the passkey service sends with
// the JSON a browser would post, signed with an ES256 key. Fields may be
// changed between calls to make bad answers (another origin, no user
// verification, a counter that goes backwards).
package passkeytest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/url"
)

// Authenticator is one passkey on one device.
type Authenticator struct {
	// Origin is what the client data says; RPID is hashed into the
	// authenticator data. New sets both from the console origin.
	Origin string
	RPID   string
	// UV is the user-verified flag (true by default).
	UV bool
	// BackupEligible and BackedUp are the BE and BS flags (synced passkey).
	BackupEligible bool
	BackedUp       bool
	// Count is the signature counter sent with the next answer; each
	// answer adds one first unless Count is fixed with FixedCount.
	Count      uint32
	FixedCount bool

	CredentialID []byte
	UserHandle   []byte
	key          *ecdsa.PrivateKey
}

// New makes an authenticator for consoleOrigin with a fresh key and id.
func New(consoleOrigin string) *Authenticator {
	u, err := url.Parse(consoleOrigin)
	if err != nil {
		panic(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	id := make([]byte, 32)
	if _, err := rand.Read(id); err != nil {
		panic(err)
	}
	return &Authenticator{Origin: u.Scheme + "://" + u.Host, RPID: u.Hostname(), UV: true, CredentialID: id, key: key}
}

var b64 = base64.RawURLEncoding

type options struct {
	Challenge string `json:"challenge"`
	User      struct {
		ID string `json:"id"`
	} `json:"user"`
}

func parse(raw []byte) options {
	var o options
	if err := json.Unmarshal(raw, &o); err != nil {
		panic(err)
	}
	return o
}

func (a *Authenticator) clientData(kind, challenge string) []byte {
	raw, _ := json.Marshal(map[string]any{"type": kind, "challenge": challenge, "origin": a.Origin, "crossOrigin": false})
	return raw
}

func (a *Authenticator) flags(attested bool) byte {
	f := byte(0x01) // UP
	if a.UV {
		f |= 0x04
	}
	if a.BackupEligible {
		f |= 0x08
	}
	if a.BackedUp {
		f |= 0x10
	}
	if attested {
		f |= 0x40
	}
	return f
}

func (a *Authenticator) next() uint32 {
	if !a.FixedCount {
		a.Count++
	}
	return a.Count
}

func (a *Authenticator) authData(attested bool) []byte {
	rp := sha256.Sum256([]byte(a.RPID))
	out := append([]byte{}, rp[:]...)
	out = append(out, a.flags(attested))
	out = binary.BigEndian.AppendUint32(out, a.next())
	if attested {
		out = append(out, make([]byte, 16)...) // AAGUID
		out = binary.BigEndian.AppendUint16(out, uint16(len(a.CredentialID)))
		out = append(out, a.CredentialID...)
		out = append(out, a.coseKey()...)
	}
	return out
}

// Register answers PublicKeyCredentialCreationOptions JSON with a
// "none" attestation, as navigator.credentials.create would.
func (a *Authenticator) Register(creationOptions []byte) []byte {
	o := parse(creationOptions)
	if h, err := b64.DecodeString(o.User.ID); err == nil {
		a.UserHandle = h
	}
	cd := a.clientData("webauthn.create", o.Challenge)
	att := cborMap(
		cborText("fmt"), cborText("none"),
		cborText("attStmt"), cborMap(),
		cborText("authData"), cborBytes(a.authData(true)),
	)
	raw, _ := json.Marshal(map[string]any{
		"id": b64.EncodeToString(a.CredentialID), "rawId": b64.EncodeToString(a.CredentialID), "type": "public-key",
		"response": map[string]any{
			"clientDataJSON":    b64.EncodeToString(cd),
			"attestationObject": b64.EncodeToString(att),
			"transports":        []string{"internal", "hybrid"},
		},
		"clientExtensionResults":  map[string]any{},
		"authenticatorAttachment": "platform",
	})
	return raw
}

// Assert answers PublicKeyCredentialRequestOptions JSON, as
// navigator.credentials.get would.
func (a *Authenticator) Assert(requestOptions []byte) []byte {
	o := parse(requestOptions)
	cd := a.clientData("webauthn.get", o.Challenge)
	ad := a.authData(false)
	h := sha256.Sum256(cd)
	digest := sha256.Sum256(append(append([]byte{}, ad...), h[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		panic(err)
	}
	raw, _ := json.Marshal(map[string]any{
		"id": b64.EncodeToString(a.CredentialID), "rawId": b64.EncodeToString(a.CredentialID), "type": "public-key",
		"response": map[string]any{
			"clientDataJSON":    b64.EncodeToString(cd),
			"authenticatorData": b64.EncodeToString(ad),
			"signature":         b64.EncodeToString(sig),
			"userHandle":        b64.EncodeToString(a.UserHandle),
		},
		"clientExtensionResults":  map[string]any{},
		"authenticatorAttachment": "platform",
	})
	return raw
}

func (a *Authenticator) coseKey() []byte {
	x := a.key.PublicKey.X.FillBytes(make([]byte, 32))
	y := a.key.PublicKey.Y.FillBytes(make([]byte, 32))
	return cborMap(
		[]byte{0x01}, []byte{0x02}, // kty: EC2
		[]byte{0x03}, []byte{0x26}, // alg: ES256 (-7)
		[]byte{0x20}, []byte{0x01}, // crv: P-256
		[]byte{0x21}, cborBytes(x),
		[]byte{0x22}, cborBytes(y),
	)
}

// A few CBOR items, enough for the attestation object and the COSE key.

func cborHead(major byte, n int) []byte {
	switch {
	case n < 24:
		return []byte{major<<5 | byte(n)}
	case n < 256:
		return []byte{major<<5 | 24, byte(n)}
	default:
		return []byte{major<<5 | 25, byte(n >> 8), byte(n)}
	}
}

func cborText(s string) []byte  { return append(cborHead(3, len(s)), s...) }
func cborBytes(b []byte) []byte { return append(cborHead(2, len(b)), b...) }

func cborMap(kv ...[]byte) []byte {
	out := cborHead(5, len(kv)/2)
	for _, item := range kv {
		out = append(out, item...)
	}
	return out
}
