package main

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestTracingEndpoint_defaultsToTheLocalAspire(t *testing.T) {
	t.Parallel()

	ep, on := tracingEndpoint(env(nil))
	if !on || ep != "http://localhost:4317" {
		t.Fatalf("endpoint = %q on=%v", ep, on)
	}
}

func TestTracingEndpoint_takesTheStandardVariable(t *testing.T) {
	t.Parallel()

	ep, on := tracingEndpoint(env(map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": " http://collector:4317 "}))
	if !on || ep != "http://collector:4317" {
		t.Fatalf("endpoint = %q on=%v", ep, on)
	}
}

func TestTracingEndpoint_theStandardSwitchTurnsItOff(t *testing.T) {
	t.Parallel()

	for _, v := range []string{"true", "TRUE", "True"} {
		if _, on := tracingEndpoint(env(map[string]string{"OTEL_SDK_DISABLED": v})); on {
			t.Fatalf("OTEL_SDK_DISABLED=%s left tracing on", v)
		}
	}

	if _, on := tracingEndpoint(env(map[string]string{"OTEL_SDK_DISABLED": "false"})); !on {
		t.Fatal("OTEL_SDK_DISABLED=false must leave tracing on")
	}
}

func TestNewTracerProvider_namesTheServiceAndScrubsWhatItExports(t *testing.T) {
	t.Parallel()

	mem := tracetest.NewInMemoryExporter()
	tp := newTracerProvider(mem)

	_, sp := tp.Tracer("t").Start(context.Background(), "GET")
	sp.SetAttributes(attribute.String("ai.outcome", "ok"), attribute.String("url.full", "https://x/?name=SECRET"))
	sp.End()

	// ForceFlush, not Shutdown: the in-memory exporter forgets its spans on Shutdown.
	if err := tp.ForceFlush(context.Background()); err != nil {
		t.Fatal(err)
	}

	spans := mem.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("exported %d spans, want 1", len(spans))
	}

	got := attrsOf(spans[0])
	if got["ai.outcome"] != "ok" || got["url.full"] != "" {
		t.Fatalf("attributes = %v", got)
	}

	var service string

	for _, kv := range spans[0].Resource.Attributes() {
		if kv.Key == "service.name" {
			service = kv.Value.Emit()
		}
	}

	if service != "provider-demo" {
		t.Fatalf("service.name = %q", service)
	}
}

func TestStartTracing_doesNotNeedACollectorToStart(t *testing.T) {
	t.Parallel()

	// Nothing listens there: the demo must still come up.
	tp, err := startTracing(context.Background(), "http://127.0.0.1:1")
	if err != nil {
		t.Fatalf("startTracing with no collector: %v", err)
	}

	if tp == nil {
		t.Fatal("no provider")
	}
}

func TestTraceViewURL(t *testing.T) {
	t.Parallel()

	if got := traceViewURL(true, ""); got != "http://localhost:18888/traces/detail/" {
		t.Errorf("default = %q, want the local Aspire dashboard", got)
	}

	if got := traceViewURL(true, "http://aspire:18888/traces/detail/"); got != "http://aspire:18888/traces/detail/" {
		t.Errorf("override = %q", got)
	}

	if got := traceViewURL(false, "http://aspire:18888/traces/detail/"); got != "" {
		t.Errorf("with tracing off there is nothing to open: %q", got)
	}
}
