package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

// The markers stand for what must never reach a trace backend: the credential,
// what the user typed, and what the model passed to a tool.
const (
	markKey    = "KEY-MARKER-7f3a91"
	markPrompt = "PROMPT-MARKER-c20d44"
	markCity   = "CITY-MARKER-91be07"
)

// runTraced runs one tool chat through a demo hub whose spans go through the
// scrubbing exporter, with the weather tool pointed at env, and returns what the
// backend received.
func runTraced(t *testing.T, env toolEnv) tracetest.SpanStubs {
	t.Helper()

	mem := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(scrubbingExporter(mem)))
	env.HTTP = tracedClient(tp, http.DefaultTransport)

	call := aiprovider.ToolCall{ID: "c1", Name: "get_weather", Args: json.RawMessage(`{"city":"` + markCity + `"}`)}

	reg, err := registry.New(turnAdapter{&turnLLM{turns: [][]aiprovider.LLMEvent{
		callTurn(call, tok(10, 1)),
		textTurn("done", tok(14, 3)),
	}}})
	if err != nil {
		t.Fatal(err)
	}

	d := newDemoHubOver(reg, []string{"gemini"}, tp)
	d.tools = newToolHost(tp, env)

	// The chat may fail (a dead weather API fails the tool, not the chat); what
	// matters here is what was exported.
	_, _ = d.runChat(context.Background(), "gemini", chatInput{
		Config: callConfig{Key: markKey}, Tools: true, Prompt: markPrompt,
	})

	return mem.GetSpans()
}

// assertNoMarkers fails on any marker anywhere in what was exported: names,
// attribute keys and values, status text, events and links.
func assertNoMarkers(t *testing.T, spans tracetest.SpanStubs) {
	t.Helper()

	if len(spans) == 0 {
		t.Fatal("nothing was exported, so the guard checked nothing")
	}

	leaks := func(where, text string) {
		for _, m := range []string{markKey, markPrompt, markCity} {
			if strings.Contains(text, m) {
				t.Errorf("%s carries %s", where, m)
			}
		}
	}

	for _, s := range spans {
		leaks("span name "+s.Name, s.Name)
		leaks(s.Name+" status", s.Status.Description)

		for _, kv := range s.Attributes {
			leaks(s.Name+" attribute "+string(kv.Key), string(kv.Key)+"="+kv.Value.Emit())
		}

		for _, ev := range s.Events {
			leaks(s.Name+" event "+ev.Name, ev.Name)

			for _, kv := range ev.Attributes {
				leaks(s.Name+" event attribute "+string(kv.Key), kv.Value.Emit())
			}
		}

		if len(s.Links) != 0 {
			t.Errorf("%s exports links", s.Name)
		}
	}
}

func hasSpan(spans tracetest.SpanStubs, name string) bool {
	for _, s := range spans {
		if s.Name == name {
			return true
		}
	}

	return false
}

func TestSecretsStayOutOfSpans_whenTheToolSucceeds(t *testing.T) {
	t.Parallel()

	spans := runTraced(t, weatherAPI(t))

	assertNoMarkers(t, spans)

	// The guard must have looked at the interesting spans, not at an empty trace.
	for _, want := range []string{"execute_tool get_weather", "hub.chat", "hub.turn"} {
		if !hasSpan(spans, want) {
			t.Fatalf("no %q among the exported spans", want)
		}
	}
}

func TestSecretsStayOutOfSpans_whenTheHTTPCallFailsWithTheURLInItsError(t *testing.T) {
	t.Parallel()

	// A refused connection: the error text of net/http carries the whole URL,
	// the query with the city included.
	spans := runTraced(t, toolEnv{GeocodeURL: "http://127.0.0.1:1/geocode", ForecastURL: "http://127.0.0.1:1/forecast"})

	assertNoMarkers(t, spans)

	if !hasSpan(spans, "execute_tool get_weather") {
		t.Fatal("no tool span exported")
	}
}
