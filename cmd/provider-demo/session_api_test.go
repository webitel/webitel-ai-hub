package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/static"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

// turnLLM answers each stream with the next scripted turn.
type turnLLM struct {
	mu    sync.Mutex
	turns [][]aiprovider.LLMEvent
	n     int
}

func (*turnLLM) Generate(context.Context, aiprovider.LLMRequest) (aiprovider.LLMResponse, aiprovider.TokenUsage, error) {
	return aiprovider.LLMResponse{}, aiprovider.TokenUsage{}, io.ErrUnexpectedEOF
}

func (s *turnLLM) Stream(context.Context, aiprovider.LLMRequest) (aiprovider.LLMStream, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.n >= len(s.turns) {
		return nil, io.ErrUnexpectedEOF
	}

	s.n++

	return &turnStream{events: s.turns[s.n-1]}, nil
}

type turnStream struct{ events []aiprovider.LLMEvent }

func (s *turnStream) Recv(context.Context) (aiprovider.LLMEvent, error) {
	if len(s.events) == 0 {
		return aiprovider.LLMEvent{}, io.EOF
	}

	ev := s.events[0]
	s.events = s.events[1:]

	return ev, nil
}

func (*turnStream) Close() error { return nil }

type turnAdapter struct{ llm *turnLLM }

func (a turnAdapter) Register(r *registry.Registrar) {
	registry.Register[aiprovider.LLMClient](r,
		aiprovider.Descriptor{Provider: "gemini", Tier: aiprovider.TierConsumer},
		func(aiprovider.Endpoint, aiprovider.Credential) (aiprovider.LLMClient, error) { return a.llm, nil })
}

func tok(prompt, out int64) aiprovider.TokenUsage {
	return aiprovider.TokenUsage{BaseTokenUsage: aiprovider.BaseTokenUsage{PromptTokens: prompt, ResponseTokens: out}}
}

func textTurn(text string, u aiprovider.TokenUsage) []aiprovider.LLMEvent {
	resp := aiprovider.LLMResponse{Message: aiprovider.Message{
		Role:  aiprovider.RoleAssistant,
		Parts: []aiprovider.Part{{Type: aiprovider.PartText, Text: text}},
	}}

	return []aiprovider.LLMEvent{
		{Type: aiprovider.LLMEventTextDelta, Text: text},
		{Type: aiprovider.LLMEventCompleted, Response: &resp, Usage: &u},
	}
}

func callTurn(call aiprovider.ToolCall, u aiprovider.TokenUsage) []aiprovider.LLMEvent {
	resp := aiprovider.LLMResponse{Message: aiprovider.Message{
		Role:      aiprovider.RoleAssistant,
		ToolCalls: []aiprovider.ToolCall{call},
	}}

	return []aiprovider.LLMEvent{
		{Type: aiprovider.LLMEventToolCall, ToolCall: &call},
		{Type: aiprovider.LLMEventCompleted, Response: &resp, Usage: &u},
	}
}

// sessionServer is a demo server over a scripted "gemini" provider.
func sessionServer(t *testing.T, turns [][]aiprovider.LLMEvent, opts ...hub.Option) (*demoServer, *static.MemLedger) {
	t.Helper()

	reg, err := registry.New(turnAdapter{&turnLLM{turns: turns}})
	if err != nil {
		t.Fatal(err)
	}

	led := static.NewMemLedger(10)
	profiles := static.NewProfiles(map[string]hub.Target{"gemini.chat": {
		Descriptor: aiprovider.Descriptor{Provider: "gemini", Tier: aiprovider.TierConsumer},
		Endpoint:   aiprovider.Endpoint{EffectiveModel: "m"},
	}})

	d := &demoHub{hub: hub.New(reg, profiles, led, opts...), ledger: led, reg: reg, providers: []string{"gemini"}}

	return newDemoServerFor(d, map[string]string{"gemini": "key"}), led
}

func post(t *testing.T, s *demoServer, path string, body any, into any) int {
	t.Helper()

	raw, _ := json.Marshal(body)

	// net/http cancels a request's context once its handler returns; do the same.
	ctx, done := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw)).WithContext(ctx)
	req.Host = "127.0.0.1:8099"

	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	done()

	if into != nil && rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil {
			t.Fatalf("%s: %v: %s", path, err, rec.Body.String())
		}
	}

	return rec.Code
}

func openSession(t *testing.T, s *demoServer) string {
	t.Helper()

	var o openedView
	if code := post(t, s, "/api/gemini/session", map[string]any{}, &o); code != http.StatusOK || o.ID == "" {
		t.Fatalf("open: status %d, %+v", code, o)
	}

	return o.ID
}

func sessionStates(t *testing.T, s *demoServer) map[string]string {
	t.Helper()

	var out struct {
		Sessions []sessionView `json:"sessions"`
	}

	getHubAPI(t, s, "/api/hub/sessions", &out)

	m := map[string]string{}
	for _, v := range out.Sessions {
		m[v.ID] = v.State
	}

	return m
}

func TestSessionAPI_openedSessionOutlivesTheRequestThatOpenedIt(t *testing.T) {
	s, _ := sessionServer(t, nil)
	id := openSession(t, s)

	if st := sessionStates(t, s)[id]; st != "idle" {
		t.Fatalf("a session must stay open after its open request returned; states = %v", sessionStates(t, s))
	}
}

