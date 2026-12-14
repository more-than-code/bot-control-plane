package tools

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// localPlans holds confirmations this MCP server keeps itself, for writes
// the API accepts directly from a delegated session: upgrade_agent (api-v1
// v1.48, pendingUpgrades). A plan is bound to the caller (the SHA-256 of the
// caller's token, from auth.CallerKeyFromContext) and the idempotency key,
// waits the store's TTL for confirm, and is used once. A restart of the MCP
// server drops pending plans; the API holds no state for them.

const (
	// maxLocalPlans caps one store's pending plans.
	maxLocalPlans = 1000
	// maxLocalPlansPerCaller caps one caller's pending plans in one store.
	maxLocalPlansPerCaller = 10
	// maxUsedPerCaller caps the used-plan marks one caller keeps in one
	// store; the oldest goes first. Marks count toward no other cap, so a
	// caller who confirms often cannot fill the store (DD kl0j).
	maxUsedPerCaller = 10
)

type localPlan[T any] struct {
	caller  [32]byte
	key     string
	expires time.Time
	value   T
}

// usedPlan marks a plan confirm already took, until it would have expired,
// so a second confirm is told so instead of reaching the API (DD ez2c).
// refused is set when the API refused the action, so nothing started.
type usedPlan struct {
	caller  [32]byte
	expires time.Time
	at      time.Time
	refused bool
}

type localPlans[T any] struct {
	mu    sync.Mutex
	plans map[string]localPlan[T]
	used  map[string]usedPlan
	now   func() time.Time
	// ttl is how long a plan waits for confirm.
	ttl time.Duration
	// noun names the plans in the refusals ("upgrade " gives "too many
	// pending upgrade confirmations").
	noun string
	// usedHint follows "this confirmation was already used; " and names
	// where the outcome shows.
	usedHint string
}

func newLocalPlans[T any](ttl time.Duration, noun, usedHint string) *localPlans[T] {
	return &localPlans[T]{plans: map[string]localPlan[T]{}, used: map[string]usedPlan{}, now: time.Now, ttl: ttl, noun: noun, usedHint: usedHint}
}

// add stores value for caller and key under a new 43-character id (the
// confirmation_id pattern) and returns it with the expiry. Expired plans
// are dropped first; a full store, or a caller with
// maxLocalPlansPerCaller pending plans, refuses.
func (s *localPlans[T]) add(caller [32]byte, key string, value T) (string, time.Time, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", time.Time{}, err
	}
	id := base64.RawURLEncoding.EncodeToString(raw[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	mine := 0
	for k, v := range s.plans {
		if !now.Before(v.expires) {
			delete(s.plans, k)
			continue
		}
		if v.caller == caller {
			mine++
		}
	}
	for k, v := range s.used {
		if !now.Before(v.expires) {
			delete(s.used, k)
		}
	}
	if len(s.plans) >= maxLocalPlans {
		return "", time.Time{}, fmt.Errorf("too many pending %sconfirmations; try again later", s.noun)
	}
	if mine >= maxLocalPlansPerCaller {
		return "", time.Time{}, fmt.Errorf("too many pending %sconfirmations for you; confirm or let some expire (%d minutes)", s.noun, int(s.ttl/time.Minute))
	}
	expires := now.Add(s.ttl)
	s.plans[id] = localPlan[T]{caller: caller, key: key, expires: expires, value: value}
	return id, expires, nil
}

// take returns the plan for id. found is false for an id this store did
// not issue and for another caller's plan, which is left alone. A key
// mismatch keeps the plan; an expired plan is dropped; a plan already
// taken is refused until it would have expired.
func (s *localPlans[T]) take(caller [32]byte, id, key string) (value T, found bool, fail *mcp.CallToolResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u, ok := s.used[id]; ok && u.caller == caller {
		if !s.now().Before(u.expires) {
			delete(s.used, id)
			return value, true, toolError("conflict", "this confirmation expired; call the tool again for a new one")
		}
		if u.refused {
			return value, true, toolError("conflict", "this confirmation was refused and nothing started; call the tool again for a new plan")
		}
		return value, true, toolError("conflict", "this confirmation was already used; "+s.usedHint)
	}
	p, ok := s.plans[id]
	if !ok || p.caller != caller {
		return value, false, nil
	}
	if p.key != key {
		return value, true, toolError("conflict", "idempotency_key does not match the request that issued this confirmation")
	}
	if !s.now().Before(p.expires) {
		delete(s.plans, id)
		return value, true, toolError("conflict", "this confirmation expired; call the tool again for a new one")
	}
	delete(s.plans, id)
	s.markUsed(caller, id, p.expires)
	return p.value, true, nil
}

// markUsed records id as used for caller, dropping the caller's oldest
// marks past maxUsedPerCaller. The caller holds s.mu.
func (s *localPlans[T]) markUsed(caller [32]byte, id string, expires time.Time) {
	now := s.now()
	for {
		oldest, n := "", 0
		for k, v := range s.used {
			if v.caller != caller {
				continue
			}
			n++
			if oldest == "" || v.at.Before(s.used[oldest].at) {
				oldest = k
			}
		}
		if n < maxUsedPerCaller {
			break
		}
		delete(s.used, oldest)
	}
	s.used[id] = usedPlan{caller: caller, expires: expires, at: now}
}

// refused marks a used plan whose action the API refused, so a second
// confirm says nothing started.
func (s *localPlans[T]) refused(caller [32]byte, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u, ok := s.used[id]; ok && u.caller == caller {
		u.refused = true
		s.used[id] = u
	}
}
