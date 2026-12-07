package gemini

import (
	"context"
	"errors"
	"io"
	"iter"
	"testing"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

type fakeModels struct {
	gen       func(model string, contents []*genai.Content, cfg *genai.GenerateContentConfig) (*genai.GenerateContentResponse, error)
	stream    []*genai.GenerateContentResponse
	streamErr error
	embed     func(model string, contents []*genai.Content, cfg *genai.EmbedContentConfig) (*genai.EmbedContentResponse, error)
	embedCall int
	streamCfg *genai.GenerateContentConfig
	streamIn  []*genai.Content
}

func (f *fakeModels) GenerateContent(_ context.Context, model string, c []*genai.Content, cfg *genai.GenerateContentConfig) (*genai.GenerateContentResponse, error) {
	return f.gen(model, c, cfg)
}

func (f *fakeModels) GenerateContentStream(_ context.Context, _ string, c []*genai.Content, cfg *genai.GenerateContentConfig) iter.Seq2[*genai.GenerateContentResponse, error] {
	f.streamIn, f.streamCfg = c, cfg

	return func(yield func(*genai.GenerateContentResponse, error) bool) {
		for _, r := range f.stream {
			if !yield(r, nil) {
				return
			}
		}

		if f.streamErr != nil {
			yield(nil, f.streamErr)
		}
	}
}

func (f *fakeModels) EmbedContent(_ context.Context, model string, c []*genai.Content, cfg *genai.EmbedContentConfig) (*genai.EmbedContentResponse, error) {
	f.embedCall++

	return f.embed(model, c, cfg)
}

func newClient(tier aiprovider.Tier, m models) *client {
	return &client{tier: tier, ep: aiprovider.Endpoint{EffectiveModel: "models/gemini-x"}, sdk: sdk{models: m}}
}

func userMsg(text string) []aiprovider.Message {
	return []aiprovider.Message{{Role: aiprovider.RoleUser, Parts: []aiprovider.Part{{Text: text}}}}
}

func textResp(text string) *genai.GenerateContentResponse {
	return &genai.GenerateContentResponse{Candidates: []*genai.Candidate{{
		Content: &genai.Content{Parts: []*genai.Part{{Text: text}}},
	}}}
}

func TestGenerate_CallsSDKWithBareModelAndMapsAnswer(t *testing.T) {
	t.Parallel()

	var gotModel string

	c := newClient(aiprovider.TierConsumer, &fakeModels{gen: func(model string, _ []*genai.Content, _ *genai.GenerateContentConfig) (*genai.GenerateContentResponse, error) {
		gotModel = model

		return textResp("hi"), nil
	}})

	out, _, err := c.Generate(t.Context(), aiprovider.LLMRequest{Messages: userMsg("x")})
	if err != nil {
		t.Fatal(err)
	}

	if gotModel != "gemini-x" || out.Message.Text() != "hi" {
		t.Errorf("model = %q, text = %q", gotModel, out.Message.Text())
	}
}

func TestGenerate_MapsSDKError(t *testing.T) {
	t.Parallel()

	c := newClient(aiprovider.TierConsumer, &fakeModels{gen: func(string, []*genai.Content, *genai.GenerateContentConfig) (*genai.GenerateContentResponse, error) {
		return nil, genai.APIError{Code: 429}
	}})

	if _, _, err := c.Generate(t.Context(), aiprovider.LLMRequest{Messages: userMsg("x")}); !errors.Is(err, aiprovider.ErrQuotaExceeded) {
		t.Errorf("err = %v", err)
	}
}

func TestGenerate_EmptyModelIsInvalid(t *testing.T) {
	t.Parallel()

	c := &client{tier: aiprovider.TierConsumer, sdk: sdk{models: &fakeModels{}}}

	if _, _, err := c.Generate(t.Context(), aiprovider.LLMRequest{Messages: userMsg("x")}); !errors.Is(err, aiprovider.ErrInvalidRequest) {
		t.Errorf("err = %v", err)
	}
}

func TestStream_DeltasToolCallsThenCompletedThenEOF(t *testing.T) {
	t.Parallel()

	last := &genai.GenerateContentResponse{
		ResponseID: "r9",
		Candidates: []*genai.Candidate{{
			FinishReason: genai.FinishReasonStop,
			Content: &genai.Content{Parts: []*genai.Part{
				{Text: "lo"},
				{FunctionCall: &genai.FunctionCall{ID: "c1", Name: "f", Args: map[string]any{"a": 1.0}}, ThoughtSignature: []byte("sig")},
			}},
		}},
		UsageMetadata: &genai.GenerateContentResponseUsageMetadata{PromptTokenCount: 3, CandidatesTokenCount: 2},
	}

	c := newClient(aiprovider.TierConsumer, &fakeModels{stream: []*genai.GenerateContentResponse{textResp("hel"), last}})

	s, err := c.Stream(t.Context(), aiprovider.LLMRequest{Messages: userMsg("x")})
	if err != nil {
		t.Fatal(err)
	}

	defer s.Close()

	var (
		deltas string
		calls  []string
		done   *aiprovider.LLMEvent
	)

	for {
		ev, err := s.Recv(t.Context())
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			t.Fatal(err)
		}

		switch ev.Type {
		case aiprovider.LLMEventTextDelta:
			deltas += ev.Text
		case aiprovider.LLMEventToolCall:
			calls = append(calls, ev.ToolCall.Name)
		case aiprovider.LLMEventCompleted:
			done = &ev
		case aiprovider.LLMEventUnspecified:
			t.Fatal("unspecified event")
		}
	}

	if deltas != "hello" || len(calls) != 1 || calls[0] != "f" {
		t.Errorf("deltas = %q, calls = %v", deltas, calls)
	}

	if done == nil || done.Response.Message.Text() != "hello" || done.Response.Meta.ResponseID != "r9" {
		t.Fatalf("completed = %+v", done)
	}

	if done.Usage.PromptTokens != 3 || done.Response.Message.State == nil {
		t.Errorf("usage = %+v state = %+v", done.Usage, done.Response.Message.State)
	}

	if done.Response.FinishReason != aiprovider.FinishToolCalls {
		t.Errorf("finish = %v", done.Response.FinishReason)
	}
}

