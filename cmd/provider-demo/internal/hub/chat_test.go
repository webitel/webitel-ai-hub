package hub_test

import (
	"context"
	"errors"
	"go.opentelemetry.io/otel/codes"
	"io"
	"sync/atomic"
	"testing"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

type scriptedLLM struct {
	resp    aiprovider.LLMResponse
	usage   aiprovider.TokenUsage
	err     error // Generate fails with it
	openErr error // Stream fails to open with it
	events  []aiprovider.LLMEvent
	endErr  error // Recv returns it after the events; io.EOF when nil
	closed  *atomic.Int32
}

func (s scriptedLLM) Generate(context.Context, aiprovider.LLMRequest) (aiprovider.LLMResponse, aiprovider.TokenUsage, error) {
	return s.resp, s.usage, s.err
}

func (s scriptedLLM) Stream(context.Context, aiprovider.LLMRequest) (aiprovider.LLMStream, error) {
	if s.openErr != nil {
		return nil, s.openErr
	}

	return &scriptedStream{events: s.events, endErr: s.endErr, closed: s.closed}, nil
}

type scriptedStream struct {
	events []aiprovider.LLMEvent
	next   int
	endErr error
	closed *atomic.Int32
}

func (s *scriptedStream) Recv(context.Context) (aiprovider.LLMEvent, error) {
	if s.next < len(s.events) {
		ev := s.events[s.next]
		s.next++

		return ev, nil
	}

	if s.endErr != nil {
		return aiprovider.LLMEvent{}, s.endErr
	}

	return aiprovider.LLMEvent{}, io.EOF
}

func (s *scriptedStream) Close() error {
	if s.closed != nil {
		s.closed.Add(1)
	}

	return nil
}

func answer(text string) aiprovider.LLMResponse {
	return aiprovider.LLMResponse{Message: aiprovider.Message{
		Role:  aiprovider.RoleAssistant,
		Parts: []aiprovider.Part{{Type: aiprovider.PartText, Text: text}},
	}}
}

func streamOf(text string, u aiprovider.TokenUsage) []aiprovider.LLMEvent {
	resp := answer(text)

	return []aiprovider.LLMEvent{
		{Type: aiprovider.LLMEventTextDelta, Text: text},
		{Type: aiprovider.LLMEventCompleted, Response: &resp, Usage: &u},
	}
}

func tokens(prompt, out int64) aiprovider.TokenUsage {
	return aiprovider.TokenUsage{BaseTokenUsage: aiprovider.BaseTokenUsage{PromptTokens: prompt, ResponseTokens: out}}
}

func TestChat_returnsAnswerAndRecordsTokensOnce(t *testing.T) {
	h, l, rec := tracedHub(t, vendor{llm: scriptedLLM{resp: answer("hi"), usage: tokens(7, 3)}})

	res, err := h.Chat(context.Background(), "chat", aiprovider.LLMRequest{})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}

	if res.Response.Message.Parts[0].Text != "hi" {
		t.Fatalf("response = %+v", res.Response)
	}

	recs := l.all()
	if len(recs) != 1 {
		t.Fatalf("records = %d, want 1", len(recs))
	}

	r := recs[0]
	if r.Kind != hub.KindChat || r.Streamed || r.Outcome != hub.OutcomeOK || r.Model != "chat-1" {
		t.Fatalf("record = %+v", r)
	}

	if r.Tokens == nil || r.Tokens.PromptTokens != 7 || r.Tokens.ResponseTokens != 3 {
		t.Fatalf("record usage = %+v", r.Tokens)
	}

	if got := stepSpans(rec); len(got) != 4 || got[3] != "hub."+hub.StepUsage {
		t.Fatalf("steps = %v", got)
	}
}

