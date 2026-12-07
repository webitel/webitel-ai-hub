package hub_test

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// traceOf is the ID of the trace of the span the call started.
func traceOf(t *testing.T, rec *tracetest.SpanRecorder, root string) string {
	t.Helper()

	return spanNamed(t, rec, root).SpanContext().TraceID().String()
}

func TestTraceID_aCallNamesItsTrace(t *testing.T) {
	h, _, rec := tracedHub(t, vendor{llm: scriptedLLM{resp: answer("hi"), usage: tokens(7, 3)}})

	res, err := h.Chat(context.Background(), "chat", aiprovider.LLMRequest{})
	if err != nil {
		t.Fatal(err)
	}

	if want := traceOf(t, rec, "hub.chat"); res.TraceID == "" || res.TraceID != want {
		t.Fatalf("TraceID = %q, want %q", res.TraceID, want)
	}
}

func TestTraceID_aFailedCallNamesItsTraceToo(t *testing.T) {
	h, _, rec := tracedHub(t, vendor{embed: scriptedEmbed{}})

	res, err := h.Embed(context.Background(), "nope", aiprovider.EmbedRequest{})
	if err == nil {
		t.Fatal("want an error for an unknown profile")
	}

	if want := traceOf(t, rec, "hub.embed"); res.TraceID == "" || res.TraceID != want {
		t.Fatalf("TraceID = %q, want %q", res.TraceID, want)
	}
}

func TestTraceID_streamAndSessionNameTheirTrace(t *testing.T) {
	h, _, rec := tracedHub(t, vendor{llm: scriptedLLM{events: streamOf("hi", tokens(5, 2))}})

	open, err := h.ChatStream(context.Background(), "chat", aiprovider.LLMRequest{})
	if err != nil {
		t.Fatal(err)
	}

	_ = drain(t, open.Stream)
	_ = open.Stream.Close()

	want := traceOf(t, rec, "hub.chat")
	if open.TraceID != want || open.Stream.TraceID() != want {
		t.Fatalf("stream trace ids = %q, %q; want %q", open.TraceID, open.Stream.TraceID(), want)
	}
}

func TestTraceID_aSessionNamesItsTrace(t *testing.T) {
	h, _, rec := tracedHub(t, vendor{llm: &sequenceLLM{turns: [][]aiprovider.LLMEvent{streamOf("hi", tokens(1, 1))}}})
	s := openChat(t, h, hub.ChatOptions{})

	_ = s.Close()

	if want := traceOf(t, rec, "hub.chat"); s.TraceID() == "" || s.TraceID() != want {
		t.Fatalf("TraceID = %q, want %q", s.TraceID(), want)
	}
}

func TestTraceID_isEmptyWhenNothingIsTraced(t *testing.T) {
	h, _ := newHub(t, vendor{llm: scriptedLLM{resp: answer("hi"), usage: tokens(7, 3)}})

	res, err := h.Chat(context.Background(), "chat", aiprovider.LLMRequest{})
	if err != nil || res.TraceID != "" {
		t.Fatalf("TraceID = %q, err = %v; want none without a tracer", res.TraceID, err)
	}
}

// A one-shot call is not a conversation: its root carries the usage record id
// and no conversation id.
func TestTrace_aOneShotCallHasNoConversationID(t *testing.T) {
	h, _, rec := tracedHub(t, vendor{llm: scriptedLLM{resp: answer("hi"), usage: tokens(1, 1)}})

	if _, err := h.Chat(context.Background(), "chat", aiprovider.LLMRequest{}); err != nil {
		t.Fatal(err)
	}

	attrs := attrsOf(spanNamed(t, rec, "hub.chat"))
	if _, ok := attrs["gen_ai.conversation.id"]; ok {
		t.Errorf("one-shot call carries conversation id %v", attrs["gen_ai.conversation.id"])
	}

	if attrs["ai.usage_record.id"] == "" {
		t.Error("one-shot call lost its usage record id")
	}
}
