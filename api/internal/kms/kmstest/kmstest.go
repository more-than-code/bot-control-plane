// Package kmstest is a stand-in for AWS KMS in tests: one key, two calls, and the
// ways AWS can fail. It checks the encryption context as AWS does.
package kmstest

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/more-than-code/bot-control-plane/api/internal/kms"
)

// Key and AccessKeyID are made up.
const (
	Key         = "arn:aws:kms:ap-southeast-2:111122223333:key/1234abcd-12ab-34cd-56ef-1234567890ab"
	AccessKeyID = "AKIDEXAMPLEEXAMPLE00"
)

// Call is one call as AWS's log shows it.
type Call struct {
	Op, Agent string
	About     map[string]string
}

// Server answers like AWS.
type Server struct {
	http *httptest.Server
	aead cipher.AEAD

	arn string

	mu    sync.Mutex
	key   string
	fail  string
	wait  chan struct{}
	calls []Call
}

// New is a stand-in with a key of its own, named Key.
func New(t testing.TB) *Server {
	t.Helper()
	return NewNamed(t, Key)
}

// NewNamed is a stand-in whose key has another name.
func NewNamed(t testing.TB, arn string) *Server {
	t.Helper()
	raw := make([]byte, 32)
	rand.Read(raw)
	block, err := aes.NewCipher(raw)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{arn: arn, key: arn}
	if s.aead, err = cipher.NewGCM(block); err != nil {
		t.Fatal(err)
	}
	s.http = httptest.NewServer(s)
	t.Cleanup(func() {
		s.Answer()
		s.http.Close()
	})
	return s
}

// Client is a client of this stand-in.
func (s *Server) Client(t testing.TB) *kms.Client {
	t.Helper()
	c, err := kms.New(kms.Options{Key: s.arn, AccessKeyID: AccessKeyID, Secret: "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY", Program: "deploybot-test", Endpoint: s.http.URL + "/"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Fail has every call answered with an AWS error of this type, or with none for
// "".
func (s *Server) Fail(kind string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail = kind
}

// Silent has every call wait until Answer.
func (s *Server) Silent() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.wait == nil {
		s.wait = make(chan struct{})
	}
}

// Answer ends Silent.
func (s *Server) Answer() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.wait != nil {
		close(s.wait)
		s.wait = nil
	}
}

// OtherKey has the answers name another key.
func (s *Server) OtherKey() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.key = s.arn + "-other"
}

// NoKey has the answers name no key.
func (s *Server) NoKey() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.key = ""
}

// Calls are the calls so far.
func (s *Server) Calls() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Call(nil), s.calls...)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var in struct {
		KeyId             string
		Plaintext         []byte
		CiphertextBlob    []byte
		EncryptionContext map[string]string
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "bad", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	op := r.Header.Get("X-Amz-Target")
	s.calls = append(s.calls, Call{Op: op, Agent: r.UserAgent(), About: maps.Clone(in.EncryptionContext)})
	fail, wait, key := s.fail, s.wait, s.key
	s.mu.Unlock()
	if wait != nil {
		select {
		case <-wait:
		case <-r.Context().Done():
			return
		}
	}
	refuse := func(kind string) {
		status := http.StatusBadRequest
		if kind == "KMSInternalException" {
			status = http.StatusInternalServerError
		}
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"__type": "com.amazonaws.kms#" + kind, "message": "marker-aws-text"})
	}
	// Go writes a map's keys in order, so equal contexts have equal text.
	about, _ := json.Marshal(in.EncryptionContext)
	out := map[string]any{"KeyId": key}
	switch {
	case fail != "":
		refuse(fail)
		return
	case in.KeyId != s.arn:
		refuse("NotFoundException")
		return
	case op == "TrentService.Encrypt":
		nonce := make([]byte, s.aead.NonceSize())
		rand.Read(nonce)
		out["CiphertextBlob"] = s.aead.Seal(nonce, nonce, in.Plaintext, about)
	case op == "TrentService.Decrypt" && len(in.CiphertextBlob) > s.aead.NonceSize():
		n := s.aead.NonceSize()
		plain, err := s.aead.Open(nil, in.CiphertextBlob[:n], in.CiphertextBlob[n:], about)
		if err != nil {
			refuse("InvalidCiphertextException")
			return
		}
		out["Plaintext"] = plain
	default:
		refuse("InvalidCiphertextException")
		return
	}
	_ = json.NewEncoder(w).Encode(out)
}
