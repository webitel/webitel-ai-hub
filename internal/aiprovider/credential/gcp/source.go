// Package gcp turns the service account of an enterprise connection into
// the bearer token an adapter sends. Providers and tokens live in memory only.
//
// source.go caches one provider per connection version, token.go builds the
// provider that asks Google for a token.
package gcp

import (
	"context"
	"net/http"
	"sync/atomic"
	"time"

	"cloud.google.com/go/auth"
	"github.com/google/uuid"

	"github.com/webitel/webitel-go-kit/pkg/safemap"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// requestTimeout bounds one token request: callers of the same connection wait
// for it.
const requestTimeout = 10 * time.Second

// Source issues access tokens and caches them per connection version.
// It is safe for concurrent use.
type Source struct {
	client *http.Client
	now    func() time.Time
	cache  *safemap.SafeMap[key, *entry]
}

// key includes the connection version, so a request that still holds old
// credentials cannot replace the entry of the new ones.
type key struct {
	connID  uuid.UUID
	version int64
}

type entry struct {
	provider auth.TokenProvider
	project  string
	lastUsed atomic.Int64
}

// Option configures New.
type Option func(*Source)

// WithTransport sets the HTTP transport of token requests.
func WithTransport(rt http.RoundTripper) Option {
	return func(s *Source) { s.client.Transport = rt }
}

// New returns an empty Source.
func New(opts ...Option) *Source {
	s := &Source{
		client: &http.Client{
			Timeout: requestTimeout,
			// A redirect would post the signed assertion to another address.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		now:   time.Now,
		cache: safemap.New[key, *entry](nil),
	}

	for _, o := range opts {
		o(s)
	}

	return s
}

// Credential returns the bearer credential of a connection and the project of
// its service account. version is ai_connection.updated_at. sa is the service
// account itself, and it is read only on a cache miss.
func (s *Source) Credential(
	ctx context.Context, connID uuid.UUID, version time.Time, sa ServiceAccount,
) (aiprovider.Credential, string, error) {
	e, err := s.entry(key{connID: connID, version: version.UnixNano()}, sa)
	if err != nil {
		return aiprovider.Credential{}, "", err
	}

	tok, err := e.provider.Token(ctx)
	if err != nil {
		return aiprovider.Credential{}, "", mapError(err)
	}

	return aiprovider.NewCredential(aiprovider.CredentialBearer, tok.Value), e.project, nil
}

// EvictIdle drops entries unused for longer than idle, which also removes the
// private keys of deleted and rotated connections from the cache.
func (s *Source) EvictIdle(idle time.Duration) {
	deadline := s.now().Add(-idle).UnixNano()

	var stale []key

	// Remove inside Range would deadlock: Range holds the read lock.
	_ = s.cache.Range(func(k key, e *entry) error {
		if e.lastUsed.Load() < deadline {
			stale = append(stale, k)
		}

		return nil
	})

	for _, k := range stale {
		s.cache.Remove(k)
	}
}

func (s *Source) entry(k key, sa ServiceAccount) (*entry, error) {
	e, ok := s.cache.Get(k)
	if !ok {
		fresh, err := s.newEntry(sa)
		if err != nil {
			return nil, err
		}

		fresh.lastUsed.Store(s.now().UnixNano())
		// Concurrent callers may all build one; every one of them uses the winner.
		e, _ = s.cache.LoadOrStore(k, fresh)
	}

	e.lastUsed.Store(s.now().UnixNano())

	return e, nil
}
