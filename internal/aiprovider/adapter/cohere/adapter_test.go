package cohere

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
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
	uploads  []upload
}

// upload is the multipart form of one request: its fields and its one file.
type upload struct {
	fields      map[string]string
	filename    string
	contentType string
	data        []byte
}

// parseUpload reads a multipart body; it returns nil for any other request.
func parseUpload(contentType string, raw []byte) *upload {
	mt, params, err := mime.ParseMediaType(contentType)
	if err != nil || mt != "multipart/form-data" {
		return nil
	}

	up := &upload{fields: map[string]string{}}
	mr := multipart.NewReader(bytes.NewReader(raw), params["boundary"])

	for {
		part, err := mr.NextPart()
		if err != nil {
			return up
		}

		data, _ := io.ReadAll(part)

		if part.FileName() == "" {
			up.fields[part.FormName()] = string(data)

			continue
		}

		up.filename, up.contentType, up.data = part.FileName(), part.Header.Get("Content-Type"), data
	}
}

func newVendor(t *testing.T, h func(w http.ResponseWriter, path string, body map[string]any)) *vendor {
	t.Helper()

	v := &vendor{t: t, handler: h}

	v.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)

		var body map[string]any

		_ = json.Unmarshal(raw, &body)

		v.mu.Lock()

		if up := parseUpload(r.Header.Get("Content-Type"), raw); up != nil {
			v.uploads = append(v.uploads, *up)
		}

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

func (v *vendor) upload(i int) upload {
	v.mu.Lock()
	defer v.mu.Unlock()

	return v.uploads[i]
}

func (v *vendor) body(i int) map[string]any {
	v.mu.Lock()
	defer v.mu.Unlock()

	return v.bodies[i]
}

// resolve builds the client of capability C for the vendor.
func resolve[C any](t *testing.T, v *vendor, tier aiprovider.Tier, ep aiprovider.Endpoint) C {
	t.Helper()

	reg, err := registry.New(New(WithTransport(v.srv.Client().Transport)))
	if err != nil {
		t.Fatal(err)
	}

	if ep.BaseURL == "" {
		ep.BaseURL = v.srv.URL
	}

	c, err := registry.Resolve[C](reg,
		aiprovider.Descriptor{Provider: "cohere", Tier: tier}, ep,
		aiprovider.Credential{Kind: aiprovider.CredentialAPIKey, Secret: "secret-key"})
	if err != nil {
		t.Fatal(err)
	}

	return c
}

func TestRegister_BothTiersOfferLLMEmbedRerankTranscribeOnly(t *testing.T) {
	t.Parallel()

	reg, err := registry.New(New())
	if err != nil {
		t.Fatal(err)
	}

	for _, tier := range []aiprovider.Tier{aiprovider.TierConsumer, aiprovider.TierEnterprise} {
		d := aiprovider.Descriptor{Provider: "cohere", Tier: tier}

		if !registry.Supports[aiprovider.LLMClient](reg, d) ||
			!registry.Supports[aiprovider.EmbedClient](reg, d) ||
			!registry.Supports[aiprovider.RerankClient](reg, d) ||
			!registry.Supports[aiprovider.TranscribeClient](reg, d) {
			t.Errorf("%s: missing a capability", tier)
		}

		if registry.Supports[aiprovider.TTSClient](reg, d) ||
			registry.Supports[aiprovider.STTClient](reg, d) ||
			registry.Supports[aiprovider.RealtimeClient](reg, d) {
			t.Errorf("%s: TTS, STT and realtime must not be registered", tier)
		}
	}
}

func TestResolve_RejectsBadConnections(t *testing.T) {
	// Not parallel: it sets CO_API_KEY to prove the SDK fallback is never used.
	t.Setenv("CO_API_KEY", "host-key")

	reg, err := registry.New(New())
	if err != nil {
		t.Fatal(err)
	}

	key := aiprovider.Credential{Kind: aiprovider.CredentialAPIKey, Secret: "k"}
	model := aiprovider.Endpoint{EffectiveModel: "command-a-03-2025"}

	tests := []struct {
		name string
		tier aiprovider.Tier
		ep   aiprovider.Endpoint
		cred aiprovider.Credential
		want error
	}{
		{"empty key", aiprovider.TierConsumer, model, aiprovider.Credential{Kind: aiprovider.CredentialAPIKey}, aiprovider.ErrAuthFailed},
		{"no credential", aiprovider.TierConsumer, model, aiprovider.Credential{}, aiprovider.ErrAuthFailed},
		{"bearer is not an api key", aiprovider.TierEnterprise, model, aiprovider.Credential{Kind: aiprovider.CredentialBearer, Secret: "t"}, aiprovider.ErrAuthFailed},
		{"no model", aiprovider.TierConsumer, aiprovider.Endpoint{}, key, aiprovider.ErrInvalidRequest},
		{"plain http base url", aiprovider.TierConsumer, aiprovider.Endpoint{EffectiveModel: "m", BaseURL: "http://x.test"}, key, aiprovider.ErrInvalidRequest},
		{"consumer cannot promise zero retention", aiprovider.TierConsumer, aiprovider.Endpoint{EffectiveModel: "m", ZeroRetention: true}, key, aiprovider.ErrInvalidRequest},
	}

	for _, tt := range tests {
		_, err := registry.Resolve[aiprovider.LLMClient](reg, aiprovider.Descriptor{Provider: "cohere", Tier: tt.tier}, tt.ep, tt.cred)
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.want)
		}
	}

	// Enterprise accepts zero retention: it is an account agreement.
	if _, err := registry.Resolve[aiprovider.LLMClient](reg,
		aiprovider.Descriptor{Provider: "cohere", Tier: aiprovider.TierEnterprise},
		aiprovider.Endpoint{EffectiveModel: "m", ZeroRetention: true}, key); err != nil {
		t.Errorf("enterprise zero retention: %v", err)
	}
}