func TestChat_providerErrorIsRecordedOnce(t *testing.T) {
	boom := errors.New("rate limited")
	h, l := newHub(t, vendor{llm: scriptedLLM{err: boom}})

	if _, err := h.Chat(context.Background(), "chat", aiprovider.LLMRequest{}); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}

	if recs := l.all(); len(recs) != 1 || recs[0].Outcome != hub.OutcomeError {
		t.Fatalf("records = %+v", recs)
	}
}

func drain(t *testing.T, s *hub.ChatStream) (deltas string) {
	t.Helper()

	for {
		ev, err := s.Recv(context.Background())
		if errors.Is(err, io.EOF) {
			return deltas
		}

		if err != nil {
			t.Fatalf("Recv: %v", err)
		}

		deltas += ev.Text
	}
}

func TestChatStream_deliversEventsAndRecordsAtCompletionOnce(t *testing.T) {
	h, l, rec := tracedHub(t, vendor{llm: scriptedLLM{events: streamOf("hi", tokens(5, 2))}})

	open, err := h.ChatStream(context.Background(), "chat", aiprovider.LLMRequest{})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}

	if got := drain(t, open.Stream); got != "hi" {
		t.Fatalf("text = %q", got)
	}

	if err := open.Stream.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	recs := l.all()
	if len(recs) != 1 {
		t.Fatalf("records = %d, want 1 (completion, EOF and Close are one call)", len(recs))
	}

	if r := recs[0]; !r.Streamed || r.Outcome != hub.OutcomeOK || r.Tokens == nil || r.Tokens.PromptTokens != 5 {
		t.Fatalf("record = %+v", r)
	}

	if got := stepSpans(rec); got[len(got)-1] != "hub."+hub.StepUsage {
		t.Fatalf("steps = %v", got)
	}
}

func TestChatStream_closedBeforeCompletionIsRecordedAsError(t *testing.T) {
	var closed atomic.Int32

	h, l := newHub(t, vendor{llm: scriptedLLM{events: streamOf("hi", tokens(5, 2)), closed: &closed}})

	open, err := h.ChatStream(context.Background(), "chat", aiprovider.LLMRequest{})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}

	_ = open.Stream.Close()
	_ = open.Stream.Close()

	if closed.Load() == 0 {
		t.Fatal("the provider stream was not closed")
	}

	if recs := l.all(); len(recs) != 1 || recs[0].Outcome != hub.OutcomeError {
		t.Fatalf("records = %+v", recs)
	}
}

func TestChatStream_failureInTheMiddleIsRecordedOnce(t *testing.T) {
	boom := errors.New("connection reset")
	events := streamOf("hi", tokens(5, 2))[:1]
	h, l := newHub(t, vendor{llm: scriptedLLM{events: events, endErr: boom}})

	open, err := h.ChatStream(context.Background(), "chat", aiprovider.LLMRequest{})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}

	_, _ = open.Stream.Recv(context.Background())

	if _, err := open.Stream.Recv(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}

	_ = open.Stream.Close()

	if recs := l.all(); len(recs) != 1 || recs[0].Outcome != hub.OutcomeError {
		t.Fatalf("records = %+v", recs)
	}
}

func TestChatStream_openFailureIsRecordedAndHasNoStream(t *testing.T) {
	boom := errors.New("bad key")
	h, l, rec := tracedHub(t, vendor{llm: scriptedLLM{openErr: boom}})

	open, err := h.ChatStream(context.Background(), "chat", aiprovider.LLMRequest{})
	if !errors.Is(err, boom) || open.Stream != nil {
		t.Fatalf("err = %v, stream = %v", err, open.Stream)
	}

	if recs := l.all(); len(recs) != 1 || recs[0].Outcome != hub.OutcomeError || !recs[0].Streamed {
		t.Fatalf("records = %+v", recs)
	}

	if last := stepSpanAt(t, rec, -1); last.Name() != "hub."+hub.StepCall || last.Status().Code != codes.Error {
		t.Fatalf("the steps must end at the failed call: %v", stepSpans(rec))
	}
}
