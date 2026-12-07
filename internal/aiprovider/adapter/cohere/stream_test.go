package cohere

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// sseReply streams the events, each as `event:` and `data:` lines.
func sseReply(events ...string) func(http.ResponseWriter, string, map[string]any) {
	return func(w http.ResponseWriter, _ string, _ map[string]any) {
		w.Header().Set("Content-Type", "text/event-stream")

		for _, e := range events {
			var head struct {
				Type string `json:"type"`
			}

			_ = json.Unmarshal([]byte(e), &head)
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", head.Type, e)
		}
	}
}

const (
	evStart    = `{"type":"message-start","id":"s1","delta":{"message":{"role":"assistant","content":[],"tool_plan":"","tool_calls":[],"citations":[]}}}`
	evTextOpen = `{"type":"content-start","index":0,"delta":{"message":{"content":{"type":"text","text":""}}}}`
	evEnd      = `{"type":"message-end","id":"s1","delta":{"finish_reason":"COMPLETE","usage":{"billed_units":{"input_tokens":10,"output_tokens":4},"tokens":{"input_tokens":50,"output_tokens":6},"cached_tokens":3}}}`
)

func textDelta(s string) string {
	return fmt.Sprintf(`{"type":"content-delta","index":0,"delta":{"message":{"content":{"text":%q}}}}`, s)
}

// drain reads events until io.EOF or an error.
func drain(t *testing.T, s aiprovider.LLMStream) ([]aiprovider.LLMEvent, error) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var events []aiprovider.LLMEvent

	for {
		ev, err := s.Recv(ctx)
		if errors.Is(err, io.EOF) {
			return events, nil
		}

		if err != nil {
			return events, err
		}

		events = append(events, ev)
	}
}

func TestStream_TextDeltasThenCompleted(t *testing.T) {
	t.Parallel()

	v := newVendor(t, sseReply(evStart, evTextOpen, textDelta("Hel"), textDelta("lo"), `{"type":"content-end","index":0}`, evEnd))

	s, err := llmFor(t, v, aiprovider.Endpoint{}).Stream(context.Background(), aiprovider.LLMRequest{
		Instructions: "be brief", Messages: []aiprovider.Message{userText("hi")},
	})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = s.Close() }()

	events, err := drain(t, s)
	if err != nil {
		t.Fatal(err)
	}

	if len(events) != 3 {
		t.Fatalf("events = %+v, want two deltas and a completion", events)
	}

	if events[0].Type != aiprovider.LLMEventTextDelta || events[0].Text != "Hel" || events[1].Text != "lo" {
		t.Errorf("deltas = %+v %+v", events[0], events[1])
	}

	done := events[2]
	if done.Type != aiprovider.LLMEventCompleted || done.Response == nil || done.Usage == nil {
		t.Fatalf("completion = %+v", done)
	}

	if done.Response.Message.Text() != "Hello" || done.Response.FinishReason != aiprovider.FinishStop {
		t.Errorf("response = %+v", done.Response)
	}

	if done.Response.Meta.ResponseID != "s1" || done.Response.Meta.ResponseModel != "command-a-03-2025" {
		t.Errorf("meta = %+v", done.Response.Meta)
	}

	want := aiprovider.TokenUsage{BaseTokenUsage: aiprovider.BaseTokenUsage{PromptTokens: 10, ResponseTokens: 4, CachedReadTokens: 3}}
	if *done.Usage != want {
		t.Errorf("usage = %+v, want %+v", *done.Usage, want)
	}

	if v.body(0)["stream"] != true || v.paths[0] != "/v2/chat" {
		t.Errorf("stream flag %v path %q", v.body(0)["stream"], v.paths[0])
	}
}

