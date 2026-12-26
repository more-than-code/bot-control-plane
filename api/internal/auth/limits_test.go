package auth

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
)

func TestUnknownPollsDoNotGrowTheMap(t *testing.T) {
	ctx := context.Background()
	svc := New(memstore.New(), config.Config{DeviceVerificationURI: "https://console.example/device"}, nil)
	for i := 0; i < 100; i++ {
		code := fmt.Sprintf("unknown-device-code-%d", i)
		if _, err := svc.PollDevice(ctx, code); !errors.Is(err, ErrExpiredToken) {
			t.Fatalf("poll %d: %v", i, err)
		}
	}
	svc.mu.Lock()
	n := len(svc.polls)
	svc.mu.Unlock()
	if n != 0 {
		t.Fatalf("poll map %d", n)
	}
	dc, err := svc.StartDevice(ctx, "cli")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PollDevice(ctx, dc.DeviceCode); !errors.Is(err, ErrPending) {
		t.Fatalf("known poll: %v", err)
	}
	svc.mu.Lock()
	n = len(svc.polls)
	svc.mu.Unlock()
	if n != 1 {
		t.Fatalf("known code did not take one slot: %d", n)
	}
}

func TestPollMapCap(t *testing.T) {
	ctx := context.Background()
	svc := New(memstore.New(), config.Config{DeviceVerificationURI: "https://console.example/device"}, nil)
	for i := 0; i < pollCap; i++ {
		dc, err := svc.StartDevice(ctx, "cli")
		if err != nil {
			t.Fatalf("start %d: %v", i, err)
		}
		if _, err := svc.PollDevice(ctx, dc.DeviceCode); !errors.Is(err, ErrPending) {
			t.Fatalf("poll %d: %v", i, err)
		}
	}
	svc.mu.Lock()
	n := len(svc.polls)
	svc.mu.Unlock()
	if n != pollCap {
		t.Fatalf("map %d", n)
	}
	dc, err := svc.StartDevice(ctx, "cli")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PollDevice(ctx, dc.DeviceCode); !errors.Is(err, ErrSlowDown) {
		t.Fatalf("over cap: %v", err)
	}
	if _, err := svc.PollDevice(ctx, "still-unknown"); !errors.Is(err, ErrExpiredToken) {
		t.Fatalf("unknown while full: %v", err)
	}
	svc.mu.Lock()
	n = len(svc.polls)
	svc.mu.Unlock()
	if n != pollCap {
		t.Fatalf("map grew to %d", n)
	}
}

func TestIPLimitsAreSeparate(t *testing.T) {
	now := time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)
	svc := New(memstore.New(), config.Config{}, func() time.Time { return now })
	for i := 0; i < deviceIPRule.Limit; i++ {
		if err := svc.AllowDeviceIP("203.0.113.8"); err != nil {
			t.Fatalf("code %d: %v", i, err)
		}
	}
	if err := svc.AllowDeviceIP("203.0.113.8"); !errors.Is(err, ErrIPLimited) {
		t.Fatalf("code over: %v", err)
	}
	for i := 0; i < tokenIPRule.Limit; i++ {
		if err := svc.AllowDeviceTokenIP("203.0.113.8"); err != nil {
			t.Fatalf("token %d: %v", i, err)
		}
	}
	if err := svc.AllowDeviceTokenIP("203.0.113.8"); !errors.Is(err, ErrIPLimited) {
		t.Fatalf("token over: %v", err)
	}
	if err := svc.AllowProviderIP("203.0.113.8"); err != nil {
		t.Fatalf("google: %v", err)
	}
}

// The limits count in fixed clock windows (the kit's ratelimit): a full
// minute frees on the next minute, not a minute after the first hit.
func TestIPLimitsUseClockWindows(t *testing.T) {
	now := time.Date(2026, 10, 14, 12, 0, 50, 0, time.UTC)
	svc := New(memstore.New(), config.Config{}, func() time.Time { return now })
	for i := 0; i < deviceIPRule.Limit; i++ {
		if err := svc.AllowDeviceIP("203.0.113.8"); err != nil {
			t.Fatalf("code %d: %v", i, err)
		}
	}
	if err := svc.AllowDeviceIP("203.0.113.8"); !errors.Is(err, ErrIPLimited) {
		t.Fatalf("over: %v", err)
	}
	if err := svc.AllowDeviceIP("198.51.100.9"); err != nil {
		t.Fatalf("other address: %v", err)
	}
	now = now.Add(10 * time.Second) // 12:01:00, a new window
	if err := svc.AllowDeviceIP("203.0.113.8"); err != nil {
		t.Fatalf("next window: %v", err)
	}
}

