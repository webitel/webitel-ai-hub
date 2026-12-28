package service

import (
	"context"
	stderrors "errors"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/model"
)

const instrumentation = "github.com/webitel/webitel-ai-hub/internal/service"

// Values of gen_ai.operation.name. The conventions have no names for the last three.
const (
	opRealtime   = "realtime_inference"
	opChat       = "chat"
	opEmbeddings = "embeddings"
	opRerank     = "rerank"
	opTTS        = "tts"
	opSTT        = "stt"
)

// The GenAI conventions are not stable, so their names are kept only here.
// Prompts, answers, audio and keys never become attributes.
const (
	attrOperation      = attribute.Key("gen_ai.operation.name")
	attrProvider       = attribute.Key("gen_ai.provider.name")
	attrRequestModel   = attribute.Key("gen_ai.request.model")
	attrResponseModel  = attribute.Key("gen_ai.response.model")
	attrResponseID     = attribute.Key("gen_ai.response.id")
	attrFinishReasons  = attribute.Key("gen_ai.response.finish_reasons")
	attrConversation   = attribute.Key("gen_ai.conversation.id")
	attrInputTokens    = attribute.Key("gen_ai.usage.input_tokens")
	attrOutputTokens   = attribute.Key("gen_ai.usage.output_tokens")
	attrCacheRead      = attribute.Key("gen_ai.usage.cache_read.input_tokens")
	attrReasoning      = attribute.Key("gen_ai.usage.reasoning.output_tokens")
	attrTokenType      = attribute.Key("gen_ai.token.type")
	attrErrorType      = attribute.Key("error.type")
	attrProfile        = attribute.Key("webitel.ai_hub.profile_id")
	attrConnection     = attribute.Key("webitel.ai_hub.connection_id")
	attrSource         = attribute.Key("webitel.ai_hub.source")
	attrDialog         = attribute.Key("webitel.ai_hub.dialog_id")
	attrProviderReqID  = attribute.Key("webitel.ai_hub.provider_request_id")
	metricTokens       = "gen_ai.client.token.usage"
	metricDuration     = "gen_ai.client.operation.duration"
	metricFirstChunk   = "gen_ai.client.operation.time_to_first_chunk"
	metricLedgerBuffer = "webitel.ai_hub.ledger.buffer.size"
	metricLedgerErrors = "webitel.ai_hub.ledger.write.errors"
	metricFallback     = "webitel.ai_hub.fallback"
	attrFromProvider   = attribute.Key("from_provider")
	attrToProvider     = attribute.Key("to_provider")
	attrReason         = attribute.Key("reason")
	providerErrorIDs   = "ai_hub.provider."
	classCanceled      = "canceled"
	classOther         = "other"
	tokenTypeInput     = "input"
	tokenTypeOutput    = "output"
	secondsUnit        = "s"
	tokensUnit         = "{token}"
	vertexProviderName = "gcp.vertex_ai"
	geminiProviderName = "gcp.gemini"
)

// Bucket boundaries the conventions recommend.
var (
	tokenBuckets = []float64{
		1, 4, 16, 64, 256, 1024, 4096, 16384, 65536, 262144, 1048576, 4194304, 16777216, 67108864,
	}
	// DurationBuckets are in seconds.
	DurationBuckets = []float64{
		0.01, 0.02, 0.04, 0.08, 0.16, 0.32, 0.64, 1.28, 2.56, 5.12, 10.24, 20.48, 40.96, 81.92,
	}
)

var finishReasonNames = map[aiprovider.FinishReason]string{
	aiprovider.FinishStop:          "stop",
	aiprovider.FinishToolCalls:     "tool_calls",
	aiprovider.FinishLength:        "length",
	aiprovider.FinishContentFilter: "content_filter",
}

// telemetry traces and measures the provider calls.
type telemetry struct {
	tracer     trace.Tracer
	tokens     metric.Int64Histogram
	duration   metric.Float64Histogram
	firstChunk metric.Float64Histogram
	fallback   metric.Int64Counter
}

func newTelemetry() (*telemetry, error) {
	meter := otel.Meter(instrumentation)

	tokens, tokensErr := meter.Int64Histogram(metricTokens, metric.WithUnit(tokensUnit),
		metric.WithDescription("Tokens used by a provider call."),
		metric.WithExplicitBucketBoundaries(tokenBuckets...))
	duration, durationErr := meter.Float64Histogram(metricDuration, metric.WithUnit(secondsUnit),
		metric.WithDescription("Duration of a provider call."),
		metric.WithExplicitBucketBoundaries(DurationBuckets...))
	firstChunk, firstChunkErr := meter.Float64Histogram(metricFirstChunk, metric.WithUnit(secondsUnit),
		metric.WithDescription("Time to the first chunk of a streamed answer."),
		metric.WithExplicitBucketBoundaries(DurationBuckets...))

	fallback, fallbackErr := meter.Int64Counter(metricFallback, metric.WithUnit("{call}"),
		metric.WithDescription("Calls passed to the fallback profile."))

	return &telemetry{
		tracer: otel.Tracer(instrumentation), tokens: tokens, duration: duration, firstChunk: firstChunk,
		fallback: fallback,
	}, stderrors.Join(tokensErr, durationErr, firstChunkErr, fallbackErr)
}

