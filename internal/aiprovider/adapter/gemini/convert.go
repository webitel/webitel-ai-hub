// Package gemini adapts the Gemini API (consumer) and Agent Platform (enterprise)
// to the aiprovider capability clients through the official genai SDK.
package gemini

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

const providerName = "gemini"

// state is what the adapter keeps in aiprovider.ProviderState between turns.
// Signatures[i] belongs to ToolCalls[i] of the same message.
type state struct {
	Signatures [][]byte `json:"signatures"`
}

// buildRequest converts one Hub request into SDK contents and config.
// providerOptions is the profile's provider_options; the allowed keys of its
// "gemini" object fill GenerateContentConfig.
func buildRequest(req aiprovider.LLMRequest, providerOptions json.RawMessage) ([]*genai.Content, *genai.GenerateContentConfig, error) {
	if len(req.Messages) == 0 {
		return nil, nil, aiprovider.InvalidRequest(errors.New("gemini: messages are empty"))
	}

	cfg, err := configFromOptions(providerOptions)
	if err != nil {
		return nil, nil, err
	}

	contents := make([]*genai.Content, 0, len(req.Messages))

	for _, m := range req.Messages {
		c, err := messageToContent(m)
		if err != nil {
			return nil, nil, err
		}

		contents = append(contents, c)
	}

	if req.Instructions != "" {
		cfg.SystemInstruction = &genai.Content{Parts: []*genai.Part{{Text: req.Instructions}}}
	}

	if len(req.Tools) > 0 {
		cfg.Tools = []*genai.Tool{{FunctionDeclarations: declarations(req.Tools)}}
	}

	if len(req.ResponseSchema) > 0 {
		cfg.ResponseMIMEType = "application/json"
		cfg.ResponseJsonSchema = req.ResponseSchema
	}

	return contents, cfg, nil
}

func configFromOptions(raw json.RawMessage) (*genai.GenerateContentConfig, error) {
	var opts generateOptions
	if err := decodeOptions(raw, &opts); err != nil {
		return nil, err
	}

	return &genai.GenerateContentConfig{
		Temperature:      opts.Temperature,
		TopP:             opts.TopP,
		TopK:             opts.TopK,
		MaxOutputTokens:  opts.MaxOutputTokens,
		Seed:             opts.Seed,
		StopSequences:    opts.StopSequences,
		PresencePenalty:  opts.PresencePenalty,
		FrequencyPenalty: opts.FrequencyPenalty,
		SafetySettings:   opts.SafetySettings,
		ThinkingConfig:   opts.ThinkingConfig,
	}, nil
}

// section returns the "gemini" object of provider options, or nil when absent.
func section(raw json.RawMessage) (json.RawMessage, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}

	var sections map[string]json.RawMessage
	if err := json.Unmarshal(raw, &sections); err != nil {
		return nil, aiprovider.InvalidRequest(fmt.Errorf("gemini: provider options: %w", err))
	}

	return bytes.TrimSpace(sections[providerName]), nil
}

func declarations(tools []aiprovider.Tool) []*genai.FunctionDeclaration {
	out := make([]*genai.FunctionDeclaration, 0, len(tools))

	for _, t := range tools {
		d := &genai.FunctionDeclaration{Name: t.Name, Description: t.Description}
		if len(t.Parameters) > 0 {
			d.ParametersJsonSchema = t.Parameters
		}

		out = append(out, d)
	}

	return out
}

func messageToContent(m aiprovider.Message) (*genai.Content, error) {
	for _, p := range m.Parts {
		if p.Type != aiprovider.PartText {
			return nil, aiprovider.InvalidRequest(fmt.Errorf("gemini: message part type %d is not supported", p.Type))
		}
	}

	switch {
	case len(m.ToolResults) > 0:
		return toolResultContent(m.ToolResults)
	case len(m.ToolCalls) > 0:
		return toolCallContent(m)
	default:
		return &genai.Content{Role: role(m.Role), Parts: []*genai.Part{{Text: m.Text()}}}, nil
	}
}

func role(r aiprovider.Role) string {
	if r == aiprovider.RoleAssistant {
		return genai.RoleModel
	}

	return genai.RoleUser
}

func toolResultContent(results []aiprovider.ToolResult) (*genai.Content, error) {
	parts := make([]*genai.Part, 0, len(results))

	for _, r := range results {
		obj, err := object(r.Output)
		if err != nil {
			return nil, aiprovider.InvalidRequest(fmt.Errorf("gemini: tool result %q: %w", r.Name, err))
		}

		parts = append(parts, &genai.Part{FunctionResponse: &genai.FunctionResponse{
			ID: r.ID, Name: r.Name, Response: obj,
		}})
	}

	return &genai.Content{Role: genai.RoleUser, Parts: parts}, nil
}

// object decodes a JSON value into the object Gemini requires. A value that is
// not an object is wrapped as {"result": value}.
func object(raw json.RawMessage) (map[string]any, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return make(map[string]any), nil
	}

	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}

	if obj, ok := v.(map[string]any); ok {
		return obj, nil
	}

	return map[string]any{"result": v}, nil
}