func TestSessionAPI_sendReturnsTheTurnAndAToolRoundTripEndsTheSameWay(t *testing.T) {
	call := aiprovider.ToolCall{ID: "c1", Name: "nope", Args: json.RawMessage(`{}`)}
	s, _ := sessionServer(t, [][]aiprovider.LLMEvent{
		callTurn(call, tok(10, 1)),
		textTurn("done", tok(14, 3)),
	})
	id := openSession(t, s)

	var turn turnView
	if code := post(t, s, "/api/session/"+id+"/send", map[string]any{"text": "hi"}, &turn); code != http.StatusOK {
		t.Fatalf("send: %d", code)
	}

	if turn.End != "tool_calls" || len(turn.ToolCalls) != 1 || turn.ToolCalls[0].Name != "nope" ||
		turn.Usage != "prompt=10 response=1" {
		t.Fatalf("first turn = %+v", turn)
	}

	if st := sessionStates(t, s)[id]; st != "waiting_tools" {
		t.Fatalf("state after a tool call = %q", st)
	}

	var run struct {
		Results []toolResultBody `json:"results"`
	}

	if code := post(t, s, "/api/demo/tools", map[string]any{"calls": turn.ToolCalls}, &run); code != http.StatusOK ||
		len(run.Results) != 1 || run.Results[0].ID != "c1" || len(run.Results[0].Output) == 0 {
		t.Fatalf("tools: %d %+v", code, run)
	}

	var next turnView
	if code := post(t, s, "/api/session/"+id+"/tool-results", map[string]any{"results": run.Results}, &next); code != http.StatusOK {
		t.Fatalf("tool-results: %d", code)
	}

	if next.End != "done" || next.Text != "done" || next.Usage != "prompt=14 response=3" {
		t.Fatalf("second turn = %+v", next)
	}

	if st := sessionStates(t, s)[id]; st != "idle" {
		t.Fatalf("state after the turn = %q", st)
	}
}

func TestSessionAPI_closeEndsTheSessionAndWritesOneSummedRecord(t *testing.T) {
	s, led := sessionServer(t, [][]aiprovider.LLMEvent{textTurn("a", tok(5, 2)), textTurn("b", tok(7, 3))})
	id := openSession(t, s)

	for range 2 {
		if code := post(t, s, "/api/session/"+id+"/send", map[string]any{"text": "x"}, nil); code != http.StatusOK {
			t.Fatalf("send: %d", code)
		}
	}

	if got := len(led.List()); got != 0 {
		t.Fatalf("a session writes its record when it ends, not per turn; records = %d", got)
	}

	if code := post(t, s, "/api/session/"+id+"/close", nil, nil); code != http.StatusOK {
		t.Fatalf("close: %d", code)
	}

	recs := led.List()
	if len(recs) != 1 || recs[0].Tokens == nil || recs[0].Tokens.PromptTokens != 12 || recs[0].Tokens.ResponseTokens != 5 {
		t.Fatalf("records = %+v", recs)
	}

	if _, open := sessionStates(t, s)[id]; open {
		t.Fatal("a closed session must leave the list")
	}
}

func TestSessionAPI_refusesWhatTheSessionStateCannotTake(t *testing.T) {
	s, _ := sessionServer(t, nil)
	id := openSession(t, s)

	if code := post(t, s, "/api/session/"+id+"/tool-results", map[string]any{"results": []any{}}, nil); code != http.StatusConflict {
		t.Fatalf("tool results to an idle session: %d, want 409", code)
	}

	if code := post(t, s, "/api/session/not-a-uuid/send", map[string]any{"text": "x"}, nil); code != http.StatusBadRequest {
		t.Fatalf("malformed id: %d, want 400", code)
	}

	if code := post(t, s, "/api/session/"+strings.Repeat("0", 8)+"-0000-0000-0000-000000000000/send", map[string]any{"text": "x"}, nil); code != http.StatusNotFound {
		t.Fatalf("unknown id: %d, want 404", code)
	}

	post(t, s, "/api/session/"+id+"/close", nil, nil)

	if code := post(t, s, "/api/session/"+id+"/send", map[string]any{"text": "x"}, nil); code != http.StatusNotFound {
		t.Fatalf("send to a closed session: %d, want 404", code)
	}
}

func TestSessionAPI_openAboveTheCapIsRefusedWithoutARecord(t *testing.T) {
	s, led := sessionServer(t, nil, hub.WithMaxSessions(1))
	openSession(t, s)

	if code := post(t, s, "/api/gemini/session", map[string]any{}, nil); code != http.StatusTooManyRequests {
		t.Fatalf("open above the cap: %d, want 429", code)
	}

	if got := len(led.List()); got != 0 {
		t.Fatalf("a refused open must not write a record; records = %d", got)
	}
}

func TestSessionAPI_refusesANonLocalCaller(t *testing.T) {
	s, _ := sessionServer(t, nil)

	for _, path := range []string{"/api/gemini/session", "/api/demo/tools"} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
		req.Host = "evil.example"

		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Errorf("%s from a foreign host: %d, want 403", path, rec.Code)
		}
	}
}
