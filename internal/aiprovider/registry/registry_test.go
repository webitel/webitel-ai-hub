package registry_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/aiprovidertest"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

var consumerFake = aiprovider.Descriptor{Provider: "fake", Tier: aiprovider.TierConsumer}

type stubLLM struct{}

func (stubLLM) Generate(context.Context, aiprovider.LLMRequest) (aiprovider.LLMResponse, aiprovider.TokenUsage, error) {
	return aiprovider.LLMResponse{}, aiprovider.TokenUsage{}, nil
}

func (stubLLM) Stream(context.Context, aiprovider.LLMRequest) (aiprovider.LLMStream, error) {
	return nil, errors.New("not implemented")
}

func newRegistry(t *testing.T, adapters ...registry.Adapter) *registry.Registry {
	t.Helper()

	r, err := registry.New(adapters...)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	return r
}

func llmAdapter(ctor registry.Constructor[aiprovider.LLMClient]) registry.Adapter {
	return registry.Adapter{Descriptor: consumerFake, LLM: ctor}
}

func fakeAdapter() registry.Adapter { return (&aiprovidertest.LLM{}).Adapter() }

func TestEndpointAndCredentialReachConstructor(t *testing.T) {
	t.Parallel()

	var (
		gotEP   aiprovider.Endpoint
		gotCred aiprovider.Credential
	)

	r := newRegistry(t, llmAdapter(func(ep aiprovider.Endpoint, cred aiprovider.Credential) (aiprovider.LLMClient, error) {
		gotEP, gotCred = ep, cred

		return stubLLM{}, nil
	}))

	ep := aiprovider.Endpoint{ModelName: "m1", Region: "eu", ProviderStorageDisabled: true}
	cred := aiprovider.NewCredential(aiprovider.CredentialBearer, "tok")

	if _, err := r.LLM(consumerFake, ep, cred); err != nil {
		t.Fatalf("LLM: %v", err)
	}

	if gotEP.ModelName != "m1" || gotEP.Region != "eu" || !gotEP.ProviderStorageDisabled {
		t.Fatalf("endpoint = %+v", gotEP)
	}

	if gotCred.Type != aiprovider.CredentialBearer || gotCred.Secret() != "tok" {
		t.Fatalf("credential type = %v", gotCred.Type)
	}
}

func TestSupports(t *testing.T) {
	t.Parallel()

	r := newRegistry(t, fakeAdapter())

	if !r.Supports(consumerFake, aiprovider.CapabilityTypeLLM) {
		t.Fatal("LLM must be supported")
	}

	if r.Supports(consumerFake, aiprovider.CapabilityTypeEmbedding) {
		t.Fatal("embed must not be supported")
	}

	enterprise := aiprovider.Descriptor{Provider: "fake", Tier: aiprovider.TierEnterprise}
	if r.Supports(enterprise, aiprovider.CapabilityTypeLLM) {
		t.Fatal("enterprise tier was never registered")
	}
}

// Provider and tier come from the database under a CHECK, so another case is a
// bug that must show.
func TestLookupIsCaseSensitive(t *testing.T) {
	t.Parallel()

	r := newRegistry(t, fakeAdapter())

	if r.Supports(aiprovider.Descriptor{Provider: "FAKE", Tier: "Consumer"}, aiprovider.CapabilityTypeLLM) {
		t.Fatal("lookup ignored the case")
	}
}

func TestUnsupported(t *testing.T) {
	t.Parallel()

	r := newRegistry(t, fakeAdapter())

	_, err := r.Embed(consumerFake, aiprovider.Endpoint{}, aiprovider.Credential{})
	if !errors.Is(err, registry.ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}

	var ue *registry.UnsupportedError
	if !errors.As(err, &ue) {
		t.Fatalf("err = %v, want *UnsupportedError", err)
	}

	if ue.Capability != "EmbedClient" || ue.Descriptor != consumerFake {
		t.Fatalf("UnsupportedError = %+v", ue)
	}
}

func TestNilRegistry(t *testing.T) {
	t.Parallel()

	var r *registry.Registry

	if _, err := r.LLM(consumerFake, aiprovider.Endpoint{}, aiprovider.Credential{}); !errors.Is(err, registry.ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}

	if r.Supports(consumerFake, aiprovider.CapabilityTypeLLM) {
		t.Fatal("nil registry supports nothing")
	}
}

func TestNewRejectsDuplicate(t *testing.T) {
	t.Parallel()

	_, err := registry.New(fakeAdapter(), fakeAdapter())
	if !errors.Is(err, registry.ErrDuplicate) {
		t.Fatalf("err = %v, want ErrDuplicate", err)
	}
}

func TestNewRejectsIncompleteDescriptor(t *testing.T) {
	t.Parallel()

	for _, d := range []aiprovider.Descriptor{{}, {Provider: "fake"}, {Tier: aiprovider.TierConsumer}} {
		if _, err := registry.New(registry.Adapter{Descriptor: d}); err == nil {
			t.Errorf("New accepted %+v", d)
		}
	}
}

func TestConstructorFailureIsReturned(t *testing.T) {
	t.Parallel()

	boom := errors.New("bad region")

	r := newRegistry(t, llmAdapter(func(aiprovider.Endpoint, aiprovider.Credential) (aiprovider.LLMClient, error) {
		return nil, boom
	}))

	_, err := r.LLM(consumerFake, aiprovider.Endpoint{}, aiprovider.Credential{})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want constructor error", err)
	}
}

func TestNilClientIsRejected(t *testing.T) {
	t.Parallel()

	r := newRegistry(t, llmAdapter(func(aiprovider.Endpoint, aiprovider.Credential) (aiprovider.LLMClient, error) {
		var none aiprovider.LLMClient

		return none, nil
	}))

	_, err := r.LLM(consumerFake, aiprovider.Endpoint{}, aiprovider.Credential{})
	if err == nil || !strings.Contains(err.Error(), "nil") {
		t.Fatalf("err = %v, want nil-client error", err)
	}
}
