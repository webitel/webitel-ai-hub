// Package aiprovidertest provides test doubles of the provider port.
package aiprovidertest

import (
	"context"
	"io"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

// LLM is an in-memory text-only LLM for one descriptor.
// Empty Provider means "fake", empty Tier means consumer, empty Text means "ok".
type LLM struct {
	Provider string
	Tier     aiprovider.Tier
	Text     string
}

// Descriptor returns the vendor surface this double covers.
func (a *LLM) Descriptor() aiprovider.Descriptor {
	d := aiprovider.Descriptor{Provider: a.Provider, Tier: a.Tier}

	if d.Provider == "" {
		d.Provider = "fake"
	}

	if d.Tier == "" {
		d.Tier = aiprovider.TierConsumer
	}

	return d
}

// Adapter returns the registry entry of the double.
func (a *LLM) Adapter() registry.Adapter {
	text := a.Text
	if text == "" {
		text = "ok"
	}

	return registry.Adapter{
		Descriptor: a.Descriptor(),
		LLM: func(aiprovider.Endpoint, aiprovider.Credential) (aiprovider.LLMClient, error) {
			return llmClient{text: text}, nil
		},
	}
}

type llmClient struct {
	text string
}

var _ aiprovider.LLMClient = llmClient{}

func (c llmClient) response() aiprovider.LLMResponse {
	return aiprovider.LLMResponse{
		Message: aiprovider.Message{
			Role:  aiprovider.RoleAssistant,
			Parts: []aiprovider.Part{{Type: aiprovider.PartText, Text: c.text}},
		},
		FinishReason: aiprovider.FinishStop,
	}
}

func usage() aiprovider.TokenUsage {
	return aiprovider.TokenUsage{PromptTokens: 1}
}

func (c llmClient) Generate(context.Context, aiprovider.LLMRequest) (aiprovider.LLMResponse, aiprovider.TokenUsage, error) {
	return c.response(), usage(), nil
}

func (c llmClient) Stream(context.Context, aiprovider.LLMRequest) (aiprovider.LLMStream, error) {
	resp := c.response()
	u := usage()

	return &stream{events: []aiprovider.LLMEvent{
		{Type: aiprovider.LLMEventTextDelta, Text: c.text},
		{Type: aiprovider.LLMEventCompleted, Response: &resp, Usage: &u},
	}}, nil
}

type stream struct {
	events []aiprovider.LLMEvent
	next   int
}

var _ aiprovider.LLMStream = (*stream)(nil)

func (s *stream) Recv(ctx context.Context) (aiprovider.LLMEvent, error) {
	if err := ctx.Err(); err != nil {
		return aiprovider.LLMEvent{}, err
	}

	if s.next >= len(s.events) {
		return aiprovider.LLMEvent{}, io.EOF
	}

	ev := s.events[s.next]
	s.next++

	return ev, nil
}

func (*stream) Close() error { return nil }
