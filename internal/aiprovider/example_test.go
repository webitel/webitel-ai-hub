package aiprovider_test

import (
	"context"
	"errors"
	"fmt"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/aiprovidertest"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

// The README "Quick start" section shows this code. Keep them in step: this
// test is what proves the README snippet compiles and runs.
func Example_resolveAndCall() {
	reg, err := registry.New((&aiprovidertest.LLM{Text: "hello"}).Adapter())
	if err != nil {
		panic(err)
	}

	llm, err := reg.LLM(
		aiprovider.Descriptor{Provider: "fake", Tier: aiprovider.TierConsumer},
		aiprovider.Endpoint{ModelName: "any"},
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
func echo() registry.Adapter {
	return registry.Adapter{
		Descriptor: aiprovider.Descriptor{Provider: "echo", Tier: aiprovider.TierConsumer},
		LLM: func(aiprovider.Endpoint, aiprovider.Credential) (aiprovider.LLMClient, error) {
			return nil, errEcho // a real adapter returns its client here
		},
	}
}

func Example_register() {
	reg, err := registry.New(echo())
	if err != nil {
		panic(err)
	}

	d := aiprovider.Descriptor{Provider: "echo", Tier: aiprovider.TierConsumer}

	fmt.Println(reg.Supports(d, aiprovider.CapabilityTypeLLM))
	fmt.Println(reg.Supports(d, aiprovider.CapabilityTypeEmbedding))
	// Output:
	// true
	// false
}
