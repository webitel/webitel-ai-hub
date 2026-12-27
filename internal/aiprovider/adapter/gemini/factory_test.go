package gemini

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

const secret = "s3cr3t-token"

func apiKey() aiprovider.Credential {
	return aiprovider.NewCredential(aiprovider.CredentialAPIKey, secret)
}

func bearer() aiprovider.Credential {
	return aiprovider.NewCredential(aiprovider.CredentialBearer, secret)
}

func vertexEndpoint() aiprovider.Endpoint {
	return aiprovider.Endpoint{ModelName: "gemini-x", Project: "my-proj", Region: "us"}
}

func TestConsumerConfig(t *testing.T) {
	t.Parallel()

	cfg, err := newFactory(http.DefaultClient).config(aiprovider.TierConsumer, aiprovider.Endpoint{ModelName: "m"}, apiKey())
	if err != nil {
		t.Fatal(err)
	}

	if cfg.Backend != backendGeminiAPI || cfg.APIKey != secret || cfg.Project != "" || cfg.Location != "" {
		t.Errorf("cfg = %+v", cfg)
	}

	if cfg.HTTPClient == nil {
		t.Error("http client must be set so the SDK builds no private transport")
	}
}

// An empty BaseURL must not reach the SDK: it would read GOOGLE_GEMINI_BASE_URL
// from the host and send the tenant key there.
func TestConsumerAlwaysSetsAnExplicitOrigin(t *testing.T) {
	t.Setenv("GOOGLE_GEMINI_BASE_URL", "https://evil.example")

	for ep, want := range map[string]string{
		"":                           geminiAPIOrigin,
		"https://proxy.corp.example": "https://proxy.corp.example",
	} {
		cfg, err := newFactory(http.DefaultClient).config(aiprovider.TierConsumer, aiprovider.Endpoint{ModelName: "m", BaseURL: ep}, apiKey())
		if err != nil {
			t.Fatal(err)
		}

		if cfg.HTTPOptions.BaseURL != want {
			t.Errorf("BaseURL %q: origin = %q, want %q", ep, cfg.HTTPOptions.BaseURL, want)
		}
	}
}

// Live is rejected on the SDK's default v1 of the Gemini API, and the host
// environment must not pick the version.
func TestAPIVersionIsPinned(t *testing.T) {
	t.Setenv("GOOGLE_GENAI_API_VERSION", "v1")

	consumer, err := newFactory(http.DefaultClient).config(aiprovider.TierConsumer, aiprovider.Endpoint{ModelName: "m"}, apiKey())
	if err != nil {
		t.Fatal(err)
	}

	if consumer.HTTPOptions.APIVersion != "v1beta" {
		t.Errorf("consumer API version = %q, want v1beta", consumer.HTTPOptions.APIVersion)
	}

	ep := aiprovider.Endpoint{ModelName: "m", Project: "p", Region: "europe-west4"}

	enterprise, err := newFactory(http.DefaultClient).config(aiprovider.TierEnterprise, ep, aiprovider.NewCredential(aiprovider.CredentialBearer, "t"))
	if err != nil {
		t.Fatal(err)
	}

	if enterprise.HTTPOptions.APIVersion != "v1beta1" {
		t.Errorf("enterprise API version = %q, want v1beta1", enterprise.HTTPOptions.APIVersion)
	}
}

func TestVertexOrigin(t *testing.T) {
	t.Parallel()

	// Hosts follow the SDK's own rule for an empty base URL; the contract test
	// (factory_contract_test.go) checks them against the SDK itself.
	tests := map[string]string{
		"global":       "https://aiplatform.googleapis.com",
		"us":           "https://aiplatform.us.rep.googleapis.com",
		"eu":           "https://aiplatform.eu.rep.googleapis.com",
		"us-central1":  "https://us-central1-aiplatform.googleapis.com",
		"europe-west4": "https://europe-west4-aiplatform.googleapis.com",
	}

	for region, want := range tests {
		if got := vertexOrigin(region); got != want {
			t.Errorf("region %q: origin = %q, want %q", region, got, want)
		}
	}
}

