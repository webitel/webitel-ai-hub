package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

func recorder() (*sdktrace.TracerProvider, *tracetest.SpanRecorder) {
	rec := tracetest.NewSpanRecorder()

	return sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)), rec
}

// sessionSpan is the one span the hub marked as a session's.
func sessionSpan(t *testing.T, rec *tracetest.SpanRecorder) sdktrace.ReadOnlySpan {
	t.Helper()

	var found sdktrace.ReadOnlySpan

	for _, s := range rec.Ended() {
		for _, kv := range s.Attributes() {
			if string(kv.Key) == "ai.session" && kv.Value.AsBool() {
				if found != nil {
					t.Fatal("more than one session span")
				}

				found = s
			}
		}
	}

	if found == nil {
		t.Fatal("no session span")
	}

	return found
}

func attrsOf2(s sdktrace.ReadOnlySpan) map[string]string {
	m := make(map[string]string)
	for _, kv := range s.Attributes() {
		m[string(kv.Key)] = kv.Value.Emit()
	}

	return m
}

func weatherCall() aiprovider.ToolCall {
	return aiprovider.ToolCall{ID: "c1", Name: "get_weather", Args: json.RawMessage(`{"city":"Lviv"}`)}
}

func TestRunChat_toolRunsLandUnderTheSessionAndTheirHTTPUnderTheTool(t *testing.T) {
	t.Parallel()

	tp, rec := recorder()
	env := weatherAPI(t)
	env.HTTP = tracedClient(tp, http.DefaultTransport)

	reg, err := registry.New(turnAdapter{&turnLLM{turns: [][]aiprovider.LLMEvent{
		callTurn(weatherCall(), tok(10, 1)),
		textTurn("sunny", tok(14, 3)),
	}}})
	if err != nil {
		t.Fatal(err)
	}

	d := newDemoHubOver(reg, []string{"gemini"}, tp)
	d.tools = newToolHost(tp, env)

	res, err := d.runChat(context.Background(), "gemini", chatInput{Config: callConfig{Key: "k"}, Tools: true, Prompt: "weather?"})
	if err != nil || res.Text != "sunny" {
		t.Fatalf("runChat = %+v, %v", res, err)
	}

	sess := sessionSpan(t, rec)
	tool := spanByName(t, rec, "execute_tool get_weather")

	if tool.Parent().SpanID() != sess.SpanContext().SpanID() {
		t.Fatal("tool span is not under the session span")
	}

	if got, want := attrsOf2(tool)["gen_ai.conversation.id"], d.ledger.List()[0].ID.String(); got != want {
		t.Fatalf("tool conversation id = %q, want the session's %q", got, want)
	}

	var calls int

	for _, s := range rec.Ended() {
		if s.Parent().SpanID() == tool.SpanContext().SpanID() {
			calls++
		}
	}

	if calls < 2 {
		t.Fatalf("http spans under the tool = %d, want geocode and forecast", calls)
	}
}

func TestDemoToolsEndpoint_aSessionIDPutsTheToolUnderThatSession(t *testing.T) {
	t.Parallel()

	tp, rec := recorder()

	s, _ := sessionServer(t, [][]aiprovider.LLMEvent{callTurn(aiprovider.ToolCall{ID: "c1", Name: "nope"}, tok(10, 1))},
		hub.WithTracerProvider(tp))
	s.d.tools = newToolHost(tp, toolEnv{})

	id := openSession(t, s)

	var turn turnView
	if code := post(t, s, "/api/session/"+id+"/send", map[string]any{"text": "hi"}, &turn); code != http.StatusOK {
		t.Fatalf("send: %d", code)
	}

	var run map[string]any
	if code := post(t, s, "/api/demo/tools", map[string]any{"session": id, "calls": turn.ToolCalls}, &run); code != http.StatusOK {
		t.Fatalf("tools: %d", code)
	}

	// The session is still open, so its span is not ended yet: look at the tool's
	// parent among the started spans.
	tool := spanByName(t, rec, "execute_tool unknown")

	var parent sdktrace.ReadWriteSpan

	for _, sp := range rec.Started() {
		for _, kv := range sp.Attributes() {
			if string(kv.Key) == "ai.session" && kv.Value.AsBool() {
				parent = sp
			}
		}
	}

	if parent == nil || tool.Parent().SpanID() != parent.SpanContext().SpanID() {
		t.Fatal("tool span is not under the named session")
	}

	if got := attrsOf2(tool)["gen_ai.conversation.id"]; got != id {
		t.Fatalf("tool conversation id = %q, want %q", got, id)
	}
}

func TestDemoToolsEndpoint_withoutASessionTheToolStartsItsOwnTrace(t *testing.T) {
	t.Parallel()

	tp, rec := recorder()

	s, _ := sessionServer(t, nil)
	s.d.tools = newToolHost(tp, toolEnv{})

	call := aiprovider.ToolCall{ID: "c1", Name: "nope"}

	var run map[string]any
	if code := post(t, s, "/api/demo/tools", map[string]any{"calls": []aiprovider.ToolCall{call}}, &run); code != http.StatusOK {
		t.Fatalf("tools: %d", code)
	}

	if tool := spanByName(t, rec, "execute_tool unknown"); tool.Parent().IsValid() {
		t.Fatal("a tool run outside a session must not have a parent")
	}
}

func TestSharedTransport_providerRequestsAreChildrenOfTheCallerSpan(t *testing.T) {
	t.Parallel()

	tp, rec := recorder()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	t.Cleanup(srv.Close)

	ctx, parent := tp.Tracer("test").Start(context.Background(), "hub.call")

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)

	resp, err := (&http.Client{Transport: sharedTransport(tp)}).Do(req)
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()
	parent.End()

	var child sdktrace.ReadOnlySpan

	for _, s := range rec.Ended() {
		if s.Name() != "hub.call" {
			child = s
		}
	}

	if child == nil || child.Parent().SpanID() != parent.SpanContext().SpanID() {
		t.Fatal("the request span is not a child of the caller's span")
	}
}
