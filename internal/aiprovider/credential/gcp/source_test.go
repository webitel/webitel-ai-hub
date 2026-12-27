package gcp

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// google stands in for the token endpoint.
type google struct {
	mu        sync.Mutex
	status    int
	expiresIn int
	delay     time.Duration
	err       error
	urls      []string
	bodies    []string
}

func (g *google) RoundTrip(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	_ = r.Body.Close()

	if err := r.Context().Err(); err != nil {
		return nil, err
	}

	g.mu.Lock()
	g.urls = append(g.urls, r.URL.String())
	g.bodies = append(g.bodies, string(body))
	n := len(g.urls)
	g.mu.Unlock()

	time.Sleep(g.delay)

	if g.err != nil {
		return nil, g.err
	}

	status, expiresIn := g.status, g.expiresIn
	if status == 0 {
		status = http.StatusOK
	}

	if expiresIn == 0 {
		expiresIn = 3600
	}

	out := fmt.Sprintf(`{"access_token":"tok-%d","token_type":"Bearer","expires_in":%d}`, n, expiresIn)
	if status != http.StatusOK {
		out = `{"error":"invalid_grant"}`
	}

	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(out)),
		Request:    r,
	}, nil
}

func (g *google) calls() int {
	g.mu.Lock()
	defer g.mu.Unlock()

	return len(g.urls)
}

func newPEM(t *testing.T) string {
	t.Helper()

	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatalf("MarshalPKCS8PrivateKey: %v", err)
	}

	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

// account returns a valid service account; change edits it before it is returned.
func account(t *testing.T, change func(*ServiceAccount)) ServiceAccount {
	t.Helper()

	sa := ServiceAccount{
		ProjectID:    "acme-ai",
		ClientEmail:  "hub@acme-ai.iam.gserviceaccount.com",
		PrivateKeyID: "kid-1",
		PrivateKey:   PrivateKey(newPEM(t)),
	}
	if change != nil {
		change(&sa)
	}

	return sa
}

var version = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

func TestCredential(t *testing.T) {
	t.Parallel()

	g := &google{}
	s := New(WithTransport(g))

	cred, project, err := s.Credential(context.Background(), uuid.New(), version, account(t, nil))
	if err != nil {
		t.Fatalf("Credential: %v", err)
	}

	if cred.Type != aiprovider.CredentialBearer || cred.Secret() != "tok-1" {
		t.Errorf("Credential type = %v, token matches = %t", cred.Type, cred.Secret() == "tok-1")
	}

	if project != "acme-ai" {
		t.Errorf("project = %q, want acme-ai", project)
	}

	if g.urls[0] != tokenURL {
		t.Errorf("token request went to %q, want %q", g.urls[0], tokenURL)
	}

	form, err := url.ParseQuery(g.bodies[0])
	if err != nil {
		t.Fatalf("ParseQuery: %v", err)
	}

	parts := strings.Split(form.Get("assertion"), ".")
	if len(parts) != 3 {
		t.Fatalf("assertion has %d parts, want 3", len(parts))
	}

	claims, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode claims: %v", err)
	}

	for _, want := range []string{tokenURL, scope, "hub@acme-ai.iam.gserviceaccount.com"} {
		if !strings.Contains(string(claims), want) {
			t.Errorf("claims lack %q", want)
		}
	}
}

func TestCredentialCaching(t *testing.T) {
	t.Parallel()

	g := &google{}
	s := New(WithTransport(g))
	id, other, sa := uuid.New(), uuid.New(), account(t, nil)

	get := func(connID uuid.UUID, v time.Time, sa ServiceAccount) string {
		cred, _, err := s.Credential(context.Background(), connID, v, sa)
		if err != nil {
			t.Fatalf("Credential: %v", err)
		}

		return cred.Secret()
	}

	first := get(id, version, sa)
	if get(id, version, ServiceAccount{}) != first || g.calls() != 1 {
		t.Errorf("second call was not served from the cache, calls = %d", g.calls())
	}

	if get(other, version, sa) == first {
		t.Error("two connections share a token")
	}

	rotated := get(id, version.Add(time.Second), sa)
	if rotated == first {
		t.Error("a new connection version reused the old token")
	}

	if get(id, version, ServiceAccount{}) != first || get(id, version.Add(time.Second), ServiceAccount{}) != rotated {
		t.Error("versions replaced each other")
	}
}

func TestCredentialConcurrent(t *testing.T) {
	t.Parallel()

	g := &google{delay: 50 * time.Millisecond}
	s := New(WithTransport(g))
	id, sa := uuid.New(), account(t, nil)

	var wg sync.WaitGroup

	for range 50 {
		wg.Go(func() {
			if _, _, err := s.Credential(context.Background(), id, version, sa); err != nil {
				t.Errorf("Credential: %v", err)
			}
		})
	}

	wg.Wait()

	if g.calls() != 1 {
		t.Errorf("token requests = %d, want 1", g.calls())
	}
}

func TestCredentialRefreshesExpiringToken(t *testing.T) {
	t.Parallel()

	// auth renews a token 225 seconds before it expires.
	tests := map[string]struct {
		expiresIn int
		requests  int
	}{
		"close to expiry": {expiresIn: 200, requests: 2},
		"still fresh":     {expiresIn: 600, requests: 1},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			g := &google{expiresIn: tt.expiresIn}
			s := New(WithTransport(g))
			id, sa := uuid.New(), account(t, nil)

			// Each call runs on a context that ends with it, as a request does.
			for range 2 {
				ctx, cancel := context.WithCancel(context.Background())

				_, _, err := s.Credential(ctx, id, version, sa)

				cancel()

				if err != nil {
					t.Fatalf("Credential: %v", err)
				}
			}

			if g.calls() != tt.requests {
				t.Errorf("token requests = %d, want %d", g.calls(), tt.requests)
			}
		})
	}
}

func TestEvictIdle(t *testing.T) {
	t.Parallel()

	g := &google{}
	s := New(WithTransport(g))
	now := version
	s.now = func() time.Time { return now }

	idle, busy, sa := uuid.New(), uuid.New(), account(t, nil)

	get := func(id uuid.UUID) {
		if _, _, err := s.Credential(context.Background(), id, version, sa); err != nil {
			t.Fatalf("Credential: %v", err)
		}
	}

	get(idle)
	get(busy)

	now = now.Add(2 * time.Hour)

	get(busy)
	s.EvictIdle(time.Hour)

	if s.cache.Len() != 1 {
		t.Fatalf("entries = %d, want 1", s.cache.Len())
	}

	get(busy)

	if g.calls() != 2 {
		t.Errorf("token requests = %d, want 2: the busy entry was dropped", g.calls())
	}
}
