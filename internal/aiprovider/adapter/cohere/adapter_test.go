package cohere

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

// vendor is a local Cohere that records what the adapter sent.
type vendor struct {
	t       *testing.T
	srv     *httptest.Server
	handler func(w http.ResponseWriter, path string, body map[string]any)

	mu       sync.Mutex
	paths    []string
	bodies   []map[string]any
	authHdrs []string
}

func newVendor(t *testing.T, h func(w http.ResponseWriter, path string, body map[string]any)) *vendor {
	t.Helper()

	v := &vendor{t: t, handler: h}

	v.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)

		var body map[string]any

		_ = json.Unmarshal(raw, &body)

		v.mu.Lock()

		v.paths = append(v.paths, r.URL.Path)
		v.bodies = append(v.bodies, body)
		v.authHdrs = append(v.authHdrs, r.Header.Get("Authorization"))
		v.mu.Unlock()

		v.handler(w, r.URL.Path, body)
	}))

	t.Cleanup(v.srv.Close)

	return v
}

func (v *vendor) calls() int {
	v.mu.Lock()
	defer v.mu.Unlock()

	return len(v.paths)
}

func (v *vendor) body(i int) map[string]any {
	v.mu.Lock()
	defer v.mu.Unlock()

	return v.bodies[i]
}

// resolve builds the client get asks the registry for, bound to the vendor.
func resolve[C any](
	t *testing.T, v *vendor,
	get func(*registry.Registry, aiprovider.Descriptor, aiprovider.Endpoint, aiprovider.Credential) (C, error),
	tier aiprovider.Tier, ep aiprovider.Endpoint,
) C {
	t.Helper()

	reg, err := registry.New(Consumer(v.srv.Client()), Enterprise(v.srv.Client()))
	if err != nil {
		t.Fatal(err)
	}

	if ep.BaseURL == "" {
		ep.BaseURL = v.srv.URL
	}

	c, err := get(reg, aiprovider.Descriptor{Provider: "cohere", Tier: tier}, ep,
		aiprovider.NewCredential(aiprovider.CredentialAPIKey, "secret-key"))
	if err != nil {
		t.Fatal(err)
	}

	return c
}

func TestRegister_BothTiersOfferLLMEmbedRerankOnly(t *testing.T) {
	t.Parallel()

	reg, err := registry.New(Consumer(http.DefaultClient), Enterprise(http.DefaultClient))
	if err != nil {
		t.Fatal(err)
	}

	for _, tier := range []aiprovider.Tier{aiprovider.TierConsumer, aiprovider.TierEnterprise} {
		d := aiprovider.Descriptor{Provider: "cohere", Tier: tier}

		if !reg.Supports(d, aiprovider.CapabilityTypeLLM) ||
			!reg.Supports(d, aiprovider.CapabilityTypeEmbedding) ||
			!reg.Supports(d, aiprovider.CapabilityTypeReranker) {
			t.Errorf("%s: missing a capability", tier)
		}

		if reg.Supports(d, aiprovider.CapabilityTypeTTS) ||
			reg.Supports(d, aiprovider.CapabilityTypeSTT) ||
			reg.Supports(d, aiprovider.CapabilityTypeRealtime) {
			t.Errorf("%s: TTS, STT and realtime must not be registered", tier)
		}
	}
}

func TestResolve_RejectsBadConnections(t *testing.T) {
	// Not parallel: it sets CO_API_KEY to prove the SDK fallback is never used.
	t.Setenv("CO_API_KEY", "host-key")

	reg, err := registry.New(Consumer(http.DefaultClient), Enterprise(http.DefaultClient))
	if err != nil {
		t.Fatal(err)
	}

	noKey := aiprovider.NewCredential(aiprovider.CredentialUnspecified, "k")
	key := aiprovider.NewCredential(aiprovider.CredentialAPIKey, "k")
	model := aiprovider.Endpoint{ModelName: "command-a-03-2025"}

	tests := []struct {
		name string
		tier aiprovider.Tier
		ep   aiprovider.Endpoint
		cred aiprovider.Credential
		want error
	}{
		{"empty key", aiprovider.TierConsumer, model, aiprovider.Credential{Type: aiprovider.CredentialAPIKey}, aiprovider.ErrAuthFailed},
		{"no credential", aiprovider.TierConsumer, model, aiprovider.Credential{}, aiprovider.ErrAuthFailed},
		{"bearer is not an api key", aiprovider.TierEnterprise, model, aiprovider.NewCredential(aiprovider.CredentialBearer, "t"), aiprovider.ErrAuthFailed},
		{"unspecified credential type", aiprovider.TierConsumer, model, noKey, aiprovider.ErrAuthFailed},
		{"no model", aiprovider.TierConsumer, aiprovider.Endpoint{}, key, aiprovider.ErrInvalidRequest},
		{"plain http base url", aiprovider.TierConsumer, aiprovider.Endpoint{ModelName: "m", BaseURL: "http://x.test"}, key, aiprovider.ErrInvalidRequest},
		{"consumer cannot turn storage off", aiprovider.TierConsumer, aiprovider.Endpoint{ModelName: "m", ProviderStorageDisabled: true}, key, aiprovider.ErrInvalidRequest},
	}

	for _, tt := range tests {
		_, err := reg.LLM(aiprovider.Descriptor{Provider: "cohere", Tier: tt.tier}, tt.ep, tt.cred)
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.want)
		}
	}

	// Enterprise accepts the storage policy: it is an account agreement.
	if _, err := reg.LLM(aiprovider.Descriptor{Provider: "cohere", Tier: aiprovider.TierEnterprise},
		aiprovider.Endpoint{ModelName: "m", ProviderStorageDisabled: true}, key); err != nil {
		t.Errorf("enterprise storage policy: %v", err)
	}
}
