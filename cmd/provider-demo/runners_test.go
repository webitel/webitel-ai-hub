package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/static"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

// llmAdapter offers one scripted LLMClient under the provider "demo".
type llmAdapter struct{ c aiprovider.LLMClient }

func (a llmAdapter) Register(r *registry.Registrar) {
	registry.Register[aiprovider.LLMClient](r,
		aiprovider.Descriptor{Provider: "demo", Tier: aiprovider.TierConsumer},
		func(aiprovider.Endpoint, aiprovider.Credential) (aiprovider.LLMClient, error) { return a.c, nil })
}

// testHub is a hub whose profile "chat" leads to c, with the ledger it writes to.
func testHub(t *testing.T, c aiprovider.LLMClient, opts ...hub.Option) (*hub.Hub, *static.MemLedger) {
	t.Helper()

	reg, err := registry.New(llmAdapter{c})
	if err != nil {
		t.Fatal(err)
	}

	profiles := static.NewProfiles(map[string]hub.Target{"chat": {
		Descriptor: aiprovider.Descriptor{Provider: "demo", Tier: aiprovider.TierConsumer},
		Endpoint:   aiprovider.Endpoint{EffectiveModel: "m"},
	}})
	led := static.NewMemLedger(10)

	return hub.New(reg, profiles, led, opts...), led
}

// scriptedLLM answers each call with the next scripted response and records
// the requests it saw.
type scriptedLLM struct {
	responses []aiprovider.LLMResponse
	requests  []aiprovider.LLMRequest
	streams   int
}

func (s *scriptedLLM) next(req aiprovider.LLMRequest) aiprovider.LLMResponse {
	s.requests = append(s.requests, req)

	resp := s.responses[0]
	s.responses = s.responses[1:]

	return resp
}

func (s *scriptedLLM) Generate(_ context.Context, req aiprovider.LLMRequest) (aiprovider.LLMResponse, aiprovider.TokenUsage, error) {
	return s.next(req), tokens(1), nil
}

func (s *scriptedLLM) Stream(_ context.Context, req aiprovider.LLMRequest) (aiprovider.LLMStream, error) {
	s.streams++

	resp := s.next(req)
	u := tokens(1)

	var events []aiprovider.LLMEvent
	if text := resp.Message.Text(); text != "" {
		events = append(events,
			aiprovider.LLMEvent{Type: aiprovider.LLMEventTextDelta, Text: text[:1]},
			aiprovider.LLMEvent{Type: aiprovider.LLMEventTextDelta, Text: text[1:]})
	}

	events = append(events, aiprovider.LLMEvent{Type: aiprovider.LLMEventCompleted, Response: &resp, Usage: &u})

	return &scriptedStream{events: events}, nil
}

type scriptedStream struct {
	events []aiprovider.LLMEvent
}

func (s *scriptedStream) Recv(context.Context) (aiprovider.LLMEvent, error) {
	if len(s.events) == 0 {
		return aiprovider.LLMEvent{}, io.EOF
	}

	ev := s.events[0]
	s.events = s.events[1:]

	return ev, nil
}

func (*scriptedStream) Close() error { return nil }

func tokens(prompt int64) aiprovider.TokenUsage {
	return aiprovider.TokenUsage{BaseTokenUsage: aiprovider.BaseTokenUsage{PromptTokens: prompt}}
}

func textReply(text string) aiprovider.LLMResponse {
	return aiprovider.LLMResponse{Message: aiprovider.Message{
		Role:  aiprovider.RoleAssistant,
		Parts: []aiprovider.Part{{Type: aiprovider.PartText, Text: text}},
	}}
}

func toolReply() aiprovider.LLMResponse {
	return aiprovider.LLMResponse{Message: aiprovider.Message{
		Role:      aiprovider.RoleAssistant,
		ToolCalls: []aiprovider.ToolCall{{ID: "c1", Name: "end_call", Args: json.RawMessage(`{}`)}},
		State:     &aiprovider.ProviderState{Provider: "gemini", Data: json.RawMessage(`{"sig":"x"}`)},
	}}
}

func TestChatWith_toolLoopRunsInOneSessionAndWritesOneRecord(t *testing.T) {
	t.Parallel()

	llm := &scriptedLLM{responses: []aiprovider.LLMResponse{toolReply(), textReply("bye")}}

	tp, spans := recorder()
	h, led := testHub(t, llm, hub.WithTracerProvider(tp))

	res, err := chatWith(context.Background(), h, "chat", chatInput{Prompt: "hi", Tools: true})
	if err != nil {
		t.Fatal(err)
	}

	if res.Text != "bye" || len(res.Turns) != 2 || res.Usage.PromptTokens != 2 {
		t.Fatalf("result = %+v", res)
	}

	recs := led.List()
	if len(recs) != 1 || recs[0].Tokens == nil || recs[0].Tokens.PromptTokens != 2 || recs[0].Outcome != hub.OutcomeOK {
		t.Fatalf("a tool loop is one session, so one record with the summed usage: %+v", recs)
	}

	if len(h.Sessions()) != 0 {
		t.Fatal("the session must be closed when the answer is done")
	}

	counts := map[string]int{}
	for _, s := range spans.Ended() {
		counts[s.Name()]++
	}

	if counts["hub."+hub.StepResolve] != 1 || counts["hub."+hub.StepUsage] != 1 {
		t.Fatalf("the client is bound once per session, not once per turn: %+v", counts)
	}

	second := llm.requests[1].Messages
	if len(second) != 3 {
		t.Fatalf("second request has %d messages, want user, assistant, tool", len(second))
	}

	if second[1].State == nil || string(second[1].State.Data) != `{"sig":"x"}` {
		t.Fatalf("assistant message lost its provider state: %+v", second[1])
	}

	if second[2].Role != aiprovider.RoleTool || len(second[2].ToolResults) != 1 || second[2].ToolResults[0].ID != "c1" {
		t.Fatalf("tool message = %+v", second[2])
	}
}

