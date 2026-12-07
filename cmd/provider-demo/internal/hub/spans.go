package hub

import (
	"context"
	"errors"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// What a span may say. A span carries only what this file names: the profile
// and provider and model that were chosen, the kind and outcome of the call, the
// ids that tie it to its ledger record and connection, the token counts, and the
// class of a failure. The gen_ai.* keys are the OpenTelemetry GenAI semantic
// conventions; the ai.* keys are the ones that have no standard name. The
// conventions also define keys that carry content (messages, tool arguments):
// none of those is here, and none may be added. It never carries a credential, an endpoint, a header, a prompt, an
// answer, tool arguments or the text of a provider error: a trace is read by
// more people than the ledger is, and a provider's error body can echo the
// request. Add a key here, deliberately, to widen it.
const (
	attrProfile      = "ai.profile"
	attrProvider     = "gen_ai.provider.name"
	attrModel        = "gen_ai.request.model"
	attrOperation    = "gen_ai.operation.name"
	attrConversation = "gen_ai.conversation.id"
	attrFinish       = "gen_ai.response.finish_reasons"
	attrInTokens     = "gen_ai.usage.input_tokens"
	attrOutTokens    = "gen_ai.usage.output_tokens"
	attrKind         = "ai.kind"
	attrStreamed     = "ai.streamed"
	attrOutcome      = "ai.outcome"
	attrRecordID     = "ai.usage_record.id"
	attrConnectionID = "ai.connection.id"
	attrStepDetail   = "ai.step.detail"
	attrSession      = "ai.session"
	attrTurn         = "ai.turn"
	attrTurnOutcome  = "ai.turn.outcome"
)

// failureClasses name a failure by the sentinel it wraps. The name, never the
// error text, goes on a span.
var failureClasses = []struct {
	err   error
	class string
}{
	{aiprovider.ErrQuotaExceeded, "quota_exceeded"},
	{aiprovider.ErrTimeout, "timeout"},
	{aiprovider.ErrContentFiltered, "content_filtered"},
	{aiprovider.ErrAuthFailed, "auth_failed"},
	{aiprovider.ErrInvalidRequest, "invalid_request"},
	{aiprovider.ErrFailed, "failed"},
	{ErrTooManySessions, "too_many_sessions"},
	{ErrIdleTimeout, "idle_timeout"},
	{ErrClosed, "closed"},
	{ErrOutOfOrder, "out_of_order"},
	{ErrToolResults, "tool_results"},
	{context.Canceled, "canceled"},
	{context.DeadlineExceeded, "timeout"},
}

// failureClass says what kind of failure err is, in a few fixed words.
func failureClass(err error) string {
	for _, c := range failureClasses {
		if errors.Is(err, c.err) {
			return c.class
		}
	}

	return "error"
}

// endSpan ends the span, marking it failed with the class of err when there is one.
func endSpan(span trace.Span, err error) {
	if err != nil {
		span.SetStatus(codes.Error, failureClass(err))
	}

	span.End()
}

// operationName is the standard name of the operation a kind of call is, for the
// kinds the conventions know; the others have none.
func operationName(k Kind) (string, bool) {
	switch k {
	case KindChat:
		return "chat", true
	case KindEmbed:
		return "embeddings", true
	default:
		return "", false
	}
}

// tokenAttrs are the token counts of a chat call or turn.
func tokenAttrs(u aiprovider.TokenUsage) []attribute.KeyValue {
	return []attribute.KeyValue{
		attribute.Int64(attrInTokens, u.PromptTokens),
		attribute.Int64(attrOutTokens, u.ResponseTokens),
	}
}

func detailAttr(detail string) trace.SpanStartOption {
	return trace.WithAttributes(attribute.String(attrStepDetail, detail))
}

// endTurn ends a turn's span: how it ended ("done", "tool_calls", "failed",
// "abandoned") and, for a failure, its class. A turn the model finished also says
// why, as the standard finish reason, and its tokens when the provider reported
// them.
func endTurn(span trace.Span, how string, usage *aiprovider.TokenUsage, err error) {
	if span == nil {
		return
	}

	span.SetAttributes(attribute.String(attrTurnOutcome, how))

	switch how {
	case "done":
		span.SetAttributes(attribute.StringSlice(attrFinish, []string{"stop"}))
	case "tool_calls":
		span.SetAttributes(attribute.StringSlice(attrFinish, []string{"tool_calls"}))
	}

	if usage != nil {
		span.SetAttributes(tokenAttrs(*usage)...)
	}

	endSpan(span, err)
}
