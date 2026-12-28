package gemini

import (
	"testing"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestEmbedCall_RoleAndDimensions(t *testing.T) {
	t.Parallel()

	req := aiprovider.EmbedRequest{Inputs: []string{"q"}, InputType: aiprovider.EmbedInputTypeSearchQuery, Dimensions: 256}

	contents, cfg, err := embedCall("models/gemini-embedding-001", req)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.TaskType != "RETRIEVAL_QUERY" || cfg.OutputDimensionality == nil || *cfg.OutputDimensionality != 256 {
		t.Errorf("cfg = %+v", cfg)
	}

	if got := contents[0].Parts[0].Text; got != "q" {
		t.Errorf("text = %q, want unchanged", got)
	}
}

func TestEmbedCall_Embedding2UsesPrefixNotTaskType(t *testing.T) {
	t.Parallel()

	req := aiprovider.EmbedRequest{Inputs: []string{"doc"}, InputType: aiprovider.EmbedInputTypeSearchDocument}

	contents, cfg, err := embedCall("gemini-embedding-2-preview", req)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.TaskType != "" {
		t.Errorf("taskType = %q, want empty", cfg.TaskType)
	}

	if got := contents[0].Parts[0].Text; got != "title: none | text: doc" {
		t.Errorf("text = %q", got)
	}
}

func TestEmbedCall_Rejects(t *testing.T) {
	t.Parallel()

	if _, _, err := embedCall("m", aiprovider.EmbedRequest{}); err == nil {
		t.Error("empty inputs must fail")
	}

	bad := aiprovider.EmbedRequest{Inputs: []string{"x"}, InputType: aiprovider.EmbedInputType(99)}
	if _, _, err := embedCall("m", bad); err == nil {
		t.Error("unknown input type must fail")
	}
}

func TestParseEmbeddings_OrderCountAndTokens(t *testing.T) {
	t.Parallel()

	resp := &genai.EmbedContentResponse{
		Embeddings:    []*genai.ContentEmbedding{{Values: []float32{1}}, {Values: []float32{2}}},
		UsageMetadata: &genai.UsageMetadata{PromptTokenCount: 3},
	}

	out, usage, err := parseEmbeddings(resp, 2)
	if err != nil {
		t.Fatal(err)
	}

	if len(out.Vectors) != 2 || out.Vectors[1].Index != 1 || out.Vectors[1].Vector[0] != 2 {
		t.Errorf("vectors = %+v", out.Vectors)
	}

	if usage.Chunks != 2 || usage.Tokens != 3 {
		t.Errorf("usage = %+v", usage)
	}

	if _, usage, err = parseEmbeddings(resp, 3); err == nil || usage.Tokens != 3 {
		t.Errorf("count mismatch: err = %v, usage = %+v", err, usage)
	}
}

func TestParseEmbeddings_TokensOfVectors(t *testing.T) {
	t.Parallel()

	vector := func(tokens float32) *genai.ContentEmbedding {
		return &genai.ContentEmbedding{Values: []float32{1}, Statistics: &genai.ContentEmbeddingStatistics{TokenCount: tokens}}
	}

	resp := &genai.EmbedContentResponse{Embeddings: []*genai.ContentEmbedding{vector(3), vector(4)}}

	if _, usage, err := parseEmbeddings(resp, 2); err != nil || usage.Tokens != 7 {
		t.Errorf("per vector: usage = %+v, err = %v", usage, err)
	}

	resp.UsageMetadata = &genai.UsageMetadata{PromptTokenCount: 9}

	if _, usage, err := parseEmbeddings(resp, 2); err != nil || usage.Tokens != 9 {
		t.Errorf("response total: usage = %+v, err = %v", usage, err)
	}
}