// failSecondLLM streams the first turn and fails the second.
type failSecondLLM struct{ scriptedLLM }

func (f *failSecondLLM) Stream(ctx context.Context, req aiprovider.LLMRequest) (aiprovider.LLMStream, error) {
	if f.streams >= 1 {
		return nil, errors.New("upstream is down")
	}

	return f.scriptedLLM.Stream(ctx, req)
}

func TestChatWith_toolLoopFailingMidwayClosesTheSessionAndKeepsTheSpend(t *testing.T) {
	t.Parallel()

	llm := &failSecondLLM{scriptedLLM{responses: []aiprovider.LLMResponse{toolReply()}}}

	h, led := testHub(t, llm)

	if _, err := chatWith(context.Background(), h, "chat", chatInput{Prompt: "hi", Tools: true}); err == nil {
		t.Fatal("want the provider failure")
	}

	recs := led.List()
	if len(recs) != 1 || recs[0].Outcome != hub.OutcomeError || recs[0].Tokens == nil || recs[0].Tokens.PromptTokens != 1 {
		t.Fatalf("the spend of the finished turn is recorded once, as an error: %+v", recs)
	}

	if len(h.Sessions()) != 0 {
		t.Fatal("a failed chat must not leave its session open")
	}
}

func TestChatWith_toolChatReportsDeltasOfTheSession(t *testing.T) {
	t.Parallel()

	llm := &scriptedLLM{responses: []aiprovider.LLMResponse{toolReply(), textReply("bye")}}

	h, _ := testHub(t, llm)

	var seen string

	res, err := chatWith(context.Background(), h, "chat", chatInput{
		Prompt: "hi", Tools: true, Stream: true, OnDelta: func(s string) { seen += s },
	})
	if err != nil {
		t.Fatal(err)
	}

	if res.Deltas != 2 || seen != "bye" {
		t.Fatalf("deltas = %d, seen = %q", res.Deltas, seen)
	}
}

func TestChatWith_withoutToolsStopsAfterOneTurn(t *testing.T) {
	t.Parallel()

	llm := &scriptedLLM{responses: []aiprovider.LLMResponse{toolReply()}}

	h, _ := testHub(t, llm)

	res, err := chatWith(context.Background(), h, "chat", chatInput{Prompt: "hi"})
	if err != nil {
		t.Fatal(err)
	}

	if len(res.Turns) != 1 || len(llm.requests[0].Tools) != 0 {
		t.Fatalf("turns=%d tools=%d", len(res.Turns), len(llm.requests[0].Tools))
	}
}

func TestChatWith_streamReportsDeltasAndSameResultAsGenerate(t *testing.T) {
	t.Parallel()

	llm := &scriptedLLM{responses: []aiprovider.LLMResponse{textReply("hello")}}

	var got strings.Builder

	h, led := testHub(t, llm)

	res, err := chatWith(context.Background(), h, "chat", chatInput{
		Prompt:  "hi",
		Stream:  true,
		OnDelta: func(s string) { got.WriteString(s) },
	})
	if err != nil {
		t.Fatal(err)
	}

	if llm.streams != 1 || got.String() != "hello" || res.Deltas != 2 || res.Text != "hello" || res.Usage.PromptTokens != 1 {
		t.Fatalf("streams=%d deltas=%q result=%+v", llm.streams, got.String(), res)
	}

	if recs := led.List(); len(recs) != 1 || !recs[0].Streamed {
		t.Fatalf("a streamed call must be recorded once as streamed: %+v", recs)
	}
}

type brokenStreamLLM struct{ scriptedLLM }

func (*brokenStreamLLM) Stream(context.Context, aiprovider.LLMRequest) (aiprovider.LLMStream, error) {
	return &scriptedStream{events: []aiprovider.LLMEvent{{Type: aiprovider.LLMEventTextDelta, Text: "x"}}}, nil
}

func TestChatWith_streamEndingBeforeCompletionIsAnError(t *testing.T) {
	t.Parallel()

	h, led := testHub(t, &brokenStreamLLM{})

	_, err := chatWith(context.Background(), h, "chat", chatInput{Prompt: "hi", Stream: true})
	if err == nil || errors.Is(err, io.EOF) || !strings.Contains(err.Error(), "before completion") {
		t.Fatalf("err = %v", err)
	}

	if recs := led.List(); len(recs) != 1 || recs[0].Outcome != hub.OutcomeError {
		t.Fatalf("the failed stream must be recorded as an error: %+v", recs)
	}
}
