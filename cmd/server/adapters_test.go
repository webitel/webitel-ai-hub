package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/webitel/webitel-go-kit/infra/transport/egress"

	"github.com/webitel/webitel-ai-hub/config"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestAdapters(t *testing.T) {
	client, err := ProvideProviderHTTP(&config.Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}

	adapters, err := ProvideAdapters(client)
	if err != nil {
		t.Fatal(err)
	}

	for _, d := range []aiprovider.Descriptor{
		{Provider: "gemini", Tier: aiprovider.TierConsumer},
		{Provider: "gemini", Tier: aiprovider.TierEnterprise},
		{Provider: "cohere", Tier: aiprovider.TierConsumer},
	} {
		if !adapters.Supports(d, aiprovider.CapabilityTypeLLM) {
			t.Errorf("%v does not offer text generation", d)
		}
	}
}

func TestProviderHTTPEgress(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()

	get := func(allow string) error {
		client, err := ProvideProviderHTTP(&config.Config{Provider: config.ProviderConfig{EgressAllow: allow}}, nil)
		if err != nil {
			t.Fatal(err)
		}

		resp, err := client.Get(server.URL)
		if err == nil {
			_ = resp.Body.Close()
		}

		return err
	}

	if err := get(""); !errors.Is(err, egress.ErrDenied) {
		t.Errorf("a private address: error = %v, want ErrDenied", err)
	}

	if err := get(strings.TrimPrefix(server.URL, "http://")); err != nil {
		t.Errorf("an allowed address: %v", err)
	}

	if _, err := ProvideProviderHTTP(&config.Config{Provider: config.ProviderConfig{EgressAllow: "10.0.0.0/99"}}, nil); err == nil {
		t.Error("a malformed allow list was accepted")
	}
}