// countFallback records that a call passed from one provider to another.
func (t *telemetry) countFallback(ctx context.Context, from, to Target, reason error) {
	t.fallback.Add(ctx, 1, metric.WithAttributes(
		attrFromProvider.String(providerName(from.Descriptor)),
		attrToProvider.String(providerName(to.Descriptor)),
		attrReason.String(errorClass(reason)),
	))
}

// attempt is one provider call, which gives one ledger record. finish is called
// exactly once.
type attempt struct {
	telemetry *telemetry
	span      trace.Span
	started   time.Time
	attrs     []attribute.KeyValue
	ledger    *Ledger
	record    *model.LedgerRecord
	content   *content
}

// start opens the span of a provider call.
func (t *telemetry) start(ctx context.Context, operation string, call Call, p *model.Profile, target Target) (context.Context, *attempt) {
	attrs := []attribute.KeyValue{
		attrOperation.String(operation),
		attrProvider.String(providerName(target.Descriptor)),
		attrRequestModel.String(p.ModelName),
	}

	spanAttrs := append([]attribute.KeyValue{
		attrProfile.String(p.ID.String()),
		attrConnection.String(p.ConnectionID.String()),
		attrSource.String(call.Source),
	}, attrs...)
	if call.ConversationID != "" {
		spanAttrs = append(spanAttrs, attrConversation.String(call.ConversationID))
	}

	ctx, span := t.tracer.Start( //nolint:spancheck // finish ends it
		ctx, operation+" "+p.ModelName,
		trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(spanAttrs...),
	)

	return ctx, &attempt{telemetry: t, span: span, started: time.Now(), attrs: attrs} //nolint:spancheck // finish ends it
}

// first records the arrival of the first chunk of a stream.
func (a *attempt) first(ctx context.Context) {
	a.telemetry.firstChunk.Record(ctx, time.Since(a.started).Seconds(), metric.WithAttributes(a.attrs...))
}

// stopped records why a language model ended its answer.
func (a *attempt) stopped(reason aiprovider.FinishReason) {
	a.span.SetAttributes(attrFinishReasons.StringSlice([]string{finishReasonNames[reason]}))

	// The provider answers a cut answer with success, but for the user it is a refusal.
	if reason == aiprovider.FinishContentFilter {
		a.record.Status = errorClass(aiprovider.ErrContentFiltered)
	}
}

// finish ends the call. usage is what the provider reported, also with an error.
func (a *attempt) finish(ctx context.Context, meta aiprovider.Meta, usage aiprovider.Usage, err error) {
	defer a.span.End()

	if meta.ResponseModel != "" {
		a.attrs = append(a.attrs, attrResponseModel.String(meta.ResponseModel))
		a.span.SetAttributes(attrResponseModel.String(meta.ResponseModel))
	}

	if meta.ResponseID != "" {
		a.span.SetAttributes(attrResponseID.String(meta.ResponseID))
	}

	a.recordTokens(ctx, usage)

	if err != nil {
		class := errorClass(err)
		a.record.Status = class
		a.attrs = append(a.attrs, attrErrorType.String(class))
		a.span.SetAttributes(attrErrorType.String(class))
		a.span.SetStatus(codes.Error, class)

		if id := aiprovider.RequestID(err); id != "" {
			a.span.SetAttributes(attrProviderReqID.String(id))
		}
	}

	elapsed := time.Since(a.started)
	a.telemetry.duration.Record(ctx, elapsed.Seconds(), metric.WithAttributes(a.attrs...))

	a.record.DurationMs = elapsed.Milliseconds()
	setUsage(a.record, usage)
	a.content.store(a.record)
	a.ledger.Add(ctx, a.record)
}

func (a *attempt) recordTokens(ctx context.Context, usage aiprovider.Usage) {
	var input, output int64

	switch u := usage.(type) {
	case aiprovider.TokenUsage:
		input, output = u.UnitsIn(), u.UnitsOut()
		a.span.SetAttributes(attrCacheRead.Int64(u.CachedReadTokens), attrReasoning.Int64(u.ThinkingTokens))
	case aiprovider.EmbedUsage:
		input = u.Tokens
	case aiprovider.RealtimeUsage:
		input, output = u.Tokens.UnitsIn()+u.ToolUsePromptTokens, u.Tokens.UnitsOut()
		a.span.SetAttributes(attrCacheRead.Int64(u.Tokens.CachedReadTokens), attrReasoning.Int64(u.Tokens.ThinkingTokens))
	default:
		return
	}

	a.span.SetAttributes(attrInputTokens.Int64(input), attrOutputTokens.Int64(output))

	for kind, count := range map[string]int64{tokenTypeInput: input, tokenTypeOutput: output} {
		if count > 0 {
			a.telemetry.tokens.Record(ctx, count,
				metric.WithAttributes(a.attrs...), metric.WithAttributes(attrTokenType.String(kind)))
		}
	}
}

// providerName is the provider as the conventions name it.
func providerName(d aiprovider.Descriptor) string {
	switch {
	case d.Provider != "gemini":
		return d.Provider
	case d.Tier == aiprovider.TierEnterprise:
		return vertexProviderName
	default:
		return geminiProviderName
	}
}

// errorClass names a failure with a word from a small set, for example "timeout".
func errorClass(err error) string {
	if errors.Is(err, context.Canceled) {
		return classCanceled
	}

	if class, ok := strings.CutPrefix(errors.ID(err), providerErrorIDs); ok {
		return class
	}

	return classOther
}
