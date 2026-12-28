package cohere

import (
	"context"
	"fmt"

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
	r, err := c.prepare(req)
	if err != nil {
		return aiprovider.LLMResponse{}, aiprovider.TokenUsage{}, err
	}

	var resp chatResponse
	if err := c.api.call(ctx, "/v2/chat", r, &resp); err != nil {
		return aiprovider.LLMResponse{}, aiprovider.TokenUsage{}, mapError(err)
	}

	return parseResponse(c.model, &resp)
}

// prepare builds the chat request with the params of the profile.
func (c *client) prepare(req aiprovider.LLMRequest) (*chatRequest, error) {
	opts, err := c.chatSettings()
	if err != nil {
		return nil, err
	}

	return buildRequest(c.model, req, opts)
}

// chatSettings returns the options of the profile with its params over them.
func (c *client) chatSettings() (options, error) {
	var opts options
	if err := parseOptions(c.ep.ProviderOptions, &opts); err != nil {
		return options{}, err
	}

	if opts.Thinking != nil && !thinkingTypes[opts.Thinking.Type] {
		return options{}, aiprovider.InvalidRequest(fmt.Errorf("cohere: provider options: thinking type %q", opts.Thinking.Type))
	}

	if !safetyModes[opts.SafetyMode] {
		return options{}, aiprovider.InvalidRequest(fmt.Errorf("cohere: provider options: safety_mode %q", opts.SafetyMode))
	}

	params, err := c.ep.DecodeParams()
	if err != nil {
		return options{}, err
	}

	if params.Temperature != nil {
		opts.Temperature = params.Temperature
	}

	if params.MaxOutputTokens != nil {
		opts.MaxTokens = new(int(*params.MaxOutputTokens))
	}

	return opts, nil
}
