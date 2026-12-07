package registry_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/fake"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

var consumerFake = aiprovider.Descriptor{Provider: "fake", Tier: aiprovider.TierConsumer}

type adapterFunc func(*registry.Registrar)

func (f adapterFunc) Register(r *registry.Registrar) { f(r) }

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

func TestResolveReturnsBoundClient(t *testing.T) {
	t.Parallel()

	r := newRegistry(t, &fake.LLM{Provider: "Fake", Text: "hi"})

	// Lookup ignores case of provider and tier.
	d := aiprovider.Descriptor{Provider: "FAKE", Tier: "Consumer"}

	llm, err := registry.Resolve[aiprovider.LLMClient](r, d, aiprovider.Endpoint{}, aiprovider.Credential{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	resp, _, err := llm.Generate(context.Background(), aiprovider.LLMRequest{})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}

	if got := resp.Message.Text(); got != "hi" {
		t.Fatalf("text = %q", got)
	}
}

func TestEndpointAndCredentialReachConstructor(t *testing.T) {
	t.Parallel()

	var (
		gotEP   aiprovider.Endpoint
		gotCred aiprovider.Credential
	)

	r := newRegistry(t, adapterFunc(func(rr *registry.Registrar) {
		registry.Register[aiprovider.LLMClient](rr, consumerFake,
			func(ep aiprovider.Endpoint, cred aiprovider.Credential) (aiprovider.LLMClient, error) {
				gotEP, gotCred = ep, cred

				return stubLLM{}, nil
			})
	}))

	ep := aiprovider.Endpoint{EffectiveModel: "m1", Region: "eu", ZeroRetention: true}
	cred := aiprovider.Credential{Kind: aiprovider.CredentialBearer, Secret: "tok"}

	if _, err := registry.Resolve[aiprovider.LLMClient](r, consumerFake, ep, cred); err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	if gotEP.EffectiveModel != "m1" || gotEP.Region != "eu" || !gotEP.ZeroRetention {
		t.Fatalf("endpoint = %+v", gotEP)
	}

	if gotCred != cred {
		t.Fatalf("credential = %+v", gotCred)
	}
}

func TestSupports(t *testing.T) {
	t.Parallel()

	r := newRegistry(t, &fake.LLM{})

	if !registry.Supports[aiprovider.LLMClient](r, consumerFake) {
		t.Fatal("LLM must be supported")
	}

	if registry.Supports[aiprovider.EmbedClient](r, consumerFake) {
		t.Fatal("embed must not be supported")
	}

	enterprise := aiprovider.Descriptor{Provider: "fake", Tier: aiprovider.TierEnterprise}
	if registry.Supports[aiprovider.LLMClient](r, enterprise) {
		t.Fatal("enterprise tier was never registered")
	}
}

func TestResolveUnsupported(t *testing.T) {
	t.Parallel()

	r := newRegistry(t, &fake.LLM{})

	_, err := registry.Resolve[aiprovider.EmbedClient](r, consumerFake, aiprovider.Endpoint{}, aiprovider.Credential{})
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

	_, err := registry.Resolve[aiprovider.LLMClient](nil, consumerFake, aiprovider.Endpoint{}, aiprovider.Credential{})
	if !errors.Is(err, registry.ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}

	if registry.Supports[aiprovider.LLMClient](nil, consumerFake) {
		t.Fatal("nil registry supports nothing")
	}
}

func TestNewRejectsDuplicate(t *testing.T) {
	t.Parallel()

	_, err := registry.New(&fake.LLM{}, &fake.LLM{})
	if !errors.Is(err, registry.ErrDuplicate) {
		t.Fatalf("err = %v, want ErrDuplicate", err)
	}
}

func TestNewRejectsBadRegistrations(t *testing.T) {
	t.Parallel()

	okCtor := func(aiprovider.Endpoint, aiprovider.Credential) (aiprovider.LLMClient, error) {
		return stubLLM{}, nil
	}

	tests := []struct {
		name    string
		adapter registry.Adapter
	}{
		{name: "nil adapter", adapter: nil},
		{
			name: "empty descriptor",
			adapter: adapterFunc(func(rr *registry.Registrar) {
				registry.Register[aiprovider.LLMClient](rr, aiprovider.Descriptor{}, okCtor)
			}),
		},
		{
			name: "nil constructor",
			adapter: adapterFunc(func(rr *registry.Registrar) {
				registry.Register[aiprovider.LLMClient](rr, consumerFake, nil)
			}),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if _, err := registry.New(tc.adapter); err == nil {
				t.Fatal("New succeeded")
			}
		})
	}
}

func TestResolvePropagatesConstructorFailure(t *testing.T) {
	t.Parallel()

	boom := errors.New("bad region")

	r := newRegistry(t, adapterFunc(func(rr *registry.Registrar) {
		registry.Register[aiprovider.LLMClient](rr, consumerFake,
			func(aiprovider.Endpoint, aiprovider.Credential) (aiprovider.LLMClient, error) {
				return nil, boom
			})
	}))

	_, err := registry.Resolve[aiprovider.LLMClient](r, consumerFake, aiprovider.Endpoint{}, aiprovider.Credential{})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want constructor error", err)
	}
}

func TestResolveRejectsNilClient(t *testing.T) {
	t.Parallel()

	r := newRegistry(t, adapterFunc(func(rr *registry.Registrar) {
		registry.Register[aiprovider.LLMClient](rr, consumerFake,
			func(aiprovider.Endpoint, aiprovider.Credential) (aiprovider.LLMClient, error) {
				var none aiprovider.LLMClient

				return none, nil
			})
	}))

	_, err := registry.Resolve[aiprovider.LLMClient](r, consumerFake, aiprovider.Endpoint{}, aiprovider.Credential{})
	if err == nil || !strings.Contains(err.Error(), "nil") {
		t.Fatalf("err = %v, want nil-client error", err)
	}
}
