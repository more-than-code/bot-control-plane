package registry

import (
	"net"
	"time"

	"github.com/more-than-code/product-kit/server/ratelimit"
)

// Lookup limits (api-v1 v1.16).
const (
	cacheTTL      = 60 * time.Second
	cacheMax      = 1024
	maxConcurrent = 32
)

// LookupRule is the per-user lookup limit (api-v1 v1.16): 20 a minute,
// counted by the API in fixed clock windows (the kit's ratelimit).
var LookupRule = ratelimit.Rule{Kind: "registry-lookup", Window: time.Minute, Limit: 20}

// publicHosts may be looked up without a stored registry.
var publicHosts = map[string]bool{
	"docker.io":           true,
	"ghcr.io":             true,
	"quay.io":             true,
	"gcr.io":              true,
	"registry.gitlab.com": true,
	"public.ecr.aws":      true,
	"mcr.microsoft.com":   true,
}

// Service is the API's lookup state: the guarded client, the result cache,
// and the global concurrency cap. The per-user limit is the API's
// (LookupRule).
type Service struct {
	Client *Client
	Cache  *Cache

	sem          chan struct{}
	allowPrivate bool
}

// NewService builds the production service from opts.
func NewService(opts Options) *Service {
	n := opts.Concurrency
	if n <= 0 {
		n = maxConcurrent
	}
	return &Service{
		Client:       New(opts),
		Cache:        NewCache(cacheTTL, cacheMax),
		sem:          make(chan struct{}, n),
		allowPrivate: opts.AllowPrivate,
	}
}

// HostAllowed reports whether host may be looked up: a stored host or a
// public one, and port 443 unless the service allows private targets.
func (s *Service) HostAllowed(host string, stored bool) bool {
	if !stored && !publicHosts[host] {
		return false
	}
	if _, port, err := net.SplitHostPort(host); err == nil && port != httpsPort && !s.allowPrivate {
		return false
	}
	return true
}

// Acquire takes one of the concurrent lookup slots without waiting.
// The caller runs release when ok.
func (s *Service) Acquire() (release func(), ok bool) {
	select {
	case s.sem <- struct{}{}:
		return func() { <-s.sem }, true
	default:
		return nil, false
	}
}
