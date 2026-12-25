// Package objstore signs links to one object of an S3-compatible storage and
// asks the storage for an object's size or to delete it (api-v1 v1.91). Every
// request is a signed link (AWS Signature Version 4 in the query), so what
// this package does itself and what it lets a container do is one code path.
//
// No error of this package holds a link, a key or the storage's own text.
package objstore

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/more-than-code/product-kit/server/safefetch"
)

var (
	// ErrRefused: the storage refused the key, or the key may not do this.
	ErrRefused = errors.New("the storage refused the key")
	// ErrNoBucket: a write found no such bucket.
	ErrNoBucket = errors.New("the storage has no such bucket")
	// ErrNotFound: the object is not there.
	ErrNotFound = errors.New("the object is not in the storage")
	// ErrBlocked: the endpoint is not https on a public address.
	ErrBlocked = errors.New("the storage endpoint is not a public https address")
	// ErrUnavailable: no usable answer; try again later.
	ErrUnavailable = errors.New("the storage did not answer")
)

const (
	// maxLinkLife is the longest a signature may live (SigV4).
	maxLinkLife = 7 * 24 * time.Hour
	// ownLinkLife is how long the links this package uses itself live.
	ownLinkLife = 5 * time.Minute
	// requestTimeout bounds one request of this package.
	requestTimeout = 10 * time.Second
	stampLayout    = "20060102T150405Z"
)

// Bucket is one bucket of a storage and the key that opens it.
type Bucket struct {
	Endpoint string
	Region   string
	Name     string
	KeyID    string
	Secret   string
}

