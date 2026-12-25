package objstore

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/more-than-code/product-kit/server/safefetch"
)

// TestSignVector is the worked example of the AWS documentation, "Authenticating
// Requests: Using Query Parameters". Its key pair is the documentation's own.
func TestSignVector(t *testing.T) {
	b := Bucket{Region: "us-east-1", KeyID: "AKIAIOSFODNN7EXAMPLE", Secret: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"}
	got := b.sign("GET", "examplebucket.s3.amazonaws.com", "/test.txt", time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC), 24*time.Hour)
	const want = "aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404"
	if !strings.HasSuffix(got, "&X-Amz-Signature="+want) {
		t.Fatalf("link %s", got)
	}
}

func TestLink(t *testing.T) {
	b := Bucket{Endpoint: "https://x.storage.supabase.co/storage/v1/s3", Region: "ap-southeast-2", Name: "backups", KeyID: "key1", Secret: "secret12"}
	now := time.Date(2026, 12, 25, 3, 4, 5, 0, time.UTC)
	u, err := url.Parse(b.Link("PUT", "a/b c.age", now, 15*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "x.storage.supabase.co" || u.EscapedPath() != "/storage/v1/s3/backups/a/b%20c.age" {
		t.Fatalf("%s %s", u.Host, u.EscapedPath())
	}
	if q := u.Query(); q.Get("X-Amz-Expires") != "900" || q.Get("X-Amz-Date") != "20261225T030405Z" {
		t.Fatalf("%v", q)
	}
	if b.Link("PUT", "a", now, time.Minute) == b.Link("GET", "a", now, time.Minute) || strings.Contains(b.Link("PUT", "a", now, time.Minute), "secret12") {
		t.Fatal("a link is not bound to its method, or holds the secret")
	}
	if q, _ := url.Parse(b.Link("PUT", "a", now, 100*24*time.Hour)); q.Query().Get("X-Amz-Expires") != "604800" {
		t.Fatal("a link outlives the longest signature")
	}
}

func TestCheck(t *testing.T) {
	good := Bucket{Endpoint: "https://s3.ap-southeast-2.amazonaws.com", Region: "ap-southeast-2", Name: "my-backups", KeyID: "AKIA1234", Secret: "abcdefgh+/="}
	if got := good.Check(); got != "" {
		t.Fatalf("good refused: %s", got)
	}
	for field, edit := range map[string]func(*Bucket){
		"endpoint": func(b *Bucket) { b.Endpoint += "/" },
		"region":   func(b *Bucket) { b.Region = "Sydney" },
		"bucket":   func(b *Bucket) { b.Name = "a/b" },
		"key_id":   func(b *Bucket) { b.KeyID = "a b c d" },
		"secret":   func(b *Bucket) { b.Secret = "with space 123" },
	} {
		b := good
		edit(&b)
		if got := b.Check(); got != field {
			t.Errorf("%s: got %q", field, got)
		}
	}
	for _, raw := range []string{"", "http://s3.example.com", "https://localhost", "https://s3.example.com:9000", "https://u:p@s3.example.com",
		"https://s3.example.com?x=1", "https://s3.example.com/#a", "https://s3.example.com/a/../b", "https://s3.example.com/%2e", "ftp://s3.example.com", "https://[::1]"} {
		if got, ok := CleanEndpoint(raw); ok {
			t.Errorf("%q accepted as %q", raw, got)
		}
	}
	if got, ok := CleanEndpoint(" https://S3.Example.com/base/ "); !ok || got != "https://s3.example.com/base" {
		t.Errorf("clean: %q %v", got, ok)
	}
}

type fixedResolver string

func (r fixedResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr(string(r))}, nil
}

// storage is a small S3 stand-in that checks nothing but the path.
func storage(t *testing.T, status int) (*Client, Bucket, map[string][]byte) {
	t.Helper()
	objects := map[string][]byte{}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		switch r.Method {
		case http.MethodPut:
			objects[r.URL.Path], _ = io.ReadAll(r.Body)
		case http.MethodDelete:
			delete(objects, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		default:
			body, ok := objects[r.URL.Path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write(body)
		}
	}))
	srv.StartTLS()
	t.Cleanup(srv.Close)
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	client := New(safefetch.Options{
		Resolver: fixedResolver("93.184.216.34"),
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		},
		TLS: &tls.Config{RootCAs: roots},
	}, time.Now)
	return client, Bucket{Endpoint: "https://example.com", Region: "auto", Name: "bucket", KeyID: "key1", Secret: "marker-secret"}, objects
}

func TestClient(t *testing.T) {
	ctx := context.Background()
	c, b, objects := storage(t, 0)
	if err := c.Try(ctx, b, "org/check"); err != nil || len(objects) != 0 {
		t.Fatalf("try: %v, left %d objects", err, len(objects))
	}
	objects["/bucket/a"] = []byte("12345")
	if size, err := c.Size(ctx, b, "a"); err != nil || size != 5 {
		t.Fatalf("size %d %v", size, err)
	}
	if _, err := c.Size(ctx, b, "none"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing object: %v", err)
	}
	if err := c.Delete(ctx, b, "a"); err != nil || len(objects) != 0 {
		t.Fatalf("delete: %v", err)
	}
}

func TestClientErrorsHoldNoLink(t *testing.T) {
	ctx := context.Background()
	for status, want := range map[int]error{
		http.StatusForbidden:           ErrRefused,
		http.StatusNotFound:            ErrNoBucket,
		http.StatusInternalServerError: ErrUnavailable,
		http.StatusFound:               ErrUnavailable,
	} {
		c, b, _ := storage(t, status)
		if err := c.Try(ctx, b, "x"); !errors.Is(err, want) {
			t.Errorf("status %d: %v", status, err)
		}
	}
	_, b, _ := storage(t, 0)
	for name, c := range map[string]*Client{
		"private address": New(safefetch.Options{Resolver: fixedResolver("10.0.0.1")}, time.Now),
		"metadata":        New(safefetch.Options{Resolver: fixedResolver("169.254.169.254")}, time.Now),
	} {
		err := c.Try(ctx, b, "x")
		if !errors.Is(err, ErrBlocked) || strings.Contains(err.Error(), "example.com") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
