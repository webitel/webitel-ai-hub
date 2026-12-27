package cohere

import (
	"context"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// client is one bound call: the HTTP access with the endpoint it serves.
type client struct {
	model string
	ep    aiprovider.Endpoint
	api   *api
}

// Generate implements aiprovider.LLMClient.
func (c *client) Generate(ctx context.Context, req aiprovider.LLMRequest) (aiprovider.LLMResponse, aiprovider.TokenUsage, error) {
	r, err := buildRequest(c.model, req, c.ep.ProviderOptions)
	if err != nil {
		return aiprovider.LLMResponse{}, aiprovider.TokenUsage{}, err
	}

	var resp chatResponse
	if err := c.api.call(ctx, "/v2/chat", r, &resp); err != nil {
		return aiprovider.LLMResponse{}, aiprovider.TokenUsage{}, mapError(err)
	}

	return parseResponse(c.model, &resp)
}
