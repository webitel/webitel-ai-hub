package gemini

import (
	"context"
	"errors"
	"iter"
	"strings"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// models is the part of the SDK's Models the adapter calls.
type models interface {
	GenerateContent(ctx context.Context, model string, contents []*genai.Content, cfg *genai.GenerateContentConfig) (*genai.GenerateContentResponse, error)
	GenerateContentStream(ctx context.Context, model string, contents []*genai.Content, cfg *genai.GenerateContentConfig) iter.Seq2[*genai.GenerateContentResponse, error]
	EmbedContent(ctx context.Context, model string, contents []*genai.Content, cfg *genai.EmbedContentConfig) (*genai.EmbedContentResponse, error)
	List(ctx context.Context, cfg *genai.ListModelsConfig) (genai.Page[genai.Model], error)
}

// liveConnector opens a Live session; see liveDialer. A liveConn is safe for one
// reader and many writers.
type liveConnector interface {
	Connect(ctx context.Context, model string, cfg *genai.LiveConnectConfig) (liveConn, error)
}

type liveConn interface {
	SendRealtimeInput(ctx context.Context, input genai.LiveRealtimeInput) error
	SendToolResponse(ctx context.Context, input genai.LiveToolResponseInput) error
	// Receive returns errLiveEnded when the server closed the session normally.
	Receive() (*genai.LiveServerMessage, error)
	Close() error
}

// sdk is what the adapter calls: the SDK client for REST and our own for Live.
type sdk struct {
	models models
	live   liveConnector
}

// client is the Gemini adapter bound to one endpoint and credential. It
// implements every capability; the adapter registers one constructor each.
type client struct {
	tier aiprovider.Tier
	ep   aiprovider.Endpoint
	sdk  sdk
}

// model returns the bare model id the SDK expects. The SDK adds the
// "models/" or the Vertex publisher path itself.
func (c *client) model() (string, error) {
	name := strings.TrimPrefix(strings.TrimSpace(c.ep.ModelName), "models/")
	if name == "" {
		return "", aiprovider.InvalidRequest(errors.New("gemini: model is empty"))
	}

	return name, nil
}

func (c *client) Generate(ctx context.Context, req aiprovider.LLMRequest) (aiprovider.LLMResponse, aiprovider.TokenUsage, error) {
	model, contents, cfg, err := c.prepare(req)
	if err != nil {
		return aiprovider.LLMResponse{}, aiprovider.TokenUsage{}, err
	}

	resp, err := c.sdk.models.GenerateContent(ctx, model, contents, cfg)
	if err != nil {
		return aiprovider.LLMResponse{}, aiprovider.TokenUsage{}, mapError(err)
	}

	return parseResponse(resp)
}

func (c *client) prepare(req aiprovider.LLMRequest) (string, []*genai.Content, *genai.GenerateContentConfig, error) {
	model, err := c.model()
	if err != nil {
		return "", nil, nil, err
	}

	cfg, err := c.generateConfig()
	if err != nil {
		return "", nil, nil, err
	}

	contents, err := buildRequest(req, cfg)
	if err != nil {
		return "", nil, nil, err
	}

	return model, contents, cfg, nil
}

// generateConfig returns the options and params of the profile.
func (c *client) generateConfig() (*genai.GenerateContentConfig, error) {
	cfg, err := configFromOptions(c.ep.ProviderOptions)
	if err != nil {
		return nil, err
	}

	params, err := c.ep.DecodeParams()
	if err != nil {
		return nil, err
	}

	if params.Temperature != nil {
		cfg.Temperature = new(float32(*params.Temperature))
	}

	if params.MaxOutputTokens != nil {
		cfg.MaxOutputTokens = *params.MaxOutputTokens
	}

	cfg.Store = c.store()

	return cfg, nil
}

// store is the store parameter of a generate call: false when the profile turns
// provider storage off, otherwise absent. Only the Gemini API has it. The SDK
// refuses it for Agent Platform, where the project settings decide.
func (c *client) store() *bool {
	if c.tier != aiprovider.TierConsumer || !c.ep.ProviderStorageDisabled {
		return nil
	}

	return new(bool)
}

func (c *client) Embed(ctx context.Context, req aiprovider.EmbedRequest) (aiprovider.EmbedResponse, aiprovider.EmbedUsage, error) {
	model, err := c.model()
	if err != nil {
		return aiprovider.EmbedResponse{}, aiprovider.EmbedUsage{}, err
	}

	if _, err := c.embedSettings(); err != nil {
		return aiprovider.EmbedResponse{}, aiprovider.EmbedUsage{}, err
	}

	contents, cfg, err := embedCall(model, req)
	if err != nil {
		return aiprovider.EmbedResponse{}, aiprovider.EmbedUsage{}, err
	}

	resp, err := c.sdk.models.EmbedContent(ctx, model, contents, cfg)
	if err != nil {
		return aiprovider.EmbedResponse{}, aiprovider.EmbedUsage{}, mapError(err)
	}

	out, usage, err := parseEmbeddings(resp, len(req.Inputs))
	if err != nil {
		return aiprovider.EmbedResponse{}, usage, err
	}

	// The SDK response names neither the model nor the request.
	out.Meta.ResponseModel = model

	return out, usage, nil
}

func (c *client) embedSettings() (embedOptions, error) {
	var opts embedOptions

	err := decodeOptions(c.ep.ProviderOptions, &opts)

	return opts, err
}

var (
	_ aiprovider.LLMClient   = (*client)(nil)
	_ aiprovider.EmbedClient = (*client)(nil)
)
