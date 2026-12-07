package cohere

import (
	"context"
	"errors"
	"fmt"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// embedBatch is the most texts Cohere accepts in one embed call.
const embedBatch = 96

var embedTypes = map[aiprovider.EmbedInputType]string{
	aiprovider.EmbedInputTypeSearchQuery:    "search_query",
	aiprovider.EmbedInputTypeSearchDocument: "search_document",
	aiprovider.EmbedInputTypeClassification: "classification",
	aiprovider.EmbedInputTypeClustering:     "clustering",
}

// Embed implements aiprovider.EmbedClient. A request over embedBatch inputs is
// split into sequential calls; the vectors keep the order of the inputs and a
// failed call fails the whole request.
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

	out := aiprovider.EmbedResponse{Meta: aiprovider.Meta{ResponseModel: c.model}}

	var tokens int64

	for start := 0; start < len(req.Inputs); start += embedBatch {
		end := min(start+embedBatch, len(req.Inputs))

		call := embedRequest{
			Model:          c.model,
			InputType:      role,
			Texts:          req.Inputs[start:end],
			EmbeddingTypes: []string{"float"},
		}

		if req.Dimensions > 0 {
			call.OutputDimension = &req.Dimensions
		}

		var resp embedResponse
		if err := c.api.call(ctx, "/v2/embed", call, &resp); err != nil {
			return aiprovider.EmbedResponse{}, aiprovider.EmbedUsage{}, mapError(err)
		}

		if out.Meta.ResponseID == "" {
			out.Meta.ResponseID = resp.ID
		}

		for _, v := range resp.Embeddings.Float {
			out.Vectors = append(out.Vectors, aiprovider.Embedding{Index: len(out.Vectors), Vector: float32s(v)})
		}

		if resp.Meta != nil {
			tokens += resp.Meta.BilledUnits.input()
		}
	}

	if err := aiprovider.CheckEmbedCount(len(out.Vectors), len(req.Inputs),
		fmt.Errorf("cohere: got %d embeddings for %d inputs", len(out.Vectors), len(req.Inputs))); err != nil {
		return aiprovider.EmbedResponse{}, aiprovider.EmbedUsage{}, err
	}

	return out, aiprovider.EmbedUsage{Tokens: tokens, Chunks: int64(len(out.Vectors))}, nil
}

func float32s(in []float64) []float32 {
	out := make([]float32, len(in))
	for i, v := range in {
		out[i] = float32(v)
	}

	return out
}
