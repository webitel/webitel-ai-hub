package hub_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// sequenceLLM answers each Stream call with the next scripted turn and keeps
// the requests it saw.
type sequenceLLM struct {
	mu       sync.Mutex
	turns    [][]aiprovider.LLMEvent
	failTurn int // 1-based turn whose stream fails after its events
	failErr  error
	reqs     []aiprovider.LLMRequest
}

func (s *sequenceLLM) Generate(context.Context, aiprovider.LLMRequest) (aiprovider.LLMResponse, aiprovider.TokenUsage, error) {
	return aiprovider.LLMResponse{}, aiprovider.TokenUsage{}, errors.New("sequenceLLM streams only")
}

func (s *sequenceLLM) Stream(_ context.Context, req aiprovider.LLMRequest) (aiprovider.LLMStream, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	i := len(s.reqs)
	s.reqs = append(s.reqs, req)

	if i >= len(s.turns) {
		return nil, errors.New("script exhausted")
	}

	st := &scriptedStream{events: s.turns[i]}
	if s.failTurn == i+1 {
		st.endErr = s.failErr
	}

	return st, nil
}

func (s *sequenceLLM) requests() []aiprovider.LLMRequest {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]aiprovider.LLMRequest(nil), s.reqs...)
}

func toolTurn(call aiprovider.ToolCall, u aiprovider.TokenUsage) []aiprovider.LLMEvent {
	resp := aiprovider.LLMResponse{Message: aiprovider.Message{
		Role:      aiprovider.RoleAssistant,
		ToolCalls: []aiprovider.ToolCall{call},
		State:     &aiprovider.ProviderState{Provider: "vendor", Data: json.RawMessage(`"sig"`)},
	}}

	return []aiprovider.LLMEvent{
		{Type: aiprovider.LLMEventToolCall, ToolCall: &call},
		{Type: aiprovider.LLMEventCompleted, Response: &resp, Usage: &u},
	}
}

var weatherCall = aiprovider.ToolCall{ID: "c1", Name: "weather", Args: json.RawMessage(`{"city":"Kyiv"}`)}

func openChat(t *testing.T, h *hub.Hub, opts hub.ChatOptions) *hub.ChatSession {
	t.Helper()

	s, err := h.OpenChat(context.Background(), "chat", opts)
	if err != nil {
		t.Fatalf("OpenChat: %v", err)
	}

	return s
}

// readTurn reads events up to the one that ends the turn.
func readTurn(t *testing.T, s *hub.ChatSession) (text string, end hub.Event) {
	t.Helper()

	for {
		ev, err := s.Recv(context.Background())
		if err != nil {
			t.Fatalf("Recv: %v", err)
		}

		if ev.Type == hub.EventText {
			text += ev.Text

			continue
		}

		return text, ev
	}
}

func TestChatSession_turnStreamsTextThenEndsWithUsage(t *testing.T) {
	llm := &sequenceLLM{turns: [][]aiprovider.LLMEvent{streamOf("hello", tokens(5, 2))}}
	h, _ := newHub(t, vendor{llm: llm})
	tools := []aiprovider.Tool{{Name: "weather"}}
	s := openChat(t, h, hub.ChatOptions{Instructions: "be brief", Tools: tools})

	if err := s.Send("hi"); err != nil {
		t.Fatalf("Send: %v", err)
	}

	text, end := readTurn(t, s)
	if text != "hello" || end.Type != hub.EventTurnDone || end.Usage == nil || end.Usage.PromptTokens != 5 {
		t.Fatalf("text = %q, end = %+v", text, end)
	}

	req := llm.requests()[0]
	if req.Instructions != "be brief" || len(req.Tools) != 1 || len(req.Messages) != 1 ||
		req.Messages[0].Role != aiprovider.RoleUser || req.Messages[0].Text() != "hi" {
		t.Fatalf("request = %+v", req)
	}
}

