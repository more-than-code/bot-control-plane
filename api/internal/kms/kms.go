// Package kms asks AWS KMS to lock and open small keys (docs/spec-keys-in-kms.md).
// It knows two calls, Encrypt and Decrypt with one symmetric key. The key itself
// never leaves AWS.
//
// No error of this package holds a key, a small key, the login or AWS's own text.
package kms

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	// ErrUnreachable: AWS gave no usable answer. Trying again may help.
	ErrUnreachable = errors.New("AWS KMS does not answer")
	// ErrRefused: AWS refuses this login or this key: the key is disabled or
	// being deleted, or the login is revoked or used from another address.
	ErrRefused = errors.New("AWS KMS refuses the key or the login")
	// ErrLock: AWS answers, and this lock does not open: another key made it,
	// it was changed, or it belongs to another record.
	ErrLock = errors.New("AWS KMS does not open this lock")
)

// Down reports whether err says that AWS keeps a lock shut for now, which tells
// nothing about the value behind it.
func Down(err error) bool { return errors.Is(err, ErrUnreachable) || errors.Is(err, ErrRefused) }

// Technical guards, not settings: they keep a silent AWS from holding requests
// and an answer from filling the memory.
const (
	maxCalls    = 8               // at the same time
	callTimeout = 5 * time.Second // for one lock with its tries and its wait for a place
	maxTries    = 3
	firstWait   = 100 * time.Millisecond // before the second try, then three times that
	// quietTime is how long nothing is asked after AWS stayed silent for a
	// whole callTimeout, so that a page with many secrets waits once.
	quietTime = 5 * time.Second
	maxAnswer = 64 << 10
)

var (
	arnRe    = regexp.MustCompile(`^arn:aws:kms:([a-z]{2}(?:-[a-z]+)+-[0-9]{1,2}):[0-9]{12}:key/[A-Za-z0-9-]{1,64}$`)
	keyIDRe  = regexp.MustCompile(`^[A-Z0-9]{16,128}$`)
	secretRe = regexp.MustCompile(`^[A-Za-z0-9+/=]{16,128}$`)
)

// Options are the settings of a Client.
type Options struct {
	Key         string // the key's ARN (BOT_KMS_KEY)
	AccessKeyID string
	Secret      string
	// Program is the name AWS writes in its log beside each call.
	Program string
	// Endpoint replaces AWS's address. Tests only.
	Endpoint string
}

// Check is the first setting that cannot be right, by its variable's name, or
// "".
func (o Options) Check() string {
	switch {
	case !arnRe.MatchString(o.Key):
		return "BOT_KMS_KEY"
	case !keyIDRe.MatchString(o.AccessKeyID):
		return "BOT_KMS_ACCESS_KEY_ID"
	case !secretRe.MatchString(o.Secret):
		return "BOT_KMS_SECRET_ACCESS_KEY"
	}
	return ""
}

// ValidKey reports whether arn is the full name of a KMS key.
func ValidKey(arn string) bool { return arnRe.MatchString(arn) }

// Client locks and opens with one key. Safe for concurrent use.
type Client struct {
	opts   Options
	region string
	http   *http.Client
	places chan struct{}

	mu    sync.Mutex
	quiet time.Time // nothing is asked before this
}

// New checks the settings and asks nothing. Its error names a setting.
func New(o Options) (*Client, error) {
	if name := o.Check(); name != "" {
		return nil, errors.New(name + " is invalid")
	}
	c := &Client{opts: o, region: arnRe.FindStringSubmatch(o.Key)[1], places: make(chan struct{}, maxCalls)}
	if c.opts.Endpoint == "" {
		c.opts.Endpoint = "https://kms." + c.region + ".amazonaws.com/"
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = maxCalls
	c.http = &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return c, nil
}

// Key is the ARN of the key.
func (c *Client) Key() string { return c.opts.Key }

// Encrypt locks a small key. AWS opens it again only with the same about, which
// it also writes in its log: ids, never a name or a value.
func (c *Client) Encrypt(ctx context.Context, small []byte, about map[string]string) ([]byte, error) {
	out, err := c.call(ctx, "Encrypt", map[string]any{"KeyId": c.opts.Key, "Plaintext": small, "EncryptionContext": about})
	if err != nil {
		return nil, err
	}
	if len(out.CiphertextBlob) == 0 {
		return nil, ErrUnreachable
	}
	return out.CiphertextBlob, nil
}

// Decrypt opens a small key that Encrypt locked.
func (c *Client) Decrypt(ctx context.Context, lock []byte, about map[string]string) ([]byte, error) {
	out, err := c.call(ctx, "Decrypt", map[string]any{"KeyId": c.opts.Key, "CiphertextBlob": lock, "EncryptionContext": about})
	if err != nil {
		return nil, err
	}
	if len(out.Plaintext) == 0 {
		return nil, ErrUnreachable
	}
	return out.Plaintext, nil
}

type answer struct {
	KeyId          string
	CiphertextBlob []byte
	Plaintext      []byte
}

func (c *Client) call(ctx context.Context, op string, body map[string]any) (answer, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return answer{}, errors.New("AWS KMS request failed")
	}
	if c.isQuiet() {
		return answer{}, ErrUnreachable
	}
	own, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	select {
	case c.places <- struct{}{}:
		defer func() { <-c.places }()
	case <-own.Done():
		return answer{}, gaveUp(ctx)
	}
	wait := firstWait
	for try := 1; ; try++ {
		// Another call may have found out while this one waited for its place.
		if c.isQuiet() {
			return answer{}, ErrUnreachable
		}
		out, err := c.once(own, op, raw)
		if err == nil || !errors.Is(err, ErrUnreachable) {
			return out, err
		}
		if own.Err() != nil {
			if ctx.Err() == nil {
				c.beQuiet()
			}
			return answer{}, gaveUp(ctx)
		}
		if try == maxTries {
			return answer{}, err
		}
		select {
		case <-time.After(wait):
			wait *= 3
		case <-own.Done():
			return answer{}, gaveUp(ctx)
		}
	}
}