// A streamed call must send what the unary call sends; only the flag differs.
func TestStream_SendsTheSameRequestAsGenerate(t *testing.T) {
	t.Parallel()

	req := aiprovider.LLMRequest{
		Instructions:   "be brief",
		Messages:       []aiprovider.Message{userText("hi")},
		Tools:          []aiprovider.Tool{{Name: "lookup", Description: "find", Parameters: json.RawMessage(`{"type":"object"}`)}},
		ResponseSchema: json.RawMessage(`{"type":"object"}`),
	}
	ep := aiprovider.Endpoint{ProviderOptions: json.RawMessage(
		`{"cohere":{"temperature":0.2,"p":0.9,"k":40,"max_tokens":100,"seed":7,"stop_sequences":["END"],"frequency_penalty":0.1,"presence_penalty":0.2,"safety_mode":"OFF"}}`,
	)}

	unary := newVendor(t, jsonReply(200, textReply))
	if _, _, err := llmFor(t, unary, ep).Generate(context.Background(), req); err != nil {
		t.Fatal(err)
	}

	streamed := newVendor(t, sseReply(evStart, evEnd))

	s, err := llmFor(t, streamed, ep).Stream(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = s.Close() }()

	if _, err := drain(t, s); err != nil {
		t.Fatal(err)
	}

	want := unary.body(0)
	got := streamed.body(0)

	if got["stream"] != true {
		t.Errorf("stream = %v", got["stream"])
	}

	delete(got, "stream")
	delete(want, "stream")

	if !reflect.DeepEqual(got, want) {
		t.Errorf("stream body = %v\nunary body  = %v", got, want)
	}
}

func TestStream_ToolCallIsAssembledFromFragments(t *testing.T) {
	t.Parallel()

	v := newVendor(t, sseReply(
		evStart,
		`{"type":"tool-plan-delta","delta":{"message":{"tool_plan":"I will "}}}`,
		`{"type":"tool-plan-delta","delta":{"message":{"tool_plan":"look it up."}}}`,
		`{"type":"tool-call-start","index":0,"delta":{"message":{"tool_calls":{"id":"call_1","type":"function","function":{"name":"lookup","arguments":""}}}}}`,
		`{"type":"tool-call-delta","index":0,"delta":{"message":{"tool_calls":{"function":{"arguments":"{\"q\":"}}}}}`,
		`{"type":"tool-call-delta","index":0,"delta":{"message":{"tool_calls":{"function":{"arguments":"\"x\"}"}}}}}`,
		`{"type":"tool-call-end","index":0}`,
		`{"type":"message-end","id":"s1","delta":{"finish_reason":"TOOL_CALL","usage":{"billed_units":{"input_tokens":20,"output_tokens":9}}}}`,
	))

	s, err := llmFor(t, v, aiprovider.Endpoint{}).Stream(context.Background(), aiprovider.LLMRequest{Messages: []aiprovider.Message{userText("find x")}})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = s.Close() }()

	events, err := drain(t, s)
	if err != nil {
		t.Fatal(err)
	}

	if len(events) != 2 || events[0].Type != aiprovider.LLMEventToolCall || events[1].Type != aiprovider.LLMEventCompleted {
		t.Fatalf("events = %+v, want a tool call and a completion", events)
	}

	if tc := events[0].ToolCall; tc.ID != "call_1" || tc.Name != "lookup" || string(tc.Args) != `{"q":"x"}` {
		t.Errorf("tool call = %+v", tc)
	}

	resp := events[1].Response
	if resp.FinishReason != aiprovider.FinishToolCalls || len(resp.Message.ToolCalls) != 1 || resp.Message.ToolCalls[0].ID != "call_1" {
		t.Errorf("response = %+v", resp)
	}

	if got := toolPlanOf(resp.Message.State); got != "I will look it up." {
		t.Errorf("tool plan = %q", got)
	}

	if events[1].Usage.PromptTokens != 20 || events[1].Usage.ResponseTokens != 9 {
		t.Errorf("usage = %+v", events[1].Usage)
	}
}

func TestStream_ThinkingIsNotEmitted(t *testing.T) {
	t.Parallel()

	v := newVendor(t, sseReply(
		evStart,
		`{"type":"content-start","index":0,"delta":{"message":{"content":{"type":"thinking","thinking":""}}}}`,
		`{"type":"content-delta","index":0,"delta":{"message":{"content":{"thinking":"hmm"}}}}`,
		`{"type":"content-end","index":0}`,
		`{"type":"content-start","index":1,"delta":{"message":{"content":{"type":"text","text":"Hi"}}}}`,
		`{"type":"content-end","index":1}`,
		evEnd,
	))

	s, err := llmFor(t, v, aiprovider.Endpoint{}).Stream(context.Background(), aiprovider.LLMRequest{Messages: []aiprovider.Message{userText("hi")}})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = s.Close() }()

	events, err := drain(t, s)
	if err != nil {
		t.Fatal(err)
	}

	if len(events) != 2 || events[0].Text != "Hi" || events[1].Response.Message.Text() != "Hi" {
		t.Errorf("events = %+v, want the visible text only", events)
	}
}

