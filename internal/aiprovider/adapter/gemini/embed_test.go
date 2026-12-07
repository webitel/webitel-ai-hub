package gemini

import (
	"testing"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestEmbedCalls_ConsumerBatchesEnterpriseSplits(t *testing.T) {
	t.Parallel()

	req := aiprovider.EmbedRequest{Inputs: []string{"a", "b", "c"}}

	batch, _, err := embedCalls("gemini-embedding-001", req, false)
	if err != nil {
		t.Fatal(err)
	}

	if len(batch) != 1 || len(batch[0]) != 3 {
		t.Errorf("batch shape = %d calls", len(batch))
	}

	split, _, err := embedCalls("gemini-embedding-001", req, true)
	if err != nil {
		t.Fatal(err)
	}

	if len(split) != 3 || len(split[0]) != 1 {
		t.Errorf("split shape = %d calls", len(split))
	}
}

func TestEmbedCalls_RoleAndDimensions(t *testing.T) {
	t.Parallel()

	req := aiprovider.EmbedRequest{Inputs: []string{"q"}, InputType: aiprovider.EmbedInputTypeSearchQuery, Dimensions: 256}

	calls, cfg, err := embedCalls("models/gemini-embedding-001", req, false)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.TaskType != "RETRIEVAL_QUERY" || cfg.OutputDimensionality == nil || *cfg.OutputDimensionality != 256 {
		t.Errorf("cfg = %+v", cfg)
	}

	if got := calls[0][0].Parts[0].Text; got != "q" {
		t.Errorf("text = %q, want unchanged", got)
	}
}

func TestEmbedCalls_Embedding2UsesPrefixNotTaskType(t *testing.T) {
	t.Parallel()

	req := aiprovider.EmbedRequest{Inputs: []string{"doc"}, InputType: aiprovider.EmbedInputTypeSearchDocument}

	calls, cfg, err := embedCalls("gemini-embedding-2-preview", req, false)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.TaskType != "" {
		t.Errorf("taskType = %q, want empty", cfg.TaskType)
	}

	if got := calls[0][0].Parts[0].Text; got != "title: none | text: doc" {
		t.Errorf("text = %q", got)
	}
}

func TestEmbedCalls_Rejects(t *testing.T) {
	t.Parallel()

	if _, _, err := embedCalls("m", aiprovider.EmbedRequest{}, false); err == nil {
		t.Error("empty inputs must fail")
	}

	bad := aiprovider.EmbedRequest{Inputs: []string{"x"}, InputType: aiprovider.EmbedInputType(99)}
	if _, _, err := embedCalls("m", bad, false); err == nil {
		t.Error("unknown input type must fail")
	}
}

func TestCollectEmbeddings_OrderCountAndTokens(t *testing.T) {
	t.Parallel()

	responses := []*genai.EmbedContentResponse{
		{Embeddings: []*genai.ContentEmbedding{{Values: []float32{1}}, {Values: []float32{2}}}, UsageMetadata: &genai.UsageMetadata{PromptTokenCount: 3}},
		{Embeddings: []*genai.ContentEmbedding{{Values: []float32{3}}}, UsageMetadata: &genai.UsageMetadata{PromptTokenCount: 4}},
	}

	out, usage, err := collectEmbeddings(responses, 3)
	if err != nil {
		t.Fatal(err)
	}

	if len(out.Vectors) != 3 || out.Vectors[2].Index != 2 || out.Vectors[2].Vector[0] != 3 {
		t.Errorf("vectors = %+v", out.Vectors)
	}

	if usage.Chunks != 3 || usage.Tokens != 7 {
		t.Errorf("usage = %+v", usage)
	}

	if _, _, err := collectEmbeddings(responses, 4); err == nil {
		t.Error("count mismatch must fail")
	}
}
