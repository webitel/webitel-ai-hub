package aiprovider_test

import (
	"context"
	"errors"
	"fmt"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/fake"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

// The README "Quick start" section shows this code. Keep them in step: this
// test is what proves the README snippet compiles and runs.
func Example_resolveAndCall() {
	reg, err := registry.New(&fake.LLM{Text: "hello"})
	if err != nil {
		panic(err)
	}

	llm, err := registry.Resolve[aiprovider.LLMClient](reg,
		aiprovider.Descriptor{Provider: "fake", Tier: aiprovider.TierConsumer},
		aiprovider.Endpoint{EffectiveModel: "any"},
		aiprovider.Credential{Type: aiprovider.CredentialNone},
	)
	if err != nil {
		panic(err) // *registry.UnsupportedError or a constructor error
	}

	resp, usage, err := llm.Generate(context.Background(), aiprovider.LLMRequest{
		Instructions: "be brief",
		Messages: []aiprovider.Message{{
			Role:  aiprovider.RoleUser,
			Parts: []aiprovider.Part{{Type: aiprovider.PartText, Text: "hi"}},
		}},
	})
	if err != nil {
		panic(err)
	}

	fmt.Println(resp.Message.Parts[0].Text, usage.PromptTokens)
	// Output: hello 1
}

// errEcho is what the constructor of the example adapter returns: it builds no client.
var errEcho = errors.New("echo is an example adapter")

// echo is the adapter of the README "Write an adapter" section.
type echo struct{}

func (echo) Register(r *registry.Registrar) {
	d := aiprovider.Descriptor{Provider: "echo", Tier: aiprovider.TierConsumer}

	// Name the capability type: without it Go infers the concrete return type
	// of the constructor and Resolve would not find it.
	registry.Register[aiprovider.LLMClient](r, d,
		func(aiprovider.Endpoint, aiprovider.Credential) (aiprovider.LLMClient, error) {
			return nil, errEcho // a real adapter returns its client here
		})
}

func Example_register() {
	reg, err := registry.New(echo{})
	if err != nil {
		panic(err)
	}

	d := aiprovider.Descriptor{Provider: "echo", Tier: aiprovider.TierConsumer}

	fmt.Println(registry.Supports[aiprovider.LLMClient](reg, d))
	fmt.Println(registry.Supports[aiprovider.EmbedClient](reg, d))
	// Output:
	// true
	// false
}