var (
	regionRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	bucketRe = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	keyIDRe  = regexp.MustCompile(`^[A-Za-z0-9._-]{4,128}$`)
	secretRe = regexp.MustCompile(`^[A-Za-z0-9+/=._-]{8,256}$`)
	pathRe   = regexp.MustCompile(`^(/[A-Za-z0-9._-]+)*$`)
	hostRe   = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)+$`)
)

// CleanEndpoint is raw as it is stored, https://<host>[/path] with no
// trailing slash. ok is false for anything else: another scheme, a port, a
// user name, a query, or a host without a dot.
func CleanEndpoint(raw string) (string, bool) {
	if len(raw) > 200 {
		return "", false
	}
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return "", false
	}
	host := strings.ToLower(u.Host)
	if !hostRe.MatchString(host) || !pathRe.MatchString(u.EscapedPath()) || strings.Contains(u.Path, "..") {
		return "", false
	}
	return "https://" + host + u.Path, true
}

// Check returns the name of the first field that is not usable, or "". The
// secret is not checked when it is empty: the caller decides if it may be.
func (b Bucket) Check() string {
	clean, ok := CleanEndpoint(b.Endpoint)
	switch {
	case !ok || clean != b.Endpoint:
		return "endpoint"
	case !regionRe.MatchString(b.Region):
		return "region"
	case !bucketRe.MatchString(b.Name) || strings.Contains(b.Name, ".."):
		return "bucket"
	case !keyIDRe.MatchString(b.KeyID):
		return "key_id"
	case b.Secret != "" && !secretRe.MatchString(b.Secret):
		return "secret"
	}
	return ""
}

// Link is a signed link that allows method on key until now plus life, and
// nothing else. The bucket is in the path, which every S3-compatible
// service accepts.
func (b Bucket) Link(method, key string, now time.Time, life time.Duration) string {
	life = min(max(life, time.Second), maxLinkLife)
	u, _ := url.Parse(b.Endpoint)
	path := u.Path + "/" + b.Name + "/" + key
	return b.sign(method, u.Host, path, now.UTC(), life)
}

// sign is Signature Version 4 with the signature in the query and an
// unsigned payload. Only the host header is signed.
func (b Bucket) sign(method, host, path string, now time.Time, life time.Duration) string {
	stamp := now.Format(stampLayout)
	scope := stamp[:8] + "/" + b.Region + "/s3/aws4_request"
	path = escape(path, true)
	query := map[string]string{
		"X-Amz-Algorithm":     "AWS4-HMAC-SHA256",
		"X-Amz-Credential":    b.KeyID + "/" + scope,
		"X-Amz-Date":          stamp,
		"X-Amz-Expires":       strconv.Itoa(int(life / time.Second)),
		"X-Amz-SignedHeaders": "host",
	}
	names := make([]string, 0, len(query))
	for name := range query {
		names = append(names, name)
	}
	sort.Strings(names)
	pairs := make([]string, len(names))
	for i, name := range names {
		pairs[i] = name + "=" + escape(query[name], false)
	}
	canonicalQuery := strings.Join(pairs, "&")
	request := strings.Join([]string{method, path, canonicalQuery, "host:" + host, "", "host", "UNSIGNED-PAYLOAD"}, "\n")
	sum := sha256.Sum256([]byte(request))
	toSign := strings.Join([]string{"AWS4-HMAC-SHA256", stamp, scope, hex.EncodeToString(sum[:])}, "\n")
	key := []byte("AWS4" + b.Secret)
	for _, part := range []string{stamp[:8], b.Region, "s3", "aws4_request"} {
		key = mac(key, part)
	}
	return "https://" + host + path + "?" + canonicalQuery + "&X-Amz-Signature=" + hex.EncodeToString(mac(key, toSign))
}

func mac(key []byte, text string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(text))
	return h.Sum(nil)
}

// escape percent-encodes everything but the unreserved characters, as SigV4
// asks (net/url leaves more characters alone). A path keeps its slashes.
func escape(s string, path bool) string {
	const digits = "0123456789ABCDEF"
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9',
			c == '-', c == '.', c == '_', c == '~', path && c == '/':
			out.WriteByte(c)
		default:
			out.WriteByte('%')
			out.WriteByte(digits[c>>4])
			out.WriteByte(digits[c&15])
		}
	}
	return out.String()
}

// Client talks to storages. Make one and keep it.
type Client struct {
	http *http.Client
	now  func() time.Time
}

// New returns a Client. opts is zero in production: https on public
// addresses only, checked at connect. A redirect is always refused.
func New(opts safefetch.Options, now func() time.Time) *Client {
	opts.MaxRedirects = -1
	opts.Timeout = requestTimeout
	return &Client{http: safefetch.New(opts).HTTP(), now: now}
}

// Size is the stored size of key in bytes, or ErrNotFound.
func (c *Client) Size(ctx context.Context, b Bucket, key string) (int64, error) {
	resp, err := c.do(ctx, b, http.MethodHead, key, nil)
	if err != nil {
		return 0, err
	}
	switch {
	case resp.StatusCode == http.StatusOK && resp.ContentLength >= 0:
		return resp.ContentLength, nil
	case resp.StatusCode == http.StatusNotFound:
		return 0, ErrNotFound
	}
	return 0, statusErr(resp.StatusCode)
}

// Delete removes key. An object that is already gone is not an error.
func (c *Client) Delete(ctx context.Context, b Bucket, key string) error {
	resp, err := c.do(ctx, b, http.MethodDelete, key, nil)
	if err != nil {
		return err
	}
	if resp.StatusCode/100 == 2 || resp.StatusCode == http.StatusNotFound {
		return nil
	}
	return statusErr(resp.StatusCode)
}

// Try proves that the key can write, see and delete in the bucket, with one
// small object at key.
func (c *Client) Try(ctx context.Context, b Bucket, key string) error {
	body := []byte("Deploybot checks that it can write here.\n")
	resp, err := c.do(ctx, b, http.MethodPut, key, body)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusNotFound {
		return ErrNoBucket
	}
	if resp.StatusCode/100 != 2 {
		return statusErr(resp.StatusCode)
	}
	size, err := c.Size(ctx, b, key)
	if err != nil {
		return err
	}
	if size != int64(len(body)) {
		return ErrUnavailable
	}
	return c.Delete(ctx, b, key)
}

// do sends one request over a signed link and drops the body. The error of
// the HTTP client holds the link, so it never leaves this function.
func (c *Client) do(ctx context.Context, b Bucket, method, key string, body []byte) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, b.Link(method, key, c.now(), ownLinkLife), bytes.NewReader(body))
	if err != nil {
		return nil, ErrBlocked
	}
	resp, err := c.http.Do(req)
	if err != nil {
		var refused *safefetch.Error
		if errors.As(err, &refused) {
			switch refused.Code {
			case safefetch.CodeBlockedAddress, safefetch.CodeInvalidURL, safefetch.CodeScheme:
				return nil, ErrBlocked
			}
		}
		return nil, ErrUnavailable
	}
	resp.Body.Close()
	return resp, nil
}

func statusErr(status int) error {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusBadRequest:
		return ErrRefused
	}
	return ErrUnavailable
}
