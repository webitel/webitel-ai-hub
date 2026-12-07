package hub_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// ctxSeqLLM is sequenceLLM that remembers the span each Stream call ran under.
type ctxSeqLLM struct {
	*sequenceLLM

	mu   sync.Mutex
	seen []trace.SpanContext
}

func (c *ctxSeqLLM) Stream(ctx context.Context, req aiprovider.LLMRequest) (aiprovider.LLMStream, error) {
	c.mu.Lock()
	c.seen = append(c.seen, trace.SpanFromContext(ctx).SpanContext())
	c.mu.Unlock()

	return c.sequenceLLM.Stream(ctx, req)
}

// spansNamed returns every ended span with the name, in the order they ended.
func spansNamed(rec *tracetest.SpanRecorder, name string) []sdktrace.ReadOnlySpan {
	var out []sdktrace.ReadOnlySpan

	for _, s := range rec.Ended() {
		if s.Name() == name {
			out = append(out, s)
		}
	}

	return out
}

func TestTraceSession_theRootLivesAcrossTurnsAndEachTurnIsAChildTheProviderRunsUnder(t *testing.T) {
	llm := &ctxSeqLLM{sequenceLLM: &sequenceLLM{turns: [][]aiprovider.LLMEvent{
		toolTurn(weatherCall, tokens(10, 1)),
		streamOf("sunny", tokens(14, 3)),
	}}}
	h, l, rec := tracedHub(t, vendor{llm: llm})
	s := openChat(t, h, hub.ChatOptions{})

	if got := spansNamed(rec, "hub.chat"); len(got) != 0 {
		t.Fatal("the session's span must stay open while the session does")
	}

	if err := s.Send("weather?"); err != nil {
		t.Fatal(err)
	}

	readTurn(t, s)

	if err := s.SendToolResults([]aiprovider.ToolResult{{ID: "c1", Name: "weather"}}); err != nil {
		t.Fatal(err)
	}

	readTurn(t, s)

	_ = s.Close()

	root := spanNamed(t, rec, "hub.chat")
	if got := attrsOf(root); got["ai.session"] != "true" || got["ai.outcome"] != "ok" || got["ai.usage_record.id"] != l.all()[0].ID.String() {
		t.Fatalf("root attributes = %v", got)
	}

	turns := spansNamed(rec, "hub.turn")
	if len(turns) != 2 {
		t.Fatalf("turn spans = %d, want 2; have %v", len(turns), spanNames(rec))
	}

	for i, tn := range turns {
		if tn.Parent().SpanID() != root.SpanContext().SpanID() {
			t.Errorf("turn %d must be a child of the session span", i+1)
		}

		if got := attrsOf(tn)["ai.turn"]; got != string(rune('1'+i)) {
			t.Errorf("turn %d has ai.turn = %q", i+1, got)
		}
	}

	if got := attrsOf(turns[0])["ai.turn.outcome"]; got != "tool_calls" {
		t.Errorf("first turn ended with %q, want tool_calls", got)
	}

	// The standard attributes: the finish reason of the model, the tokens of the
	// turn, and the conversation (the session) the turn belongs to.
	for i, want := range []struct{ finish, in, out string }{{`["tool_calls"]`, "10", "1"}, {`["stop"]`, "14", "3"}} {
		got := attrsOf(turns[i])
		if got["gen_ai.response.finish_reasons"] != want.finish ||
			got["gen_ai.usage.input_tokens"] != want.in || got["gen_ai.usage.output_tokens"] != want.out {
			t.Errorf("turn %d attributes = %v", i+1, got)
		}
	}

	id := l.all()[0].ID.String()
	for _, s := range append([]sdktrace.ReadOnlySpan{root}, turns...) {
		if got := attrsOf(s)["gen_ai.conversation.id"]; got != id {
			t.Errorf("%s has conversation id %q, want the session id %q", s.Name(), got, id)
		}
	}

	if got := attrsOf(root)["gen_ai.usage.input_tokens"]; got != "" {
		t.Errorf("a session's tokens are on its turns, not summed on the root: %q", got)
	}

	if got := attrsOf(turns[1])["ai.turn.outcome"]; got != "done" {
		t.Errorf("second turn ended with %q, want done", got)
	}

	if len(llm.seen) != 2 || llm.seen[0].SpanID() != turns[0].SpanContext().SpanID() || llm.seen[1].SpanID() != turns[1].SpanContext().SpanID() {
		t.Fatalf("each provider stream must be opened under its turn span; saw %v", llm.seen)
	}

	if last := rec.Ended()[len(rec.Ended())-1]; last.Name() != "hub.chat" {
		t.Errorf("the session span ends last, ended last: %q", last.Name())
	}
}

func TestTraceSession_aToolRunsUnderTheSessionThroughTraceContext(t *testing.T) {
	h, _, rec := tracedHub(t, vendor{llm: &sequenceLLM{}})
	s := openChat(t, h, hub.ChatOptions{})

	// A client starts its tool span from the context the session hands out.
	tctx := s.TraceContext(context.Background())

	_, tool := tracerOf(rec).Start(tctx, "tool.weather")
	tool.End()

	_ = s.Close()

	root := spanNamed(t, rec, "hub.chat")
	if got := spanNamed(t, rec, "tool.weather").Parent().SpanID(); got != root.SpanContext().SpanID() {
		t.Fatal("a tool started from TraceContext must be a child of the session span")
	}
}