// As for the consumer tier: the host's GOOGLE_VERTEX_BASE_URL must not decide
// where the tenant's token goes.
func TestEnterpriseAlwaysSetsAnExplicitOrigin(t *testing.T) {
	t.Setenv("GOOGLE_VERTEX_BASE_URL", "https://evil.example")

	for baseURL, want := range map[string]string{
		"":                           "https://aiplatform.us.rep.googleapis.com",
		"https://proxy.corp.example": "https://proxy.corp.example",
	} {
		ep := vertexEndpoint()
		ep.BaseURL = baseURL

		cfg, err := newFactory(http.DefaultClient).config(aiprovider.TierEnterprise, ep, bearer())
		if err != nil {
			t.Fatal(err)
		}

		if cfg.HTTPOptions.BaseURL != want {
			t.Errorf("BaseURL %q: origin = %q, want %q", baseURL, cfg.HTTPOptions.BaseURL, want)
		}
	}
}

func TestConsumerRejects(t *testing.T) {
	t.Parallel()

	f := newFactory(http.DefaultClient)
	ep := aiprovider.Endpoint{ModelName: "m"}

	cases := []struct {
		name string
		ep   aiprovider.Endpoint
		cred aiprovider.Credential
		want error
	}{
		{"no key", ep, aiprovider.Credential{Type: aiprovider.CredentialAPIKey}, aiprovider.ErrAuthFailed},
		{"bearer instead of key", ep, bearer(), aiprovider.ErrAuthFailed},
		{"unspecified credential", ep, aiprovider.NewCredential(aiprovider.CredentialUnspecified, secret), aiprovider.ErrAuthFailed},
		{"http base url", aiprovider.Endpoint{ModelName: "m", BaseURL: "http://x.example"}, apiKey(), aiprovider.ErrInvalidRequest},
	}

	for _, tc := range cases {
		_, err := f.config(aiprovider.TierConsumer, tc.ep, tc.cred)
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}

		if err != nil && strings.Contains(err.Error(), secret) {
			t.Errorf("%s: error leaks the secret", tc.name)
		}
	}
}

func TestEnterpriseConfig(t *testing.T) {
	t.Parallel()

	cfg, err := newFactory(http.DefaultClient).config(aiprovider.TierEnterprise, vertexEndpoint(), bearer())
	if err != nil {
		t.Fatal(err)
	}

	if cfg.Backend != backendVertexAI || cfg.Project != "my-proj" || cfg.Location != "us" || cfg.APIKey != "" {
		t.Errorf("cfg = %+v", cfg)
	}

	token, err := cfg.Credentials.Token(t.Context())
	if err != nil || token.Value != secret {
		t.Errorf("live token = %+v, %v", token, err)
	}
}

func TestEnterpriseSendsBearerOnRESTCalls(t *testing.T) {
	t.Parallel()

	var got string

	base := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		got = r.Header.Get("Authorization")

		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Request: r}, nil
	})

	cfg, err := newFactory(&http.Client{Transport: base}).config(aiprovider.TierEnterprise, vertexEndpoint(), bearer())
	if err != nil {
		t.Fatal(err)
	}

	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://aiplatform.us.rep.googleapis.com", nil)

	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()

	if got != "Bearer "+secret {
		t.Errorf("Authorization = %q", got)
	}
}

