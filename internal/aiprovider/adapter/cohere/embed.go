package cohere

import (
	"context"
	"errors"
	"fmt"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

var embedTypes = map[aiprovider.EmbedInputType]string{
	aiprovider.EmbedInputTypeSearchQuery:    "search_query",
	aiprovider.EmbedInputTypeSearchDocument: "search_document",
	aiprovider.EmbedInputTypeClassification: "classification",
	aiprovider.EmbedInputTypeClustering:     "clustering",
}

func (c *client) embedSettings() (embedOptions, error) {
	var opts embedOptions
	if err := parseOptions(c.ep.ProviderOptions, &opts); err != nil {
		return embedOptions{}, err
	}

	if !truncateModes[opts.Truncate] {
		return embedOptions{}, aiprovider.InvalidRequest(fmt.Errorf("cohere: provider options: truncate %q", opts.Truncate))
	}

	return opts, nil
}

// Embed implements aiprovider.EmbedClient with one call. The runtime keeps a
// request within the limits of the model with aiprovider.Batched.
func (c *client) Embed(ctx context.Context, req aiprovider.EmbedRequest) (aiprovider.EmbedResponse, aiprovider.EmbedUsage, error) {
	if len(req.Inputs) == 0 {
		return aiprovider.EmbedResponse{}, aiprovider.EmbedUsage{}, aiprovider.InvalidRequest(errors.New("cohere: embed inputs are empty"))
	}

	// Cohere requires the role of every v3+ embedding, so a missing one is
	// refused here instead of being guessed.
	role, ok := embedTypes[req.InputType]
	if !ok {
		return aiprovider.EmbedResponse{}, aiprovider.EmbedUsage{}, aiprovider.InvalidRequest(fmt.Errorf("cohere: embed input type %d is not supported", req.InputType))
	}

	opts, err := c.embedSettings()
	if err != nil {
		return aiprovider.EmbedResponse{}, aiprovider.EmbedUsage{}, err
	}

	call := embedRequest{
		Model:          c.model,
		InputType:      role,
		Texts:          req.Inputs,
		EmbeddingTypes: []string{"float"},
		Truncate:       opts.Truncate,
		MaxTokens:      opts.MaxTokens,
		Priority:       opts.Priority,
	}

	if req.Dimensions > 0 {
		call.OutputDimension = &req.Dimensions
	}

	var resp embedResponse
	if err := c.api.call(ctx, "/v2/embed", call, &resp); err != nil {
		return aiprovider.EmbedResponse{}, aiprovider.EmbedUsage{}, mapError(err)
	}

	out := aiprovider.EmbedResponse{Meta: aiprovider.Meta{ResponseModel: c.model, ResponseID: resp.ID}}

	for _, v := range resp.Embeddings.Float {
		out.Vectors = append(out.Vectors, aiprovider.Embedding{Index: len(out.Vectors), Vector: float32s(v)})
	}

	usage := aiprovider.EmbedUsage{Chunks: int64(len(out.Vectors))}
	if resp.Meta != nil {
		usage.Tokens = resp.Meta.BilledUnits.input()
	}

	// The vendor billed the call even when its answer is unusable.
	if err := aiprovider.CheckEmbedCount(len(out.Vectors), len(req.Inputs)); err != nil {
		return aiprovider.EmbedResponse{}, usage, err
	}

	return out, usage, nil
}

func float32s(in []float64) []float32 {
	out := make([]float32, len(in))
	for i, v := range in {
		out[i] = float32(v)
	}

	return out
}