// gaveUp is the caller's own end, or AWS's silence.
func gaveUp(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return errors.Join(ErrUnreachable, err)
	}
	return ErrUnreachable
}

func (c *Client) isQuiet() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Before(c.quiet)
}

func (c *Client) beQuiet() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.quiet = time.Now().Add(quietTime)
}

func (c *Client) once(ctx context.Context, op string, body []byte) (answer, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.opts.Endpoint, bytes.NewReader(body))
	if err != nil {
		return answer{}, ErrUnreachable
	}
	req.Header.Set("Content-Type", "application/x-amz-json-1.1")
	req.Header.Set("User-Agent", c.opts.Program)
	req.Header.Set("X-Amz-Target", "TrentService."+op)
	sign(req, body, "kms", c.region, c.opts.AccessKeyID, c.opts.Secret, time.Now(), "content-type", "x-amz-target")
	resp, err := c.http.Do(req)
	if err != nil {
		return answer{}, ErrUnreachable
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return answer{}, ErrUnreachable
	}
	if resp.StatusCode != http.StatusOK {
		return answer{}, refusal(resp.StatusCode, raw)
	}
	var out answer
	if json.Unmarshal(raw, &out) != nil {
		return answer{}, ErrUnreachable
	}
	if out.KeyId == "" {
		return answer{}, ErrUnreachable
	}
	if out.KeyId != c.opts.Key {
		return answer{}, ErrLock
	}
	return out, nil
}

// refusal sorts AWS's error by its type; its text is dropped.
func refusal(status int, raw []byte) error {
	var e struct {
		Type string `json:"__type"`
	}
	_ = json.Unmarshal(raw, &e)
	kind := e.Type[strings.LastIndex(e.Type, "#")+1:]
	switch kind {
	case "InvalidCiphertextException", "IncorrectKeyException":
		return ErrLock
	case "ThrottlingException", "LimitExceededException", "RequestLimitExceeded",
		"DependencyTimeoutException", "KeyUnavailableException", "KMSInternalException":
		return ErrUnreachable
	}
	if status >= 500 || status == http.StatusTooManyRequests {
		return ErrUnreachable
	}
	if hint, ok := refusals[kind]; ok {
		return refused(hint)
	}
	return ErrRefused
}

// refusals is what is wrong when AWS refuses, for the owner's log.
var refusals = map[string]string{
	"UnrecognizedClientException":   "it does not know the login (BOT_KMS_ACCESS_KEY_ID)",
	"InvalidSignatureException":     "the login's secret is wrong (BOT_KMS_SECRET_ACCESS_KEY) or the server's clock is",
	"NotFoundException":             "it does not know the key (BOT_KMS_KEY)",
	"InvalidArnException":           "it does not know the key (BOT_KMS_KEY)",
	"DisabledException":             "the key is switched off (BOT_KMS_KEY)",
	"KMSInvalidStateException":      "the key is about to be deleted (BOT_KMS_KEY)",
	"InvalidKeyUsageException":      "the key is of another kind (BOT_KMS_KEY)",
	"UnsupportedOperationException": "the key is of another kind (BOT_KMS_KEY)",
	"AccessDeniedException":         "the login may not use the key from this address (BOT_KMS_KEY, BOT_KMS_ACCESS_KEY_ID)",
}

// refused is ErrRefused with what is wrong.
type refused string

func (r refused) Error() string      { return ErrRefused.Error() + ": " + string(r) }
func (refused) Is(target error) bool { return target == ErrRefused }

const (
	signAlgorithm = "AWS4-HMAC-SHA256"
	signStamp     = "20060102T150405Z"
)

// sign is AWS Signature Version 4 in the Authorization header, for a request to
// the path / without a query. It signs host, x-amz-date and the named headers,
// which are lower case and set on req.
func sign(req *http.Request, body []byte, service, region, keyID, secret string, now time.Time, headers ...string) {
	stamp := now.UTC().Format(signStamp)
	req.Header.Set("X-Amz-Date", stamp)
	// In the order of the alphabet, as the signature asks: the callers' names
	// are content-type (before host) and x-amz-target (after x-amz-date).
	var before, after []string
	for _, h := range headers {
		if h < "host" {
			before = append(before, h)
		} else {
			after = append(after, h)
		}
	}
	names := append(append(before, "host", "x-amz-date"), after...)
	var lines strings.Builder
	for _, name := range names {
		value := req.Header.Get(name)
		if name == "host" {
			value = req.URL.Host
		}
		lines.WriteString(name + ":" + value + "\n")
	}
	signed := strings.Join(names, ";")
	request := strings.Join([]string{req.Method, "/", "", lines.String(), signed, hash(body)}, "\n")
	scope := stamp[:8] + "/" + region + "/" + service + "/aws4_request"
	text := strings.Join([]string{signAlgorithm, stamp, scope, hash([]byte(request))}, "\n")
	key := []byte("AWS4" + secret)
	for _, part := range []string{stamp[:8], region, service, "aws4_request", text} {
		key = mac(key, part)
	}
	req.Header.Set("Authorization", signAlgorithm+" Credential="+keyID+"/"+scope+", SignedHeaders="+signed+", Signature="+hex.EncodeToString(key))
}

func hash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func mac(key []byte, text string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(text))
	return h.Sum(nil)
}
