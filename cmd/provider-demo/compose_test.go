package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/static"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

// bindsCapability resolves the client type a case of this kind needs.
func bindsCapability(kind string, reg *registry.Registry, t aiprovider.Descriptor, ep aiprovider.Endpoint, cred aiprovider.Credential) error {
	var err error

	switch kind {
	case "llm":
		_, err = registry.Resolve[aiprovider.LLMClient](reg, t, ep, cred)
	case "embedding":
		_, err = registry.Resolve[aiprovider.EmbedClient](reg, t, ep, cred)
	case "realtime":
		_, err = registry.Resolve[aiprovider.RealtimeClient](reg, t, ep, cred)
	case "reranker":
		_, err = registry.Resolve[aiprovider.RerankClient](reg, t, ep, cred)
	case "transcription":
		_, err = registry.Resolve[aiprovider.TranscribeClient](reg, t, ep, cred)
	}

	return err
}

func TestDemoHub_everyCaseHasAProfileThatBindsItsCapability(t *testing.T) {
	t.Parallel()

	reg, _, err := newDemoRegistry(nil)
	if err != nil {
		t.Fatal(err)
	}

	profiles := static.NewProfiles(demoProfiles())
	ctx := static.WithOverride(context.Background(), static.Override{Key: "k"})

	for _, c := range demoCases() {
		target, err := profiles.Get(ctx, c.ID)
		if err != nil {
			t.Fatalf("%s: %v", c.ID, err)
		}

		if target.Endpoint.EffectiveModel != c.DefaultModel || target.Descriptor.Provider != c.Provider {
			t.Fatalf("%s: target = %+v", c.ID, target)
		}

		if err := bindsCapability(c.Kind, reg, target.Descriptor, target.Endpoint, target.Credential); err != nil {
			t.Fatalf("%s: %v", c.ID, err)
		}
	}
}

func TestDemoHub_geminiHasNoTranscribe(t *testing.T) {
	t.Parallel()

	reg, _, err := newDemoRegistry(nil)
	if err != nil {
		t.Fatal(err)
	}

	d := aiprovider.Descriptor{Provider: "gemini", Tier: aiprovider.TierConsumer}
	ep := aiprovider.Endpoint{EffectiveModel: "m"}
	cred := aiprovider.Credential{Kind: aiprovider.CredentialAPIKey, Secret: "k"}

	if _, err := registry.Resolve[aiprovider.TranscribeClient](reg, d, ep, cred); err == nil {
		t.Fatal("gemini must not offer batch transcription")
	}
}

func TestCallConfig_overrideCarriesEveryFieldOfTheRequest(t *testing.T) {
	t.Parallel()

	cfg := callConfig{
		Key: "k", Model: "m", BaseURL: "https://x.test", Options: json.RawMessage(`{"a":1}`),
		Tier: aiprovider.TierEnterprise, Region: "r", Project: "p",
	}

	o := cfg.override()
	if o.Key != "k" || o.Model != "m" || o.BaseURL != "https://x.test" || string(o.Options) != `{"a":1}` ||
		o.Tier != aiprovider.TierEnterprise || o.Region != "r" || o.Project != "p" {
		t.Fatalf("override = %+v", o)
	}
}

func TestDemoHub_capsOpenSessionsSoTheLimitIsVisible(t *testing.T) {
	t.Parallel()

	reg, err := registry.New(turnAdapter{&turnLLM{}})
	if err != nil {
		t.Fatal(err)
	}

	d := newDemoHubOver(reg, []string{"gemini"}, nil)
	ctx := static.WithOverride(context.Background(), static.Override{Key: "k"})

	for i := range demoMaxSessions {
		if _, err := d.hub.OpenChat(ctx, chatProfile("gemini"), hub.ChatOptions{}); err != nil {
			t.Fatalf("session %d of %d: %v", i+1, demoMaxSessions, err)
		}
	}

	if _, err := d.hub.OpenChat(ctx, chatProfile("gemini"), hub.ChatOptions{}); !errors.Is(err, hub.ErrTooManySessions) {
		t.Fatalf("session over the cap: err = %v, want ErrTooManySessions", err)
	}

	if len(d.ledger.List()) != 0 {
		t.Fatal("a refused open must not write a record")
	}
}