func toolCallContent(m aiprovider.Message) (*genai.Content, error) {
	sigs := signaturesOf(m)
	parts := make([]*genai.Part, 0, len(m.ToolCalls))

	for i, tc := range m.ToolCalls {
		args, err := object(tc.Args)
		if err != nil {
			return nil, aiprovider.InvalidRequest(fmt.Errorf("gemini: tool call %q args: %w", tc.Name, err))
		}

		p := &genai.Part{FunctionCall: &genai.FunctionCall{ID: tc.ID, Name: tc.Name, Args: args}}
		if i < len(sigs) {
			p.ThoughtSignature = sigs[i]
		}

		parts = append(parts, p)
	}

	return &genai.Content{Role: genai.RoleModel, Parts: parts}, nil
}

// signaturesOf returns the thought signatures saved for m. State from another
// provider, or state that does not decode, yields none.
func signaturesOf(m aiprovider.Message) [][]byte {
	if m.State == nil || m.State.Provider != providerName {
		return nil
	}

	var s state
	if err := json.Unmarshal(m.State.Data, &s); err != nil {
		return nil
	}

	return s.Signatures
}

// parseResponse converts one SDK response (or one stream frame folded into a
// full response) into a Hub answer and its token usage.
func parseResponse(resp *genai.GenerateContentResponse) (aiprovider.LLMResponse, aiprovider.TokenUsage, error) {
	if resp == nil || len(resp.Candidates) == 0 {
		return aiprovider.LLMResponse{}, usageOf(resp), emptyResponseError(resp)
	}

	cand := resp.Candidates[0]
	msg := aiprovider.Message{Role: aiprovider.RoleAssistant}

	var sigs [][]byte

	if cand.Content != nil {
		for _, p := range cand.Content.Parts {
			if p.Thought {
				continue
			}

			msg.Parts = appendText(msg.Parts, p.Text)

			if p.FunctionCall != nil {
				msg.ToolCalls = append(msg.ToolCalls, toolCall(p.FunctionCall))
				sigs = append(sigs, p.ThoughtSignature)
			}
		}
	}

	msg.State = stateOf(sigs)

	return aiprovider.LLMResponse{
		Message:      msg,
		FinishReason: finishReason(cand.FinishReason, len(msg.ToolCalls) > 0),
		Meta:         aiprovider.Meta{ResponseModel: resp.ModelVersion, ResponseID: resp.ResponseID},
	}, tokenUsage(resp.UsageMetadata), nil
}

// usageOf is the usage of a response that has no answer: a blocked prompt is
// still counted.
func usageOf(resp *genai.GenerateContentResponse) aiprovider.TokenUsage {
	if resp == nil {
		return aiprovider.TokenUsage{}
	}

	return tokenUsage(resp.UsageMetadata)
}

func emptyResponseError(resp *genai.GenerateContentResponse) error {
	if resp != nil && resp.PromptFeedback != nil && resp.PromptFeedback.BlockReason != "" {
		return aiprovider.ContentFiltered(fmt.Errorf("gemini: prompt blocked: %s", resp.PromptFeedback.BlockReason))
	}

	return aiprovider.Failed(errors.New("gemini: response has no candidates"))
}

func appendText(parts []aiprovider.Part, text string) []aiprovider.Part {
	if text == "" {
		return parts
	}

	return append(parts, aiprovider.Part{Type: aiprovider.PartText, Text: text})
}

func toolCall(fc *genai.FunctionCall) aiprovider.ToolCall {
	args, err := json.Marshal(fc.Args)
	if err != nil || fc.Args == nil {
		args = []byte(`{}`)
	}

	return aiprovider.ToolCall{ID: fc.ID, Name: fc.Name, Args: args}
}

// stateOf keeps signatures only when at least one is present.
func stateOf(sigs [][]byte) *aiprovider.ProviderState {
	for _, s := range sigs {
		if len(s) == 0 {
			continue
		}

		// Marshaling a slice of byte slices cannot fail.
		data, err := json.Marshal(state{Signatures: sigs})
		if err != nil {
			return nil
		}

		return &aiprovider.ProviderState{Provider: providerName, Data: data}
	}

	return nil
}

func finishReason(r genai.FinishReason, hasCalls bool) aiprovider.FinishReason {
	switch r { //nolint:exhaustive // every other reason ends the turn normally
	case genai.FinishReasonMaxTokens:
		return aiprovider.FinishLength
	case genai.FinishReasonSafety, genai.FinishReasonRecitation, genai.FinishReasonBlocklist,
		genai.FinishReasonProhibitedContent, genai.FinishReasonSPII,
		genai.FinishReasonImageSafety, genai.FinishReasonImageProhibitedContent, genai.FinishReasonImageRecitation:
		return aiprovider.FinishContentFilter
	}

	if hasCalls {
		return aiprovider.FinishToolCalls
	}

	return aiprovider.FinishStop
}

func tokenUsage(m *genai.GenerateContentResponseUsageMetadata) aiprovider.TokenUsage {
	if m == nil {
		return aiprovider.TokenUsage{}
	}

	return aiprovider.TokenUsage{
		PromptTokens:            int64(m.PromptTokenCount),
		ResponseTokens:          int64(m.CandidatesTokenCount),
		ThinkingTokens:          int64(m.ThoughtsTokenCount),
		CachedReadTokens:        int64(m.CachedContentTokenCount),
		ThoughtsOutsideResponse: true,
	}
}
