package main

import (
	"context"
	"os"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// defaultOTLPEndpoint is where the Aspire dashboard of compose.yaml listens for
// OTLP over gRPC. The http scheme means a plain connection.
const defaultOTLPEndpoint = "http://localhost:4317"

// serviceName is how the demo shows up in the dashboard.
const serviceName = "provider-demo"

// tracingEndpoint says where spans go and whether they go at all. It follows the
// standard variables: OTEL_EXPORTER_OTLP_ENDPOINT picks the collector and
// OTEL_SDK_DISABLED=true turns tracing off.
func tracingEndpoint(getenv func(string) string) (endpoint string, enabled bool) {
	if strings.EqualFold(strings.TrimSpace(getenv("OTEL_SDK_DISABLED")), "true") {
		return "", false
	}

	if ep := strings.TrimSpace(getenv("OTEL_EXPORTER_OTLP_ENDPOINT")); ep != "" {
		return ep, true
	}

	return defaultOTLPEndpoint, true
}

// newTracerProvider is the demo's SDK over an exporter: spans are batched, named
// after the service, and pass through the scrubbing exporter before they leave.
// Shutdown flushes what is batched.
func newTracerProvider(exp sdktrace.SpanExporter) *sdktrace.TracerProvider {
	return sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(scrubbingExporter(exp)),
		sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", serviceName))),
	)
}

// startTracing sends spans to an OTLP collector over gRPC. It does not wait for
// the collector: the connection is made in the background, so the demo starts
// with the dashboard down, and spans of that time are dropped.
func startTracing(ctx context.Context, endpoint string) (*sdktrace.TracerProvider, error) {
	exp, err := otlptracegrpc.New(ctx, otlptracegrpc.WithEndpointURL(endpoint))
	if err != nil {
		return nil, err
	}

	return newTracerProvider(exp), nil
}

// tracingFromEnv starts tracing as the environment says; nil when it is off.
func tracingFromEnv(ctx context.Context) (*sdktrace.TracerProvider, string, error) {
	endpoint, on := tracingEndpoint(os.Getenv)
	if !on {
		return nil, "", nil
	}

	tp, err := startTracing(ctx, endpoint)

	return tp, endpoint, err
}

// defaultTraceURL is where the Aspire dashboard of compose.yaml shows a trace;
// the trace ID is appended.
const defaultTraceURL = "http://localhost:18888/traces/detail/"

// traceViewURL is what the UI links a trace ID to: nothing when tracing is off,
// the override when there is one, the local Aspire dashboard otherwise.
func traceViewURL(tracing bool, override string) string {
	if !tracing {
		return ""
	}

	if override = strings.TrimSpace(override); override != "" {
		return override
	}

	return defaultTraceURL
}
