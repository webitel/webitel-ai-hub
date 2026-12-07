package static_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/static"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func base() *static.Profiles {
	return static.NewProfiles(map[string]hub.Target{
		"gemini.chat": {
			Descriptor: aiprovider.Descriptor{Provider: "gemini", Tier: aiprovider.TierConsumer},
			Endpoint:   aiprovider.Endpoint{EffectiveModel: "default-model"},
		},
	})
}

func TestProfiles_getWithoutOverrideIsTheProfileAsDefined(t *testing.T) {
	got, err := base().Get(context.Background(), "gemini.chat")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}

	if got.Descriptor.Provider != "gemini" || got.Endpoint.EffectiveModel != "default-model" {
		t.Fatalf("target = %+v", got)
	}
}

func TestProfiles_unknownProfileIsAnError(t *testing.T) {
	if _, err := base().Get(context.Background(), "nope"); !errors.Is(err, static.ErrUnknownProfile) {
		t.Fatalf("err = %v, want ErrUnknownProfile", err)
	}
}

func TestProfiles_overrideReplacesOnlyWhatItSets(t *testing.T) {
	p := base()
	ctx := static.WithOverride(context.Background(), static.Override{
		Key:     "k1",
		Model:   "other-model",
		BaseURL: "https://example.test",
		Options: json.RawMessage(`{"a":1}`),
	})

	got, err := p.Get(ctx, "gemini.chat")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}

	if got.Endpoint.EffectiveModel != "other-model" || got.Endpoint.BaseURL != "https://example.test" ||
		string(got.Endpoint.ProviderOptions) != `{"a":1}` {
		t.Fatalf("endpoint = %+v", got.Endpoint)
	}

	if got.Credential.Kind != aiprovider.CredentialAPIKey || got.Credential.Secret != "k1" ||
		got.Descriptor.Tier != aiprovider.TierConsumer {
		t.Fatalf("descriptor = %+v credential = %+v", got.Descriptor, got.Credential)
	}

	// An empty override leaves the profile's own model.
	empty, _ := p.Get(static.WithOverride(context.Background(), static.Override{Key: "k"}), "gemini.chat")
	if empty.Endpoint.EffectiveModel != "default-model" {
		t.Fatalf("an unset field must not erase the default: %+v", empty.Endpoint)
	}
}

func TestProfiles_enterpriseTierSendsABearerTokenWithItsProjectAndRegion(t *testing.T) {
	ctx := static.WithOverride(context.Background(), static.Override{
		Key: "tok", Tier: aiprovider.TierEnterprise, Region: "europe-west4", Project: "proj",
	})

	got, err := base().Get(ctx, "gemini.chat")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}

	if got.Descriptor.Tier != aiprovider.TierEnterprise || got.Credential.Kind != aiprovider.CredentialBearer ||
		got.Endpoint.Region != "europe-west4" || got.Endpoint.Project != "proj" {
		t.Fatalf("target = %+v", got)
	}
}

func TestProfiles_anOverrideNeverChangesTheDefinedProfile(t *testing.T) {
	p := base()
	ctx := static.WithOverride(context.Background(), static.Override{Key: "k", Model: "x", Tier: aiprovider.TierEnterprise})

	if _, err := p.Get(ctx, "gemini.chat"); err != nil {
		t.Fatalf("Get: %v", err)
	}

	got, _ := p.Get(context.Background(), "gemini.chat")
	if got.Endpoint.EffectiveModel != "default-model" || got.Credential.Secret != "" ||
		got.Descriptor.Tier != aiprovider.TierConsumer {
		t.Fatalf("a request leaked into the profile: %+v", got)
	}
}