func TestInviteLimits(t *testing.T) {
	now := time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)
	svc := New(memstore.New(), config.Config{}, func() time.Time { return now })
	for i := 0; i < inviteUserRule.Limit; i++ {
		if err := svc.AllowInvite("u1", fmt.Sprintf("203.0.113.%d", i%2)); err != nil {
			t.Fatalf("invite %d: %v", i, err)
		}
	}
	if err := svc.AllowInvite("u1", "203.0.113.9"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("user over: %v", err)
	}
	// The refused call did not count for 203.0.113.9: it still has its whole limit.
	for i := 0; i < inviteIPRule.Limit; i++ {
		if err := svc.AllowInvite(fmt.Sprintf("v%d", i), "203.0.113.9"); err != nil {
			t.Fatalf("ip %d: %v", i, err)
		}
	}
	if err := svc.AllowInvite("fresh", "203.0.113.9"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("ip over: %v", err)
	}
	if err := svc.AllowInvite("", ""); err != nil {
		t.Fatalf("unknown caller: %v", err)
	}
}

func TestNormalizeAuth(t *testing.T) {
	str := func(s string) *string { return &s }
	cases := []struct {
		name string
		in   *string
		want string
		ok   bool
	}{
		{"absent", nil, "none", true},
		{"empty", str(""), "none", true},
		{"none", str("none"), "none", true},
		{"client_secret_post", str("client_secret_post"), "none", true},
		{"client_secret_basic", str("client_secret_basic"), "none", true},
		{"private_key_jwt", str("private_key_jwt"), "", false},
		{"unknown", str("made_up"), "", false},
	}
	for _, tc := range cases {
		got, ok := normalizeAuth(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("%s: got %q %v, want %q %v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

func TestRefusedAuthLabel(t *testing.T) {
	cases := map[string]string{
		"client_secret_jwt":           "client_secret_jwt",
		"private_key_jwt":             "private_key_jwt",
		"tls_client_auth":             "tls_client_auth",
		"self_signed_tls_client_auth": "self_signed_tls_client_auth",
		"made_up":                     "other",
		"https://leak.example/cb":     "other",
		"CLIENT_SECRET_POST":          "other",
		"Private_Key_JWT":             "other",
		" private_key_jwt":            "other",
	}
	for in, want := range cases {
		if got := refusedAuthLabel(in); got != want {
			t.Errorf("refusedAuthLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

// A rule's store full of live buckets still takes a new caller (the kit
// gives up a bucket under its limit, from server/v0.10.1), keeps refusing a
// caller already held at the limit, and never touches the other rules.
func TestFullRuleStoreTakesNewCallers(t *testing.T) {
	now := time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)
	svc := New(memstore.New(), config.Config{}, func() time.Time { return now })
	const maxBuckets = 20
	svc.limits = newLimiters(svc.now, maxBuckets)
	held := "203.0.113.5"
	for i := 0; i < oauthRegisterRule.Limit; i++ {
		if err := svc.AllowOAuthRegister(held); err != nil {
			t.Fatalf("held caller hit %d: %v", i, err)
		}
	}
	for i := 0; i < 3*maxBuckets; i++ {
		if err := svc.AllowOAuthRegister(fmt.Sprintf("2001:db8::%d", i)); err != nil {
			t.Fatalf("fresh caller %d refused by a full register store: %v", i, err)
		}
	}
	if err := svc.AllowOAuthRegister(held); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("caller at its limit after the flood: %v, want ErrRateLimited", err)
	}
	fresh := "198.51.100.7"
	checks := map[string]error{
		"device code":  svc.AllowDeviceIP(fresh),
		"device token": svc.AllowDeviceTokenIP(fresh),
		"google":       svc.AllowProviderIP(fresh),
		"authorize":    svc.AllowOAuthAuthorize(fresh),
		"token":        svc.AllowOAuthToken(fresh),
		"invite":       svc.AllowInvite("u1", fresh),
	}
	for name, err := range checks {
		if err != nil {
			t.Errorf("%s refused after the register store filled: %v", name, err)
		}
	}
}

func TestEveryRuleHasALimiter(t *testing.T) {
	l := newLimiters(time.Now, 0)
	if len(l) != len(limitRules) {
		t.Fatalf("limiters %d, rules %d (duplicate Kind?)", len(l), len(limitRules))
	}
}
