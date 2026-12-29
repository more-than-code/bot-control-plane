package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	metadataURL = "http://169.254.169.254/computeMetadata/v1/"
	kmsURL      = "https://cloudkms.googleapis.com/v1/"
	loggingURL  = "https://logging.googleapis.com/v2/entries:write"
	googleWait  = 10 * time.Second
	maxAnswer   = 64 << 10
)

// google is what the relay's server gets from Google: tokens that say who it
// is, signatures of the key it may use, and the log.
type google struct {
	client                  *http.Client
	metadata, kms, logging  string
	keyVersion              string
	project, instance, zone string // for the log, read once
}

func newGoogle(keyVersion string) *google {
	return &google{client: &http.Client{Timeout: googleWait}, metadata: metadataURL, kms: kmsURL, logging: loggingURL, keyVersion: keyVersion}
}

func (g *google) do(req *http.Request) ([]byte, error) {
	res, err := g.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		// The body may name the account; the status is enough to act on.
		return nil, fmt.Errorf("%s answered %d", req.URL.Host, res.StatusCode)
	}
	return body, nil
}

func (g *google) meta(ctx context.Context, path string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.metadata+path, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Metadata-Flavor", "Google")
	body, err := g.do(req)
	return strings.TrimSpace(string(body)), err
}

// identity is a new token that says which server this is, made for the API.
// The random part keeps Google from answering with the last one again.
func (g *google) identity(ctx context.Context, audience string) (string, error) {
	var b [16]byte
	_, _ = rand.Read(b[:])
	audience += "?n=" + base64.RawURLEncoding.EncodeToString(b[:])
	return g.meta(ctx, "instance/service-accounts/default/identity?format=full&audience="+url.QueryEscape(audience))
}

// call sends a request to a Google API as the server's service account.
func (g *google) call(ctx context.Context, method, address string, in, out any) error {
	raw, err := g.meta(ctx, "instance/service-accounts/default/token")
	if err != nil {
		return err
	}
	var token struct {
		Access string `json:"access_token"`
	}
	if err := json.Unmarshal([]byte(raw), &token); err != nil || token.Access == "" {
		return errors.New("no access token")
	}
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token.Access)
	req.Header.Set("Content-Type", "application/json")
	answer, err := g.do(req)
	if err != nil || out == nil {
		return err
	}
	return json.Unmarshal(answer, out)
}

// caSigner signs certificates with the key in Google Cloud KMS.
type caSigner struct {
	ctx context.Context
	g   *google
	pub ssh.PublicKey
}

// ca reads the key's public half and returns its signer.
func (g *google) ca(ctx context.Context) (*caSigner, error) {
	var out struct {
		PEM       string `json:"pem"`
		Algorithm string `json:"algorithm"`
	}
	if err := g.call(ctx, http.MethodGet, g.kms+g.keyVersion+"/publicKey", nil, &out); err != nil {
		return nil, err
	}
	block, _ := pem.Decode([]byte(out.PEM))
	if block == nil || out.Algorithm != "EC_SIGN_ED25519" {
		return nil, errors.New("the key is not an EC_SIGN_ED25519 key")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	raw, ok := parsed.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("the key is not an Ed25519 key")
	}
	pub, err := ssh.NewPublicKey(raw)
	if err != nil {
		return nil, err
	}
	return &caSigner{ctx, g, pub}, nil
}

func (c *caSigner) PublicKey() ssh.PublicKey { return c.pub }

// Sign has the key service sign data and checks the signature.
func (c *caSigner) Sign(_ io.Reader, data []byte) (*ssh.Signature, error) {
	sum := func(b []byte) string {
		return strconv.FormatUint(uint64(crc32.Checksum(b, crc32.MakeTable(crc32.Castagnoli))), 10)
	}
	in := map[string]string{"data": base64.StdEncoding.EncodeToString(data), "dataCrc32c": sum(data)}
	var out struct {
		Signature []byte `json:"signature"`
	}
	if err := c.g.call(c.ctx, http.MethodPost, c.g.kms+c.g.keyVersion+":asymmetricSign", in, &out); err != nil {
		return nil, err
	}
	sig := &ssh.Signature{Format: ssh.KeyAlgoED25519, Blob: out.Signature}
	if err := c.pub.Verify(data, sig); err != nil {
		return nil, errors.New("the key service's signature does not hold")
	}
	return sig, nil
}

// log writes one line to the project's log, outside Deploybot's reach. It
// holds no command and no output.
func (g *google) log(ctx context.Context, fields map[string]any) error {
	if g.project == "" {
		project, err := g.meta(ctx, "project/project-id")
		if err != nil {
			return err
		}
		if g.instance, err = g.meta(ctx, "instance/id"); err != nil {
			return err
		}
		if g.zone, err = g.meta(ctx, "instance/zone"); err != nil {
			return err
		}
		g.zone = g.zone[strings.LastIndex(g.zone, "/")+1:]
		g.project = project
	}
	return g.call(ctx, http.MethodPost, g.logging, map[string]any{
		"logName":  "projects/" + g.project + "/logs/deploybot-relay",
		"resource": map[string]any{"type": "gce_instance", "labels": map[string]string{"project_id": g.project, "instance_id": g.instance, "zone": g.zone}},
		"entries":  []any{map[string]any{"severity": "NOTICE", "jsonPayload": fields}},
	}, nil)
}