// tracerOf is a tracer on the recorder's provider, as a client of the hub has.
func tracerOf(rec *tracetest.SpanRecorder) trace.Tracer {
	return sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)).Tracer("client")
}

func TestTraceSession_aProviderFailureEndsTheTurnAndTheSessionWithTheClassOnly(t *testing.T) {
	llm := &sequenceLLM{
		// The stream gives some text and then fails, before the turn completes.
		turns:    [][]aiprovider.LLMEvent{{{Type: aiprovider.LLMEventTextDelta, Text: "hi"}}},
		failTurn: 1,
		failErr:  aiprovider.Failed(errors.New("upstream said BODY-MARKER")),
	}
	h, _, rec := tracedHub(t, vendor{llm: llm})
	s := openChat(t, h, hub.ChatOptions{})

	if err := s.Send("hi"); err != nil {
		t.Fatal(err)
	}

	for {
		if _, err := s.Recv(context.Background()); err != nil {
			break
		}
	}

	turn := spanNamed(t, rec, "hub.turn")
	if turn.Status().Code != codes.Error || turn.Status().Description != "failed" || attrsOf(turn)["ai.turn.outcome"] != "failed" {
		t.Fatalf("turn = %+v %v", turn.Status(), attrsOf(turn))
	}

	if got := attrsOf(turn)["gen_ai.response.finish_reasons"]; got != "" {
		t.Fatalf("a failed turn has no finish reason: %q", got)
	}

	root := spanNamed(t, rec, "hub.chat")
	if root.Status().Code != codes.Error || attrsOf(root)["ai.outcome"] != "error" {
		t.Fatalf("root = %+v %v", root.Status(), attrsOf(root))
	}

	assertNoMarkers(t, rec, "BODY-MARKER")
}

func TestTraceSession_closingAnOpenTurnEndsItAsAbandoned(t *testing.T) {
	h, _, rec := tracedHub(t, vendor{llm: &sequenceLLM{turns: [][]aiprovider.LLMEvent{streamOf("hi", tokens(1, 1))}}})
	s := openChat(t, h, hub.ChatOptions{})

	if err := s.Send("hi"); err != nil {
		t.Fatal(err)
	}

	_ = s.Close()

	turn := spanNamed(t, rec, "hub.turn")
	if attrsOf(turn)["ai.turn.outcome"] != "abandoned" || turn.Status().Code == codes.Error {
		t.Fatalf("a turn cut off by Close is abandoned, not failed: %+v %v", turn.Status(), attrsOf(turn))
	}
}

func TestTraceSession_aRefusedOpenEndsItsSpanAsRefused(t *testing.T) {
	h, l, rec := tracedHub(t, vendor{llm: &sequenceLLM{}}, hub.WithMaxSessions(1))
	openChat(t, h, hub.ChatOptions{})

	if _, err := h.OpenChat(context.Background(), "chat", hub.ChatOptions{}); !errors.Is(err, hub.ErrTooManySessions) {
		t.Fatalf("err = %v", err)
	}

	var refused sdktrace.ReadOnlySpan

	for _, s := range spansNamed(rec, "hub.chat") {
		refused = s
	}

	if refused == nil || attrsOf(refused)["ai.outcome"] != "refused" || refused.Status().Description != "too_many_sessions" {
		t.Fatalf("the refused open must end its span as refused with the class; have %v", spanNames(rec))
	}

	if len(l.all()) != 0 {
		t.Fatal("a refused open owes no record")
	}
}

func TestTraceSession_aVoiceSessionIsOneSpanWithItsStepsAsChildren(t *testing.T) {
	h, l, rec := tracedHub(t, vendor{realtime: &liveClient{sess: newFakeLive()}})
	s := openVoice(t, h)

	if len(spansNamed(rec, "hub.voice")) != 0 {
		t.Fatal("the session's span must stay open while the session does")
	}

	_ = s.Close()

	root := spanNamed(t, rec, "hub.voice")
	if got := attrsOf(root); got["ai.session"] != "true" || got["ai.outcome"] != "ok" || got["ai.usage_record.id"] != l.all()[0].ID.String() {
		t.Fatalf("root attributes = %v", got)
	}

	for _, name := range []string{"hub.profile", "hub.resolve", "hub.call"} {
		if spanNamed(t, rec, name).Parent().SpanID() != root.SpanContext().SpanID() {
			t.Errorf("%s must be a child of the voice span", name)
		}
	}
}

func TestTraceSession_aStreamKeepsItsSpanOpenUntilItIsDone(t *testing.T) {
	h, _, rec := tracedHub(t, vendor{llm: scriptedLLM{events: streamOf("hi", tokens(1, 1))}})

	open, err := h.ChatStream(context.Background(), "chat", aiprovider.LLMRequest{})
	if err != nil {
		t.Fatal(err)
	}

	if len(spansNamed(rec, "hub.chat")) != 0 {
		t.Fatal("the call's span must stay open while the stream is read")
	}

	for {
		ev, err := open.Stream.Recv(context.Background())
		if err != nil || ev.Type == aiprovider.LLMEventCompleted {
			break
		}
	}

	_ = open.Stream.Close()

	root := spanNamed(t, rec, "hub.chat")
	if got := attrsOf(root); got["ai.streamed"] != "true" || got["ai.outcome"] != "ok" || got["ai.session"] != "" {
		t.Fatalf("root attributes = %v", got)
	}
}
