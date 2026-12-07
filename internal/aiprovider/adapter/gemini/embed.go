package gemini

import (
	"errors"
	"fmt"
	"strings"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// Embedding roles: https://ai.google.dev/gemini-api/docs/embeddings
// gemini-embedding-001 takes taskType. gemini-embedding-2 rejects taskType and
// expects the role as a prefix on the text.
var embedTasks = map[aiprovider.EmbedInputType]string{
	aiprovider.EmbedInputTypeSearchQuery:    "RETRIEVAL_QUERY",
	aiprovider.EmbedInputTypeSearchDocument: "RETRIEVAL_DOCUMENT",
	aiprovider.EmbedInputTypeClassification: "CLASSIFICATION",
	aiprovider.EmbedInputTypeClustering:     "CLUSTERING",
}

var embed2Prefixes = map[aiprovider.EmbedInputType]string{
	aiprovider.EmbedInputTypeSearchQuery:    "task: search result | query: ",
	aiprovider.EmbedInputTypeSearchDocument: "title: none | text: ",
	aiprovider.EmbedInputTypeClassification: "task: classification | query: ",
	aiprovider.EmbedInputTypeClustering:     "task: clustering | query: ",
}

// embedCalls plans the SDK calls for one request. The consumer API embeds all
// inputs in one call. Vertex gemini-embedding-001 takes one input per call, so
// perInput splits the request.
func embedCalls(model string, req aiprovider.EmbedRequest, perInput bool) ([][]*genai.Content, *genai.EmbedContentConfig, error) {
	if len(req.Inputs) == 0 {
		return nil, nil, aiprovider.InvalidRequest(errors.New("gemini: inputs are empty"))
	}

	task, prefix, err := embedRole(model, req.InputType)
	if err != nil {
		return nil, nil, err
	}

	cfg := &genai.EmbedContentConfig{TaskType: task}

	if req.Dimensions > 0 {
		dim := int32(req.Dimensions) //nolint:gosec // profile dimensions are small
		cfg.OutputDimensionality = &dim
	}

	contents := make([]*genai.Content, 0, len(req.Inputs))
	for _, text := range req.Inputs {
		contents = append(contents, &genai.Content{Parts: []*genai.Part{{Text: prefix + text}}})
	}

	if !perInput {
		return [][]*genai.Content{contents}, cfg, nil
	}

	calls := make([][]*genai.Content, 0, len(contents))
	for _, c := range contents {
		calls = append(calls, []*genai.Content{c})
	}

	return calls, cfg, nil
}

func embedRole(model string, input aiprovider.EmbedInputType) (task, prefix string, err error) {
	if input == aiprovider.EmbedInputTypeUnspecified {
		return "", "", nil
	}

	if strings.HasPrefix(strings.TrimPrefix(strings.TrimSpace(model), "models/"), "gemini-embedding-2") {
		p, ok := embed2Prefixes[input]
		if !ok {
			return "", "", aiprovider.InvalidRequest(fmt.Errorf("gemini: unknown input type %d", input))
		}

		return "", p, nil
	}

	t, ok := embedTasks[input]
	if !ok {
		return "", "", aiprovider.InvalidRequest(fmt.Errorf("gemini: unknown input type %d", input))
	}

	return t, "", nil
}

// collectEmbeddings joins the responses of one request in order and checks
// that every input got a vector.
func collectEmbeddings(responses []*genai.EmbedContentResponse, inputs int) (aiprovider.EmbedResponse, aiprovider.EmbedUsage, error) {
	var (
		out    aiprovider.EmbedResponse
		tokens int64
	)

	for _, r := range responses {
		for _, e := range r.Embeddings {
			out.Vectors = append(out.Vectors, aiprovider.Embedding{Index: len(out.Vectors), Vector: e.Values})
		}

		if r.UsageMetadata != nil {
			tokens += int64(r.UsageMetadata.PromptTokenCount)
		}
	}

	if err := aiprovider.CheckEmbedCount(len(out.Vectors), inputs,
		fmt.Errorf("gemini: got %d embeddings for %d inputs", len(out.Vectors), inputs)); err != nil {
		return aiprovider.EmbedResponse{}, aiprovider.EmbedUsage{}, err
	}

	return out, aiprovider.EmbedUsage{Tokens: tokens, Chunks: int64(len(out.Vectors))}, nil
}
