package session

import (
	"context"
	"errors"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/service"
)

const instrumentation = "github.com/webitel/webitel-ai-hub/internal/service/session"

const (
	attrEndReason    = attribute.Key("end_reason")
	attrOperation    = attribute.Key("gen_ai.operation.name")
	attrConversation = attribute.Key("gen_ai.conversation.id")
	attrToolName     = attribute.Key("gen_ai.tool.name")
	attrToolType     = attribute.Key("gen_ai.tool.type")
	attrToolCallID   = attribute.Key("gen_ai.tool.call.id")
	attrErrorType    = attribute.Key("error.type")

	metricTool      = "gen_ai.execute_tool.duration"
	metricActive    = "webitel.ai_hub.voice.sessions.active"
	metricEnded     = "webitel.ai_hub.voice.sessions"
	metricReconnect = "webitel.ai_hub.voice.reconnects"

	opExecuteTool    = "execute_tool"
	toolTypeFunction = "function"
	toolNameOther    = "_OTHER"
	classCanceled    = "canceled"
)

// telemetry measures the sessions and the functions their callers run. The calls of
// the provider are measured by the service package.
type telemetry struct {
	tracer     trace.Tracer
	tool       metric.Float64Histogram
	ended      metric.Int64Counter
	reconnects metric.Int64Counter
}

func newTelemetry() (*telemetry, error) {
	meter := otel.Meter(instrumentation)

	tool, toolErr := meter.Float64Histogram(metricTool, metric.WithUnit("s"),
		metric.WithDescription("Time from a function call of a voice session to its result."),
		metric.WithExplicitBucketBoundaries(service.DurationBuckets...))
	ended, endedErr := meter.Int64Counter(metricEnded, metric.WithUnit("{session}"),
		metric.WithDescription("Ended voice sessions, by reason."))
	reconnects, reconnectsErr := meter.Int64Counter(metricReconnect, metric.WithUnit("{connection}"),
		metric.WithDescription("Connections to a provider that were replaced during a voice session."))

	return &telemetry{tracer: otel.Tracer(instrumentation), tool: tool, ended: ended, reconnects: reconnects},
		errors.Join(toolErr, endedErr, reconnectsErr)
}

// observeActive reports the open sessions of the instance.
func observeActive(active func() int64) error {
	_, err := otel.Meter(instrumentation).Int64ObservableGauge(metricActive, metric.WithUnit("{session}"),
		metric.WithDescription("Open voice sessions."),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			o.Observe(active())

			return nil
		}))

	return err
}

func (t *telemetry) countEnd(ctx context.Context, end endReason) {
	t.ended.Add(ctx, 1, metric.WithAttributes(attrEndReason.String(string(end))))
}

// countReconnect also marks the moment in the span of the call.
func (t *telemetry) countReconnect(ctx context.Context) {
	t.reconnects.Add(ctx, 1)
	trace.SpanFromContext(ctx).AddEvent("provider reconnected")
}

// toolSpan measures one function call, which the caller of the session runs.
type toolSpan struct {
	telemetry *telemetry
	span      trace.Span
	started   time.Time
}

func (t *telemetry) startTool(ctx context.Context, dialogID string, call aiprovider.ToolCall) *toolSpan {
	_, span := t.tracer.Start(ctx, opExecuteTool+" "+call.Name, trace.WithAttributes( //nolint:spancheck // end ends it
		attrOperation.String(opExecuteTool), attrToolName.String(call.Name), attrToolType.String(toolTypeFunction),
		attrToolCallID.String(call.ID), attrConversation.String(dialogID),
	))

	return &toolSpan{telemetry: t, span: span, started: time.Now()} //nolint:spancheck // end ends it
}

// end is called with false when the session ends before the result comes.
func (s *toolSpan) end(ctx context.Context, answered bool) {
	defer s.span.End()

	// Clients name the functions, so a metric with the names would grow without a limit.
	attrs := []attribute.KeyValue{attrToolName.String(toolNameOther), attrToolType.String(toolTypeFunction)}

	if !answered {
		attrs = append(attrs, attrErrorType.String(classCanceled))
		s.span.SetAttributes(attrErrorType.String(classCanceled))
		s.span.SetStatus(codes.Error, classCanceled)
	}

	s.telemetry.tool.Record(ctx, time.Since(s.started).Seconds(), metric.WithAttributes(attrs...))
}
