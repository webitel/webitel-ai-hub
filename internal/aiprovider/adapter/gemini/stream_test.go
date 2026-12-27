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

// countingModels counts the frames the SDK iterator produced and whether a
// stream was opened at all.
type countingModels struct {
	*fakeModels

	opened   int
	produced int
}

func (m *countingModels) GenerateContentStream(_ context.Context, _ string, _ []*genai.Content, _ *genai.GenerateContentConfig) iter.Seq2[*genai.GenerateContentResponse, error] {
	m.opened++

	return func(yield func(*genai.GenerateContentResponse, error) bool) {
		for _, r := range m.stream {
			m.produced++

			if !yield(r, nil) {
				return
			}
		}
	}
}

func openStream(t *testing.T, m models) aiprovider.LLMStream {
	t.Helper()

	s, err := newClient(aiprovider.TierConsumer, m).Stream(t.Context(), aiprovider.LLMRequest{Messages: userMsg("x")})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = s.Close() })

	return s
}

// drainStream reads until io.EOF or an error.
func drainStream(t *testing.T, s aiprovider.LLMStream) ([]aiprovider.LLMEvent, error) {
	t.Helper()

	var events []aiprovider.LLMEvent

	for {
		ev, err := s.Recv(t.Context())
		if errors.Is(err, io.EOF) {
			return events, nil
		}

		if err != nil {
			return events, err
		}

		events = append(events, ev)
	}
}

func TestStream_BadRequestNeverReachesTheSDK(t *testing.T) {
	t.Parallel()

	m := &countingModels{fakeModels: &fakeModels{}}

	if _, err := newClient(aiprovider.TierConsumer, m).Stream(t.Context(), aiprovider.LLMRequest{}); !errors.Is(err, aiprovider.ErrInvalidRequest) {
		t.Errorf("err = %v, want ErrInvalidRequest", err)
	}

	if m.opened != 0 {
		t.Errorf("streams opened = %d, want 0", m.opened)
	}
}

// A blocked prompt comes back with feedback and no candidates. Generate reports
// it as filtered, so the stream must not turn it into an empty answer.
func TestStream_BlockedPromptIsContentFiltered(t *testing.T) {
	t.Parallel()

	blocked := &genai.GenerateContentResponse{PromptFeedback: &genai.GenerateContentResponsePromptFeedback{BlockReason: genai.BlockedReasonSafety}}
	s := openStream(t, &fakeModels{stream: []*genai.GenerateContentResponse{blocked}})

	events, err := drainStream(t, s)
	if !errors.Is(err, aiprovider.ErrContentFiltered) {
		t.Errorf("err = %v, events = %+v, want ErrContentFiltered", err, events)
	}
}

func TestStream_EmptyStreamIsAFailure(t *testing.T) {
	t.Parallel()

	s := openStream(t, &fakeModels{})

	if _, err := drainStream(t, s); !errors.Is(err, aiprovider.ErrFailed) {
		t.Errorf("err = %v, want ErrFailed", err)
	}
}

func TestStream_ThoughtPartsAreHidden(t *testing.T) {
	t.Parallel()

	frame := &genai.GenerateContentResponse{Candidates: []*genai.Candidate{{
		Content: &genai.Content{Parts: []*genai.Part{{Text: "let me think", Thought: true}, {Text: "answer"}}},
	}}}

	events, err := drainStream(t, openStream(t, &fakeModels{stream: []*genai.GenerateContentResponse{frame}}))
	if err != nil {
		t.Fatal(err)
	}

	if len(events) != 2 || events[0].Text != "answer" || events[1].Response.Message.Text() != "answer" {
		t.Errorf("events = %+v, want the visible text only", events)
	}
}

func TestStream_MetadataComesFromWhicheverFrameCarriesIt(t *testing.T) {
	t.Parallel()

	first := &genai.GenerateContentResponse{ResponseID: "r1", ModelVersion: "m1", Candidates: []*genai.Candidate{{Content: &genai.Content{Parts: []*genai.Part{{Text: "a"}}}}}}
	last := &genai.GenerateContentResponse{
		Candidates:    []*genai.Candidate{{FinishReason: genai.FinishReasonMaxTokens}},
		UsageMetadata: &genai.GenerateContentResponseUsageMetadata{PromptTokenCount: 5, CandidatesTokenCount: 7},
	}

	events, err := drainStream(t, openStream(t, &fakeModels{stream: []*genai.GenerateContentResponse{first, last}}))
	if err != nil {
		t.Fatal(err)
	}

	done := events[len(events)-1]
	if done.Type != aiprovider.LLMEventCompleted {
		t.Fatalf("last event = %+v", done)
	}

	if done.Response.Meta.ResponseID != "r1" || done.Response.Meta.ResponseModel != "m1" {
		t.Errorf("meta = %+v", done.Response.Meta)
	}

	if done.Response.FinishReason != aiprovider.FinishLength || done.Usage.PromptTokens != 5 || done.Usage.ResponseTokens != 7 {
		t.Errorf("finish = %v usage = %+v", done.Response.FinishReason, done.Usage)
	}
}

func TestStream_CloseStopsTheSDKAndEndsRecv(t *testing.T) {
	t.Parallel()

	m := &countingModels{fakeModels: &fakeModels{stream: []*genai.GenerateContentResponse{textResp("a"), textResp("b"), textResp("c")}}}

	s, err := newClient(aiprovider.TierConsumer, m).Stream(t.Context(), aiprovider.LLMRequest{Messages: userMsg("x")})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.Recv(t.Context()); err != nil {
		t.Fatal(err)
	}

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	if m.produced != 1 {
		t.Errorf("frames produced = %d, want the iterator stopped after 1", m.produced)
	}

	ev, err := s.Recv(t.Context())
	if !errors.Is(err, io.EOF) {
		t.Errorf("Recv after Close = %+v, %v, want io.EOF and no completion", ev, err)
	}
}
