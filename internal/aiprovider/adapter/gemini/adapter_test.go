package gemini

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

func testAdapter(t *testing.T) (*registry.Registry, *[]*genai.ClientConfig) {
	t.Helper()

	var seen []*genai.ClientConfig

	a := New()
	a.connect = func(_ context.Context, cfg *genai.ClientConfig) (sdk, error) {
		seen = append(seen, cfg)

		return sdk{models: &fakeModels{}, live: newFakeLive()}, nil
	}

	reg, err := registry.New(a)
	if err != nil {
		t.Fatal(err)
	}

	return reg, &seen
}

func TestRegister_BothTiersOfferEverythingExceptSTTAndRerank(t *testing.T) {
	t.Parallel()

	reg, _ := testAdapter(t)

	for _, tier := range []aiprovider.Tier{aiprovider.TierConsumer, aiprovider.TierEnterprise} {
		d := aiprovider.Descriptor{Provider: "gemini", Tier: tier}

		if !registry.Supports[aiprovider.LLMClient](reg, d) ||
			!registry.Supports[aiprovider.EmbedClient](reg, d) ||
			!registry.Supports[aiprovider.TTSClient](reg, d) ||
			!registry.Supports[aiprovider.RealtimeClient](reg, d) {
			t.Errorf("%s: missing a capability", tier)
		}

		if registry.Supports[aiprovider.STTClient](reg, d) ||
			registry.Supports[aiprovider.TranscribeClient](reg, d) ||
			registry.Supports[aiprovider.RerankClient](reg, d) {
			t.Errorf("%s: STT, transcribe and rerank must not be registered", tier)
		}
	}
}

func TestResolve_BuildsClientFromEndpointAndCredential(t *testing.T) {
	t.Parallel()

	reg, seen := testAdapter(t)

	llm, err := registry.Resolve[aiprovider.LLMClient](reg,
		aiprovider.Descriptor{Provider: "gemini", Tier: aiprovider.TierEnterprise}, vertexEndpoint(), bearer())
	if err != nil || llm == nil {
		t.Fatalf("resolve: %v", err)
	}

	if len(*seen) != 1 || (*seen)[0].Project != "my-proj" || (*seen)[0].Location != "us" {
		t.Errorf("sdk config = %+v", *seen)
	}
}

func TestResolve_InvalidConnectionFailsBeforeAnySDKClient(t *testing.T) {
	t.Parallel()

	reg, seen := testAdapter(t)

	_, err := registry.Resolve[aiprovider.EmbedClient](reg,
		aiprovider.Descriptor{Provider: "gemini", Tier: aiprovider.TierConsumer}, aiprovider.Endpoint{EffectiveModel: "m"}, aiprovider.Credential{})
	if !errors.Is(err, aiprovider.ErrAuthFailed) || len(*seen) != 0 {
		t.Errorf("err = %v, sdk clients = %d", err, len(*seen))
	}
}

func TestResolve_STTIsUnsupported(t *testing.T) {
	t.Parallel()

	reg, _ := testAdapter(t)

	_, err := registry.Resolve[aiprovider.STTClient](reg,
		aiprovider.Descriptor{Provider: "gemini", Tier: aiprovider.TierConsumer}, aiprovider.Endpoint{EffectiveModel: "m"}, apiKey())
	if !errors.Is(err, registry.ErrUnsupported) {
		t.Errorf("err = %v", err)
	}
}
