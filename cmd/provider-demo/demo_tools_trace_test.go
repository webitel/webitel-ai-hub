package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// weatherAPI is a stand-in Open-Meteo: one place, one reading.
func weatherAPI(t *testing.T) toolEnv {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("/geocode", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"name":"Lviv","country":"Ukraine","timezone":"Europe/Kyiv","latitude":49.84,"longitude":24.03}]}`))
	})
	mux.HandleFunc("/forecast", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"current":{"time":"2026-01-01T10:00","temperature_2m":3.5,"wind_speed_10m":7,"weather_code":3}}`))
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	return toolEnv{GeocodeURL: srv.URL + "/geocode", ForecastURL: srv.URL + "/forecast"}
}

func recordedTools(t *testing.T, env toolEnv) (toolHost, trace.TracerProvider, *tracetest.SpanRecorder) {
	t.Helper()

	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	env.HTTP = tracedClient(tp, http.DefaultTransport)

	return newToolHost(tp, env), tp, rec
}

func spanByName(t *testing.T, rec *tracetest.SpanRecorder, name string) sdktrace.ReadOnlySpan {
	t.Helper()

	for _, s := range rec.Ended() {
		if s.Name() == name {
			return s
		}
	}

	t.Fatalf("no span named %q among %d", name, len(rec.Ended()))

	return nil
}

func TestToolHost_toolSpanHangsUnderTheCallersSpanAndHTTPUnderTheTool(t *testing.T) {
	t.Parallel()

	host, tp, rec := recordedTools(t, weatherAPI(t))

	ctx, parent := tp.Tracer("test").Start(context.Background(), "session")
	res := host.run(ctx, aiprovider.ToolCall{ID: "c1", Name: "get_weather", Args: json.RawMessage(`{"city":"Lviv"}`)}, nil)
	parent.End()

	if !strings.Contains(string(res.Output), `"city":"Lviv"`) {
		t.Fatalf("output = %s", res.Output)
	}

	tool := spanByName(t, rec, "execute_tool get_weather")
	if tool.Parent().SpanID() != parent.SpanContext().SpanID() {
		t.Fatal("tool span is not a child of the caller's span")
	}

	var calls int

	for _, s := range rec.Ended() {
		if s.Name() == "execute_tool get_weather" || s.Name() == "session" {
			continue
		}

		calls++

		if s.Parent().SpanID() != tool.SpanContext().SpanID() {
			t.Fatalf("http span %q is not a child of the tool span", s.Name())
		}
	}

	if calls < 2 {
		t.Fatalf("http spans = %d, want geocode and forecast", calls)
	}
}

func TestToolHost_spanSaysWhichToolRanButNeverCarriesItsArgumentsOrOutput(t *testing.T) {
	t.Parallel()

	host, _, rec := recordedTools(t, weatherAPI(t))
	host.run(context.Background(), aiprovider.ToolCall{ID: "c1", Name: "get_weather", Args: json.RawMessage(`{"city":"Secret-Town-77"}`)}, nil)

	tool := spanByName(t, rec, "execute_tool get_weather")

	got := attrsOf2(tool)
	want := map[string]string{"gen_ai.operation.name": "execute_tool", "gen_ai.tool.name": "get_weather", "gen_ai.tool.call.id": "c1"}

	if len(got) != len(want) {
		t.Fatalf("tool span attributes = %v, want exactly %v", got, want)
	}

	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

func TestToolHost_aCallIDThatIsNotAnIDIsNotPutOnTheSpan(t *testing.T) {
	t.Parallel()

	// The ID of a call can come from a client, so it can hold anything.
	for _, id := range []string{"has space", "new\nline", strings.Repeat("a", 65), "", "ключ"} {
		host, _, rec := recordedTools(t, toolEnv{})
		host.run(context.Background(), aiprovider.ToolCall{ID: id, Name: "nope"}, nil)

		if got, ok := attrsOf2(spanByName(t, rec, "execute_tool unknown"))["gen_ai.tool.call.id"]; ok {
			t.Errorf("call id %q was put on the span as %q", id, got)
		}
	}
}

func TestToolHost_theConversationOfTheCallerIsOnTheToolSpan(t *testing.T) {
	t.Parallel()

	host, _, rec := recordedTools(t, toolEnv{})
	id := uuid.New()

	host.run(withConversation(context.Background(), id), aiprovider.ToolCall{ID: "c1", Name: "nope"}, nil)

	if got := attrsOf2(spanByName(t, rec, "execute_tool unknown"))["gen_ai.conversation.id"]; got != id.String() {
		t.Fatalf("conversation id = %q, want %q", got, id)
	}

	host2, _, rec2 := recordedTools(t, toolEnv{})
	host2.run(context.Background(), aiprovider.ToolCall{ID: "c1", Name: "nope"}, nil)

	if _, ok := attrsOf2(spanByName(t, rec2, "execute_tool unknown"))["gen_ai.conversation.id"]; ok {
		t.Fatal("a tool run outside a conversation has none")
	}
}

func TestToolHost_failedToolMarksTheSpanWithoutTheErrorText(t *testing.T) {
	t.Parallel()

	host, _, rec := recordedTools(t, toolEnv{})
	res := host.run(context.Background(), aiprovider.ToolCall{ID: "c1", Name: "get_weather", Args: json.RawMessage(`{"city":"  "}`)}, nil)

	if !strings.Contains(string(res.Output), "city is required") {
		t.Fatalf("the model must still get the error: %s", res.Output)
	}

	st := spanByName(t, rec, "execute_tool get_weather").Status()
	if st.Code != codes.Error || st.Description != "error" {
		t.Fatalf("status = %+v, want Error/\"error\" and no error text", st)
	}
}

func TestToolHost_aNameTheModelMadeUpNeverBecomesASpanName(t *testing.T) {
	t.Parallel()

	host, _, rec := recordedTools(t, toolEnv{})
	res := host.run(context.Background(), aiprovider.ToolCall{ID: "c1", Name: "drop_table_users", Args: json.RawMessage(`{}`)}, nil)

	if !strings.Contains(string(res.Output), "unknown tool") {
		t.Fatalf("output = %s", res.Output)
	}

	span := spanByName(t, rec, "execute_tool unknown")
	if span.Status().Code != codes.Error {
		t.Fatalf("status = %+v", span.Status())
	}

	for _, s := range rec.Ended() {
		if strings.Contains(s.Name(), "drop_table") {
			t.Fatalf("span name %q carries the model's text", s.Name())
		}
	}
}