func TestChatSession_toolRoundTripKeepsHistoryAndRecordsTheSumOnClose(t *testing.T) {
	llm := &sequenceLLM{turns: [][]aiprovider.LLMEvent{
		toolTurn(weatherCall, tokens(10, 1)),
		streamOf("sunny", tokens(14, 3)),
	}}
	h, l := newHub(t, vendor{llm: llm})
	s := openChat(t, h, hub.ChatOptions{})

	_ = s.Send("weather?")

	_, end := readTurn(t, s)
	if end.Type != hub.EventToolCalls || len(end.ToolCalls) != 1 || end.ToolCalls[0].ID != "c1" {
		t.Fatalf("end = %+v", end)
	}

	out := json.RawMessage(`{"t":1}`)
	if err := s.SendToolResults([]aiprovider.ToolResult{{ID: "c1", Name: "weather", Output: out}}); err != nil {
		t.Fatalf("SendToolResults: %v", err)
	}

	text, end := readTurn(t, s)
	if text != "sunny" || end.Type != hub.EventTurnDone {
		t.Fatalf("text = %q, end = %+v", text, end)
	}

	msgs := llm.requests()[1].Messages
	if len(msgs) != 3 || msgs[1].Role != aiprovider.RoleAssistant || msgs[1].State == nil ||
		msgs[1].State.Provider != "vendor" || msgs[2].Role != aiprovider.RoleTool || msgs[2].ToolResults[0].ID != "c1" {
		t.Fatalf("second request must carry the assistant turn with its state and the tool result: %+v", msgs)
	}

	if len(l.all()) != 0 {
		t.Fatal("the spend is recorded when the session ends, not per turn")
	}

	_ = s.Close()

	recs := l.all()
	if len(recs) != 1 {
		t.Fatalf("records = %d, want 1", len(recs))
	}

	r := recs[0]
	if r.ID != s.ID() || r.Kind != hub.KindChat || !r.Streamed || r.Outcome != hub.OutcomeOK ||
		r.Tokens == nil || r.Tokens.PromptTokens != 24 || r.Tokens.ResponseTokens != 4 {
		t.Fatalf("record = %+v", r)
	}
}

func TestChatSession_callsOutOfOrderAreRejectedAndChangeNothing(t *testing.T) {
	llm := &sequenceLLM{turns: [][]aiprovider.LLMEvent{
		toolTurn(weatherCall, tokens(1, 1)),
		streamOf("ok", tokens(1, 1)),
	}}
	h, _ := newHub(t, vendor{llm: llm})
	s := openChat(t, h, hub.ChatOptions{})

	if _, err := s.Recv(context.Background()); !errors.Is(err, hub.ErrOutOfOrder) {
		t.Fatalf("Recv before Send: %v", err)
	}

	_ = s.Send("go")
	readTurn(t, s)

	if err := s.Send("again"); !errors.Is(err, hub.ErrOutOfOrder) {
		t.Fatalf("Send while tools are pending: %v", err)
	}

	wrong := []aiprovider.ToolResult{{ID: "nope", Output: json.RawMessage(`1`)}}
	if err := s.SendToolResults(wrong); !errors.Is(err, hub.ErrToolResults) {
		t.Fatalf("wrong tool result id: %v", err)
	}

	right := []aiprovider.ToolResult{{ID: "c1", Output: json.RawMessage(`1`)}}
	if err := s.SendToolResults(right); err != nil {
		t.Fatalf("the rejected call must leave the session waiting for tools: %v", err)
	}
}

func TestChatSession_providerFailureEndsSessionAndRecordsEarlierSpend(t *testing.T) {
	boom := errors.New("connection reset")
	llm := &sequenceLLM{
		turns: [][]aiprovider.LLMEvent{
			toolTurn(weatherCall, tokens(10, 1)),
			streamOf("x", tokens(1, 1))[:1],
		},
		failTurn: 2,
		failErr:  boom,
	}
	h, l := newHub(t, vendor{llm: llm})
	s := openChat(t, h, hub.ChatOptions{})

	_ = s.Send("go")
	readTurn(t, s)

	_ = s.SendToolResults([]aiprovider.ToolResult{{ID: "c1", Output: json.RawMessage(`1`)}})

	var err error
	for err == nil {
		_, err = s.Recv(context.Background())
	}

	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the provider error", err)
	}

	if err := s.Send("more"); !errors.Is(err, hub.ErrClosed) {
		t.Fatalf("Send after a failure: %v", err)
	}

	if len(h.Sessions()) != 0 {
		t.Fatal("a failed session must leave the list")
	}

	recs := l.all()
	if len(recs) != 1 || recs[0].Outcome != hub.OutcomeError || recs[0].Tokens == nil || recs[0].Tokens.PromptTokens != 10 {
		t.Fatalf("records = %+v", recs)
	}
}

func TestChatSession_closeIsIdempotentAndRecordsOnce(t *testing.T) {
	h, l := newHub(t, vendor{llm: &sequenceLLM{}})
	s := openChat(t, h, hub.ChatOptions{})

	_ = s.Close()
	_ = s.Close()

	if _, err := s.Recv(context.Background()); !errors.Is(err, hub.ErrClosed) {
		t.Fatalf("Recv after Close: %v", err)
	}

	recs := l.all()
	if len(recs) != 1 || recs[0].Outcome != hub.OutcomeOK || recs[0].Tokens != nil {
		t.Fatalf("an empty session is one ok record without usage: %+v", recs)
	}
}
