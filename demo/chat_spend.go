package demo

import (
	"context"
	"sync"
	"time"

	"github.com/more-than-code/product-kit/server/usage"
)

// chatSpend is what the demo's two chats have cost together in a UTC day, in
// memory: one amount a day for both. The kit asks for each chat's costs under
// that chat's own name and gets the sum. A restart starts the day again.
type chatSpend struct {
	mu    sync.Mutex
	day   time.Time
	micro int64
}

func (s *chatSpend) Record(_ context.Context, r usage.Row) error {
	day := usage.Day(r.At).From
	s.mu.Lock()
	defer s.mu.Unlock()
	if day.After(s.day) {
		s.day, s.micro = day, 0
	}
	if day.Equal(s.day) {
		s.micro += r.CostMicroUSD
	}
	return nil
}

func (s *chatSpend) GroupSpentSince(_ context.Context, _ string, since time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.day.Before(usage.Day(since).From) {
		return 0, nil
	}
	return s.micro, nil
}

// SpentSince is for chats of people with an account. Nothing asks it here.
func (s *chatSpend) SpentSince(ctx context.Context, account string, since time.Time) (int64, error) {
	return s.GroupSpentSince(ctx, account, since)
}
