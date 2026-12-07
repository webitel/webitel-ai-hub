package gemini

import (
	"context"
	"io"
	"iter"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func (c *client) Stream(ctx context.Context, req aiprovider.LLMRequest) (aiprovider.LLMStream, error) {
	model, contents, cfg, err := c.prepare(req)
	if err != nil {
		return nil, err
	}

	next, stop := iter.Pull2(c.sdk.models.GenerateContentStream(ctx, model, contents, cfg))

	return &llmStream{next: next, stop: stop}, nil
}

// llmStream turns SDK stream frames into Hub events. It folds the frames into
// one response, so the final answer is built by the same parseResponse as a
// unary call. Recv and Close must not run at the same time.
type llmStream struct {
	next    func() (*genai.GenerateContentResponse, error, bool) //nolint:revive // iter.Pull2 shape
	stop    func()
	pending []aiprovider.LLMEvent
	folded  *genai.GenerateContentResponse
	// sawCandidate is set once any frame carries a candidate. The folded
	// response always holds one, so without it a blocked prompt (feedback and
	// no candidates) would look like an empty answer.
	sawCandidate bool
	done         bool
}

func (s *llmStream) Recv(ctx context.Context) (aiprovider.LLMEvent, error) {
	for len(s.pending) == 0 {
		if err := ctx.Err(); err != nil {
			return aiprovider.LLMEvent{}, aiprovider.MapStatus(0, err)
		}

		if s.done {
			return aiprovider.LLMEvent{}, io.EOF
		}

		if err := s.advance(); err != nil {
			return aiprovider.LLMEvent{}, err
		}
	}

	ev := s.pending[0]
	s.pending = s.pending[1:]

	return ev, nil
}

func (s *llmStream) advance() error {
	frame, err, ok := s.next()

	switch {
	case err != nil:
		s.done = true

		return mapError(err)
	case !ok:
		s.done = true

		return s.complete()
	}

	s.fold(frame)
	s.pending = append(s.pending, frameEvents(frame)...)

	return nil
}

func (s *llmStream) complete() error {
	if s.folded != nil && !s.sawCandidate {
		s.folded.Candidates = nil
	}

	resp, usage, err := parseResponse(s.folded)
	if err != nil {
		return err
	}

	s.pending = append(s.pending, aiprovider.LLMEvent{Type: aiprovider.LLMEventCompleted, Response: &resp, Usage: &usage})

	return nil
}

// fold appends the parts of frame to the running response and keeps the last
// finish reason, usage and ids.
func (s *llmStream) fold(frame *genai.GenerateContentResponse) {
	if s.folded == nil {
		s.folded = &genai.GenerateContentResponse{Candidates: []*genai.Candidate{{Content: &genai.Content{}}}}
	}

	f := s.folded

	if frame.ResponseID != "" {
		f.ResponseID = frame.ResponseID
	}

	if frame.ModelVersion != "" {
		f.ModelVersion = frame.ModelVersion
	}

	if frame.UsageMetadata != nil {
		f.UsageMetadata = frame.UsageMetadata
	}

	if frame.PromptFeedback != nil {
		f.PromptFeedback = frame.PromptFeedback
	}

	if len(frame.Candidates) == 0 {
		return
	}

	s.sawCandidate = true

	cand := frame.Candidates[0]
	if cand.FinishReason != "" {
		f.Candidates[0].FinishReason = cand.FinishReason
	}

	if cand.Content != nil {
		f.Candidates[0].Content.Parts = append(f.Candidates[0].Content.Parts, cand.Content.Parts...)
	}
}

func frameEvents(frame *genai.GenerateContentResponse) []aiprovider.LLMEvent {
	if len(frame.Candidates) == 0 || frame.Candidates[0].Content == nil {
		return nil
	}

	var events []aiprovider.LLMEvent

	for _, p := range frame.Candidates[0].Content.Parts {
		if p.Thought {
			continue
		}

		if p.Text != "" {
			events = append(events, aiprovider.LLMEvent{Type: aiprovider.LLMEventTextDelta, Text: p.Text})
		}

		if p.FunctionCall != nil {
			tc := toolCall(p.FunctionCall)
			events = append(events, aiprovider.LLMEvent{Type: aiprovider.LLMEventToolCall, ToolCall: &tc})
		}
	}

	return events
}

func (s *llmStream) Close() error {
	s.stop()

	// A closed stream ends: no queued event and no completion of a cut answer.
	s.pending = nil
	s.done = true

	return nil
}
