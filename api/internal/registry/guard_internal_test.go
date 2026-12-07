package registry

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

// The guard's own socket and dialer checks (TestDialerControlRechecksAddress,
// TestRealDialerRefusesLoopback) moved to the kit with the guard
// (product-kit server/safefetch, guard_internal_test.go).

// TestNewServiceGuardsByDefault is the main.go construction: no test hooks,
// AllowPrivate false, the system resolver. A loopback literal host is
// refused before any connection.
func TestNewServiceGuardsByDefault(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan struct{}, 1)
	go func() {
		if c, err := ln.Accept(); err == nil {
			accepted <- struct{}{}
			c.Close()
		}
	}()
	svc := NewService(Options{})
	_, _, err = svc.Client.Tags(context.Background(), Repo{Host: "127.0.0.1", Path: "app"})
	var re *Error
	if !errors.As(err, &re) || re.Code != CodeUnreachable {
		t.Fatalf("err %v", err)
	}
	if svc.HostAllowed("127.0.0.1:"+portOf(t, ln), true) {
		t.Fatal("a non-443 stored host is allowed")
	}
	select {
	case <-accepted:
		t.Fatal("connected")
	case <-time.After(50 * time.Millisecond):
	}
	if cap(svc.sem) != maxConcurrent {
		t.Fatalf("concurrency %d", cap(svc.sem))
	}
}

func portOf(t *testing.T, ln net.Listener) string {
	t.Helper()
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return port
}
