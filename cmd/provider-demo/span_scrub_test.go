package main

import (
	"context"
	"errors"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// scrubbed runs fn with a tracer whose spans pass through the scrubbing exporter
// and returns what the backend would have received.
func scrubbed(fn func(ctx context.Context, tp *sdktrace.TracerProvider)) tracetest.SpanStubs {
	mem := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(scrubbingExporter(mem)))

	fn(context.Background(), tp)

	return mem.GetSpans()
}

func attrsOf(s tracetest.SpanStub) map[string]string {
	m := make(map[string]string)
	for _, kv := range s.Attributes {
		m[string(kv.Key)] = kv.Value.Emit()
	}

	return m
}

func TestScrub_keepsOurAttributesAndTheSafeHTTPOnesAndNothingElse(t *testing.T) {
	t.Parallel()

	spans := scrubbed(func(ctx context.Context, tp *sdktrace.TracerProvider) {
		_, sp := tp.Tracer("t").Start(ctx, "GET")
		sp.SetAttributes(
			attribute.String("ai.outcome", "ok"),
			attribute.String("http.request.method", "GET"),
			attribute.Int("http.response.status_code", 200),
			attribute.String("server.address", "api.example"),
			attribute.String("url.full", "https://api.example/search?name=SECRET"),
			attribute.String("user_agent.original", "SECRET"),
			attribute.String("http.request.header.authorization", "Bearer SECRET"),
		)
		sp.End()
	})

	got := attrsOf(spans[0])
	for _, want := range []string{"ai.outcome", "http.request.method", "http.response.status_code", "server.address"} {
		if _, ok := got[want]; !ok {
			t.Errorf("%s was dropped; got %v", want, got)
		}
	}

	for _, banned := range []string{"url.full", "user_agent.original", "http.request.header.authorization"} {
		if _, ok := got[banned]; ok {
			t.Errorf("%s survived: %v", banned, got)
		}
	}
}

func TestScrub_dropsEventsBecauseRecordErrorCarriesTheErrorText(t *testing.T) {
	t.Parallel()

	spans := scrubbed(func(ctx context.Context, tp *sdktrace.TracerProvider) {
		_, sp := tp.Tracer("t").Start(ctx, "GET")
		sp.RecordError(errors.New("dial https://x/?name=SECRET"))
		sp.End()
	})

	if n := len(spans[0].Events); n != 0 {
		t.Fatalf("events = %d, want none", n)
	}
}

func TestScrub_statusKeepsOurClassWordsButNotFreeText(t *testing.T) {
	t.Parallel()

	spans := scrubbed(func(ctx context.Context, tp *sdktrace.TracerProvider) {
		tr := tp.Tracer("t")

		_, a := tr.Start(ctx, "ours")
		a.SetStatus(codes.Error, "quota_exceeded")
		a.End()

		_, b := tr.Start(ctx, "theirs")
		b.SetStatus(codes.Error, `Get "https://x/?name=SECRET": dial tcp: refused`)
		b.End()
	})

	if d := spans[0].Status.Description; d != "quota_exceeded" {
		t.Errorf("our class = %q, want kept", d)
	}

	if spans[1].Status.Code != codes.Error || spans[1].Status.Description != "" {
		t.Errorf("free text status = %+v, want Error with no description", spans[1].Status)
	}
}

func TestScrub_keepsTheStandardGenAIKeysButNotTheOnesThatCarryContent(t *testing.T) {
	t.Parallel()

	safe := []string{
		"gen_ai.operation.name", "gen_ai.provider.name", "gen_ai.request.model", "gen_ai.response.finish_reasons",
		"gen_ai.conversation.id", "gen_ai.tool.name", "gen_ai.tool.call.id", "gen_ai.usage.input_tokens", "gen_ai.usage.output_tokens",
	}
	content := []string{
		"gen_ai.input.messages", "gen_ai.output.messages", "gen_ai.system_instructions", "gen_ai.tool.definitions",
		"gen_ai.tool.call.arguments", "gen_ai.tool.call.result", "gen_ai.request.stop_sequences",
	}

	spans := scrubbed(func(ctx context.Context, tp *sdktrace.TracerProvider) {
		_, sp := tp.Tracer("t").Start(ctx, "chat")

		for _, k := range append(append([]string{}, safe...), content...) {
			sp.SetAttributes(attribute.String(k, "v"))
		}

		sp.End()
	})

	got := attrsOf(spans[0])

	for _, k := range safe {
		if _, ok := got[k]; !ok {
			t.Errorf("%s was dropped", k)
		}
	}

	for _, k := range content {
		if _, ok := got[k]; ok {
			t.Errorf("%s survived: it carries content", k)
		}
	}
}
