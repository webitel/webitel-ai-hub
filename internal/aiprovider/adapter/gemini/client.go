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
}

// liveConnector opens a Live session. liveConn is the part of the SDK's Session
// the adapter uses.
type liveConnector interface {
	Connect(ctx context.Context, model string, cfg *genai.LiveConnectConfig) (liveConn, error)
}

type liveConn interface {
	SendRealtimeInput(input genai.LiveRealtimeInput) error
	SendClientContent(input genai.LiveClientContentInput) error
	SendToolResponse(input genai.LiveToolResponseInput) error
	Receive() (*genai.LiveServerMessage, error)
	Close() error
}

// sdk is one SDK client reduced to what the adapter calls.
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
	name := strings.TrimPrefix(strings.TrimSpace(c.ep.EffectiveModel), "models/")
	if name == "" {
		return "", aiprovider.InvalidRequest(errors.New("gemini: effective model is empty"))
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

	contents, cfg, err := buildRequest(req, c.ep.ProviderOptions)
	if err != nil {
		return "", nil, nil, err
	}

	return model, contents, cfg, nil
}

func (c *client) Embed(ctx context.Context, req aiprovider.EmbedRequest) (aiprovider.EmbedResponse, aiprovider.EmbedUsage, error) {
	model, err := c.model()
	if err != nil {
		return aiprovider.EmbedResponse{}, aiprovider.EmbedUsage{}, err
	}

	// Vertex gemini-embedding-001 takes one input per call.
	calls, cfg, err := embedCalls(model, req, c.tier == aiprovider.TierEnterprise)
	if err != nil {
		return aiprovider.EmbedResponse{}, aiprovider.EmbedUsage{}, err
	}

	responses := make([]*genai.EmbedContentResponse, 0, len(calls))

	for _, contents := range calls {
		resp, err := c.sdk.models.EmbedContent(ctx, model, contents, cfg)
		if err != nil {
			return aiprovider.EmbedResponse{}, aiprovider.EmbedUsage{}, mapError(err)
		}

		responses = append(responses, resp)
	}

	return collectEmbeddings(responses, len(req.Inputs))
}

var (
	_ aiprovider.LLMClient   = (*client)(nil)
	_ aiprovider.EmbedClient = (*client)(nil)
)