func TestStream_ErrorMidwayIsMapped(t *testing.T) {
	t.Parallel()

	c := newClient(aiprovider.TierConsumer, &fakeModels{stream: []*genai.GenerateContentResponse{textResp("a")}, streamErr: genai.APIError{Code: 503}})

	s, err := c.Stream(t.Context(), aiprovider.LLMRequest{Messages: userMsg("x")})
	if err != nil {
		t.Fatal(err)
	}

	defer s.Close()

	_, _ = s.Recv(t.Context())

	if _, err := s.Recv(t.Context()); !errors.Is(err, aiprovider.ErrFailed) {
		t.Errorf("err = %v", err)
	}
}

func TestStream_RecvHonorsCanceledContext(t *testing.T) {
	t.Parallel()

	c := newClient(aiprovider.TierConsumer, &fakeModels{stream: []*genai.GenerateContentResponse{textResp("a")}})

	s, err := c.Stream(t.Context(), aiprovider.LLMRequest{Messages: userMsg("x")})
	if err != nil {
		t.Fatal(err)
	}

	defer s.Close()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := s.Recv(ctx); !errors.Is(err, aiprovider.ErrTimeout) && !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

func TestEmbed_ConsumerOneCallEnterpriseOnePerInput(t *testing.T) {
	t.Parallel()

	embed := func(_ string, c []*genai.Content, _ *genai.EmbedContentConfig) (*genai.EmbedContentResponse, error) {
		out := &genai.EmbedContentResponse{}
		for range c {
			out.Embeddings = append(out.Embeddings, &genai.ContentEmbedding{Values: []float32{1}})
		}

		return out, nil
	}
	req := aiprovider.EmbedRequest{Inputs: []string{"a", "b"}}

	cons := &fakeModels{embed: embed}
	if out, usage, err := newClient(aiprovider.TierConsumer, cons).Embed(t.Context(), req); err != nil || len(out.Vectors) != 2 || usage.Chunks != 2 || cons.embedCall != 1 {
		t.Errorf("consumer: %v %+v calls=%d", err, out, cons.embedCall)
	}

	ent := &fakeModels{embed: embed}
	if out, _, err := newClient(aiprovider.TierEnterprise, ent).Embed(t.Context(), req); err != nil || len(out.Vectors) != 2 || ent.embedCall != 2 {
		t.Errorf("enterprise: %v %+v calls=%d", err, out, ent.embedCall)
	}
}

func TestEmbed_SDKErrorIsMapped(t *testing.T) {
	t.Parallel()

	m := &fakeModels{embed: func(string, []*genai.Content, *genai.EmbedContentConfig) (*genai.EmbedContentResponse, error) {
		return nil, genai.APIError{Code: 401}
	}}

	if _, _, err := newClient(aiprovider.TierConsumer, m).Embed(t.Context(), aiprovider.EmbedRequest{Inputs: []string{"a"}}); !errors.Is(err, aiprovider.ErrAuthFailed) {
		t.Errorf("err = %v", err)
	}
}