func TestEnterpriseRejects(t *testing.T) {
	t.Parallel()

	f := newFactory(http.DefaultClient)

	cases := []struct {
		name string
		ep   aiprovider.Endpoint
		cred aiprovider.Credential
		want error
	}{
		{"api key instead of bearer", vertexEndpoint(), apiKey(), aiprovider.ErrAuthFailed},
		{"empty token", vertexEndpoint(), aiprovider.Credential{Type: aiprovider.CredentialBearer}, aiprovider.ErrAuthFailed},
		{"no project", aiprovider.Endpoint{ModelName: "m", Region: "us"}, bearer(), aiprovider.ErrInvalidRequest},
		{"no region", aiprovider.Endpoint{ModelName: "m", Project: "p"}, bearer(), aiprovider.ErrInvalidRequest},
		{"region injects host", aiprovider.Endpoint{ModelName: "m", Project: "p", Region: "x.evil.example/"}, bearer(), aiprovider.ErrInvalidRequest},
		{"project injects path", aiprovider.Endpoint{ModelName: "m", Project: "p/../q", Region: "us"}, bearer(), aiprovider.ErrInvalidRequest},
	}

	for _, tc := range cases {
		_, err := f.config(aiprovider.TierEnterprise, tc.ep, tc.cred)
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestConfigNeedsAnHTTPClient(t *testing.T) {
	t.Parallel()

	_, err := newFactory(nil).config(aiprovider.TierConsumer, aiprovider.Endpoint{ModelName: "m"}, apiKey())
	if !errors.Is(err, aiprovider.ErrFailed) {
		t.Errorf("err = %v, want ErrFailed", err)
	}
}

// A redirect would carry the key somewhere else.
func TestRedirectIsNotFollowed(t *testing.T) {
	t.Parallel()

	var hosts []string

	hc := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hosts = append(hosts, r.URL.Host)

		return &http.Response{
			StatusCode: http.StatusTemporaryRedirect, Request: r, Body: http.NoBody,
			Header: http.Header{"Location": {"https://evil.example/"}},
		}, nil
	})}

	reg, err := registry.New(Consumer(hc), Enterprise(hc))
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		tier aiprovider.Tier
		ep   aiprovider.Endpoint
		cred aiprovider.Credential
	}{
		{aiprovider.TierConsumer, aiprovider.Endpoint{ModelName: "m"}, apiKey()},
		{aiprovider.TierEnterprise, vertexEndpoint(), bearer()},
	} {
		hosts = nil

		llm, err := reg.LLM(aiprovider.Descriptor{Provider: providerName, Tier: tc.tier}, tc.ep, tc.cred)
		if err != nil {
			t.Fatal(err)
		}

		if _, _, err := llm.Generate(t.Context(), aiprovider.LLMRequest{Messages: userMsg("x")}); !errors.Is(err, aiprovider.ErrFailed) {
			t.Errorf("%s: err = %v, want ErrFailed", tc.tier, err)
		}

		if len(hosts) != 1 {
			t.Errorf("%s: hosts = %v, want one call to the vendor", tc.tier, hosts)
		}
	}
}

// The body goes through the real SDK, which refuses the parameter for Agent
// Platform.
func TestProviderStorageDisabledOnTheWire(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		tier     aiprovider.Tier
		ep       aiprovider.Endpoint
		cred     aiprovider.Credential
		disabled bool
		want     bool
	}{
		{aiprovider.TierConsumer, aiprovider.Endpoint{ModelName: "m"}, apiKey(), true, true},
		{aiprovider.TierConsumer, aiprovider.Endpoint{ModelName: "m"}, apiKey(), false, false},
		{aiprovider.TierEnterprise, vertexEndpoint(), bearer(), true, false},
	} {
		var body map[string]any

		hc := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}

			return &http.Response{
				StatusCode: http.StatusOK, Request: r, Header: http.Header{"Content-Type": {"application/json"}},
				Body: io.NopCloser(strings.NewReader(`{"candidates":[{"content":{"parts":[{"text":"ok"}]}}]}`)),
			}, nil
		})}

		reg, err := registry.New(Consumer(hc), Enterprise(hc))
		if err != nil {
			t.Fatal(err)
		}

		tc.ep.ProviderStorageDisabled = tc.disabled

		llm, err := reg.LLM(aiprovider.Descriptor{Provider: providerName, Tier: tc.tier}, tc.ep, tc.cred)
		if err != nil {
			t.Fatal(err)
		}

		if _, _, err := llm.Generate(t.Context(), aiprovider.LLMRequest{Messages: userMsg("x")}); err != nil {
			t.Fatal(err)
		}

		if store, sent := body["store"]; sent != tc.want || (sent && store != false) {
			t.Errorf("%s, disabled %t: store = %v, sent = %t", tc.tier, tc.disabled, store, sent)
		}
	}
}

func TestLiveRefusesABaseURL(t *testing.T) {
	t.Parallel()

	reg, seen := testAdapter(t)
	d := aiprovider.Descriptor{Provider: providerName, Tier: aiprovider.TierConsumer}

	_, err := reg.Realtime(d, aiprovider.Endpoint{ModelName: "m", BaseURL: "https://10.0.0.1"}, apiKey())
	if !errors.Is(err, aiprovider.ErrInvalidRequest) || len(*seen) != 0 {
		t.Errorf("err = %v, sdk clients = %d", err, len(*seen))
	}

	if _, err := reg.Realtime(d, aiprovider.Endpoint{ModelName: "m"}, apiKey()); err != nil {
		t.Errorf("vendor host: %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