func TestStream_BrokenStreamsAreFailures(t *testing.T) {
	t.Parallel()

	tests := map[string][]string{
		"ends before message-end": {evStart, evTextOpen, textDelta("Hel")},
		"message-end with error":  {evStart, `{"type":"message-end","id":"s1","delta":{"finish_reason":"ERROR","error":"model crashed"}}`},
		"tool call without name":  {evStart, `{"type":"tool-call-start","index":0,"delta":{"message":{"tool_calls":{"id":"a","type":"function","function":{"arguments":""}}}}}`, `{"type":"tool-call-end","index":0}`, evEnd},
		"tool args not json": {
			evStart,
			`{"type":"tool-call-start","index":0,"delta":{"message":{"tool_calls":{"id":"a","type":"function","function":{"name":"f","arguments":"{oops"}}}}}`,
			`{"type":"tool-call-end","index":0}`, evEnd,
		},
	}

	for name, events := range tests {
		v := newVendor(t, sseReply(events...))

		s, err := llmFor(t, v, aiprovider.Endpoint{}).Stream(context.Background(), aiprovider.LLMRequest{Messages: []aiprovider.Message{userText("hi")}})
		if err != nil {
			t.Fatal(err)
		}

		_, err = drain(t, s)
		if !errors.Is(err, aiprovider.ErrFailed) {
			t.Errorf("%s: err = %v, want ErrFailed", name, err)
		}

		_ = s.Close()
	}
}

func TestStream_TimeoutFinishIsATimeout(t *testing.T) {
	t.Parallel()

	v := newVendor(t, sseReply(evStart, `{"type":"message-end","id":"s1","delta":{"finish_reason":"TIMEOUT"}}`))

	s, err := llmFor(t, v, aiprovider.Endpoint{}).Stream(context.Background(), aiprovider.LLMRequest{Messages: []aiprovider.Message{userText("hi")}})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = s.Close() }()

	if _, err := drain(t, s); !errors.Is(err, aiprovider.ErrTimeout) {
		t.Errorf("err = %v, want ErrTimeout", err)
	}
}

func TestStream_OpenFailureKeepsItsClassAndDoesNotWait(t *testing.T) {
	t.Parallel()

	v := newVendor(t, func(w http.ResponseWriter, _ string, _ map[string]any) {
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"message":"limit"}`))
	})

	start := time.Now()
	s, err := llmFor(t, v, aiprovider.Endpoint{}).Stream(context.Background(), aiprovider.LLMRequest{Messages: []aiprovider.Message{userText("hi")}})

	if !errors.Is(err, aiprovider.ErrQuotaExceeded) || s != nil {
		t.Fatalf("err = %v, stream = %v, want ErrQuotaExceeded and no stream", err, s)
	}

	if d, ok := aiprovider.RetryAfter(err); !ok || d != 5*time.Second {
		t.Errorf("RetryAfter = %v, %v", d, ok)
	}

	if time.Since(start) > time.Second {
		t.Errorf("open took %v, want an immediate failure", time.Since(start))
	}
}

func TestStream_RejectsBadRequestBeforeTheNetwork(t *testing.T) {
	t.Parallel()

	v := newVendor(t, sseReply(evStart, evEnd))

	if _, err := llmFor(t, v, aiprovider.Endpoint{}).Stream(context.Background(), aiprovider.LLMRequest{}); !errors.Is(err, aiprovider.ErrInvalidRequest) {
		t.Errorf("err = %v, want ErrInvalidRequest", err)
	}

	if v.calls() != 0 {
		t.Errorf("vendor calls = %d, want 0", v.calls())
	}
}

func TestStream_CancelledContextStopsRecv(t *testing.T) {
	t.Parallel()

	v := newVendor(t, sseReply(evStart, evTextOpen, textDelta("Hel")))

	s, err := llmFor(t, v, aiprovider.Endpoint{}).Stream(context.Background(), aiprovider.LLMRequest{Messages: []aiprovider.Message{userText("hi")}})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := s.Recv(ctx); err == nil || errors.Is(err, io.EOF) {
		t.Errorf("err = %v, want a cancellation error", err)
	}

	if err := s.Close(); err != nil {
		t.Errorf("Close = %v", err)
	}

	if err := s.Close(); err != nil {
		t.Errorf("second Close = %v", err)
	}
}
