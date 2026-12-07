package main

import (
	"errors"
	"testing"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/fake"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

func TestUsageText_readsTheUsageOfTheRecordKind(t *testing.T) {
	t.Parallel()

	tok := aiprovider.TokenUsage{BaseTokenUsage: aiprovider.BaseTokenUsage{PromptTokens: 7, ResponseTokens: 3, ThinkingTokens: 2}}
	voice := aiprovider.RealtimeUsage{BaseTokenUsage: aiprovider.BaseTokenUsage{PromptTokens: 15}, AudioInMs: 1000, AudioOutMs: 700}
	stt := aiprovider.TranscribeUsage{BaseTokenUsage: aiprovider.BaseTokenUsage{PromptTokens: 4}}

	tests := []struct {
		name string
		rec  hub.UsageRecord
		want string
	}{
		{"chat", hub.UsageRecord{Kind: hub.KindChat, Tokens: &tok}, "prompt=7 response=3 thinking=2"},
		{"embed", hub.UsageRecord{Kind: hub.KindEmbed, Embed: &aiprovider.EmbedUsage{Tokens: 6, Chunks: 2}}, "tokens=6 chunks=2"},
		{"rerank", hub.UsageRecord{Kind: hub.KindRerank, Rerank: &aiprovider.RerankUsage{Pairs: 3}}, "pairs=3"},
		{"voice", hub.UsageRecord{Kind: hub.KindVoice, Voice: &voice}, "prompt=15 response=0 audio_in_ms=1000 audio_out_ms=700"},
		{"transcribe", hub.UsageRecord{Kind: hub.KindTranscribe, Transcribe: &stt}, "prompt=4 response=0"},
		{"transcribe zero", hub.UsageRecord{Kind: hub.KindTranscribe, Transcribe: &aiprovider.TranscribeUsage{}}, "not reported by the provider"},
		{"failed before any usage", hub.UsageRecord{Kind: hub.KindChat}, "none"},
	}

	for _, tc := range tests {
		if got := usageText(tc.rec); got != tc.want {
			t.Errorf("%s: usageText = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestDescribeRegistry_listsOnlyWhatIsRegistered(t *testing.T) {
	t.Parallel()

	reg, err := registry.New(&fake.LLM{Provider: "fake"})
	if err != nil {
		t.Fatal(err)
	}

	got := describeRegistry(reg, []string{"fake", "ghost"})
	if len(got) != 2 {
		t.Fatalf("providers = %+v", got)
	}

	if got[0].Name != "fake" || len(got[0].Tiers) != 1 || got[0].Tiers[0].Tier != "consumer" ||
		len(got[0].Tiers[0].Capabilities) != 1 || got[0].Tiers[0].Capabilities[0] != "llm" {
		t.Fatalf("fake = %+v", got[0])
	}

	if got[1].Name != "ghost" || len(got[1].Tiers) != 0 {
		t.Fatalf("a provider nobody registered offers nothing: %+v", got[1])
	}
}

func TestDescribeRegistry_theDemoRegistryMatchesWhatTheCasesNeed(t *testing.T) {
	t.Parallel()

	reg, providers, err := newDemoRegistry(nil)
	if err != nil {
		t.Fatal(err)
	}

	has := map[string]map[string]bool{}

	for _, p := range describeRegistry(reg, providers) {
		for _, tier := range p.Tiers {
			if tier.Tier != "consumer" {
				continue
			}

			has[p.Name] = map[string]bool{}
			for _, c := range tier.Capabilities {
				has[p.Name][c] = true
			}
		}
	}

	if !has["gemini"]["realtime"] || !has["cohere"]["transcribe"] || has["gemini"]["transcribe"] {
		t.Fatalf("capabilities = %+v", has)
	}
}

// strictAdapter registers an LLM whose constructor rejects the empty endpoint
// and credential the registry listing probes with, as a real adapter does.
type strictAdapter struct{}

func (strictAdapter) Register(r *registry.Registrar) {
	registry.Register[aiprovider.LLMClient](r,
		aiprovider.Descriptor{Provider: "strict", Tier: aiprovider.TierConsumer},
		func(aiprovider.Endpoint, aiprovider.Credential) (aiprovider.LLMClient, error) {
			return nil, aiprovider.AuthFailed(errors.New("strict: needs an API key"))
		})
}

func TestDescribeRegistry_aConstructorThatRejectsTheProbeIsStillRegistered(t *testing.T) {
	t.Parallel()

	reg, err := registry.New(strictAdapter{})
	if err != nil {
		t.Fatal(err)
	}

	got := describeRegistry(reg, []string{"strict"})
	if len(got[0].Tiers) != 1 || got[0].Tiers[0].Capabilities[0] != "llm" {
		t.Fatalf("a provider that needs a key is still offered: %+v", got[0])
	}
}
