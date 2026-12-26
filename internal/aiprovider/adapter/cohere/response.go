package cohere

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// answer is what a chat call produced, from either a unary response or a
// folded stream. Both build the Hub response through finish.
type answer struct {
	id       string
	texts    []string
	calls    []aiprovider.ToolCall
	toolPlan string
	reason   string
	usage    *usage
}

// parseResponse converts a unary chat response.
func parseResponse(model string, resp *chatResponse) (aiprovider.LLMResponse, aiprovider.TokenUsage, error) {
	if resp == nil || resp.Message == nil {
		return aiprovider.LLMResponse{}, usageOf(resp), aiprovider.Failed(errors.New("cohere: response has no message"))
	}

	a := answer{id: resp.ID, toolPlan: resp.Message.ToolPlan, reason: resp.FinishReason, usage: resp.Usage}

	// Thinking items are the model's reasoning, not part of the answer.
	for _, item := range resp.Message.Content {
		if item.Text != nil {
			a.texts = append(a.texts, *item.Text)
		}
	}

	for _, tc := range resp.Message.ToolCalls {
		call, err := hubToolCall(tc)
		if err != nil {
			return aiprovider.LLMResponse{}, tokenUsage(resp.Usage), err
		}

		a.calls = append(a.calls, call)
	}

	return a.finish(model)
}

func usageOf(resp *chatResponse) aiprovider.TokenUsage {
	if resp == nil {
		return aiprovider.TokenUsage{}
	}

	return tokenUsage(resp.Usage)
}

func hubToolCall(tc toolCall) (aiprovider.ToolCall, error) {
	if tc.Function.Name == "" {
		return aiprovider.ToolCall{}, aiprovider.Failed(errors.New("cohere: tool call has no function name"))
	}

	args := tc.Function.Arguments
	if args == "" {
		args = "{}"
	}

	if !json.Valid([]byte(args)) {
		return aiprovider.ToolCall{}, aiprovider.Failed(fmt.Errorf("cohere: arguments of tool call %q are not JSON", tc.Function.Name))
	}

	return aiprovider.ToolCall{ID: tc.ID, Name: tc.Function.Name, Args: json.RawMessage(args)}, nil
}

// finish builds the Hub response. A finish reason that is not an answer (ERROR,
// TIMEOUT) is an error; the usage comes with it, because the vendor billed the
// tokens.
func (a answer) finish(model string) (aiprovider.LLMResponse, aiprovider.TokenUsage, error) {
	reason, err := finishReason(a.reason, len(a.calls) > 0)
	if err != nil {
		return aiprovider.LLMResponse{}, tokenUsage(a.usage), err
	}

	msg := aiprovider.Message{Role: aiprovider.RoleAssistant, ToolCalls: a.calls}

	for _, t := range a.texts {
		msg.Parts = append(msg.Parts, aiprovider.Part{Type: aiprovider.PartText, Text: t})
	}

	if len(a.calls) > 0 && a.toolPlan != "" {
		data, err := json.Marshal(state{ToolPlan: a.toolPlan})
		if err != nil {
			return aiprovider.LLMResponse{}, tokenUsage(a.usage), aiprovider.Failed(err)
		}

		msg.State = &aiprovider.ProviderState{Provider: providerName, Data: data}
	}

	resp := aiprovider.LLMResponse{
		Message:      msg,
		FinishReason: reason,
		Meta:         aiprovider.Meta{ResponseModel: model, ResponseID: a.id},
	}

	return resp, tokenUsage(a.usage), nil
}

func finishReason(r string, hasToolCalls bool) (aiprovider.FinishReason, error) {
	switch r {
	case "COMPLETE", "STOP_SEQUENCE":
		if hasToolCalls {
			return aiprovider.FinishToolCalls, nil
		}

		return aiprovider.FinishStop, nil
	case "TOOL_CALL":
		return aiprovider.FinishToolCalls, nil
	case "MAX_TOKENS":
		return aiprovider.FinishLength, nil
	case "TIMEOUT":
		return aiprovider.FinishUnspecified, withCause(aiprovider.ErrTimeout, errors.New("cohere: generation timed out"))
	case "ERROR":
		return aiprovider.FinishUnspecified, aiprovider.Failed(errors.New("cohere: generation failed"))
	default:
		return aiprovider.FinishUnspecified, aiprovider.Failed(fmt.Errorf("cohere: unknown finish reason %q", r))
	}
}

// tokenUsage prefers billed units, which are what Cohere charges, and falls
// back to the raw token counts when a response carries no billing. Reasoning
// tokens are part of the output (a live reply to "reply with OK" had 39
// reasoning tokens inside 40 billed output tokens), so they are reported as
// ThinkingTokens and ThoughtsOutsideResponse stays false.
func tokenUsage(u *usage) aiprovider.TokenUsage {
	if u == nil {
		return aiprovider.TokenUsage{}
	}

	in := u.BilledUnits.input()
	if in == 0 {
		in = u.Tokens.input()
	}

	out := u.BilledUnits.output()
	if out == 0 {
		out = u.Tokens.output()
	}

	return aiprovider.TokenUsage{
		PromptTokens:     in,
		ResponseTokens:   out,
		ThinkingTokens:   u.Tokens.reasoning(),
		CachedReadTokens: count(u.CachedTokens),
	}
}
