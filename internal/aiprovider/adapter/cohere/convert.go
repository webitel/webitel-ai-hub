// Package cohere adapts the Cohere API to the aiprovider capability clients
// over plain HTTP: chat, embeddings, rerank and transcription.
package cohere

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// state is what the adapter keeps in aiprovider.ProviderState between turns.
// Cohere wants the tool plan of an assistant turn back with its tool calls.
type state struct {
	ToolPlan string `json:"tool_plan"`
}

// options is the "cohere" object of the profile's provider_options. It names
// the sampling knobs a profile may set. Anything else is refused, so a profile
// cannot override the model or the messages.
type options struct {
	Temperature      *float64 `json:"temperature"`
	P                *float64 `json:"p"`
	K                *int     `json:"k"`
	MaxTokens        *int     `json:"max_tokens"`
	Seed             *int     `json:"seed"`
	StopSequences    []string `json:"stop_sequences"`
	FrequencyPenalty *float64 `json:"frequency_penalty"`
	PresencePenalty  *float64 `json:"presence_penalty"`
	SafetyMode       string   `json:"safety_mode"`
}

// parseOptions reads the "cohere" object of provider options; absent options
// are the zero value.
func parseOptions(raw json.RawMessage) (options, error) {
	var opts options

	if len(bytes.TrimSpace(raw)) == 0 {
		return opts, nil
	}

	var sections map[string]json.RawMessage
	if err := json.Unmarshal(raw, &sections); err != nil {
		return opts, aiprovider.InvalidRequest(fmt.Errorf("cohere: provider options: %w", err))
	}

	section := bytes.TrimSpace(sections[providerName])
	if len(section) == 0 {
		return opts, nil
	}

	dec := json.NewDecoder(bytes.NewReader(section))
	dec.DisallowUnknownFields()

	if err := dec.Decode(&opts); err != nil {
		return options{}, aiprovider.InvalidRequest(fmt.Errorf("cohere: provider options: %w", err))
	}

	return opts, nil
}

// safetyModes are the values Cohere accepts for safety_mode.
var safetyModes = map[string]bool{"CONTEXTUAL": true, "STRICT": true, "OFF": true}

// buildRequest converts one Hub request into a chat request.
func buildRequest(model string, req aiprovider.LLMRequest, providerOptions json.RawMessage) (*chatRequest, error) {
	if len(req.Messages) == 0 {
		return nil, aiprovider.InvalidRequest(errors.New("cohere: messages are empty"))
	}

	opts, err := parseOptions(providerOptions)
	if err != nil {
		return nil, err
	}

	msgs, err := messages(req)
	if err != nil {
		return nil, err
	}

	out := &chatRequest{
		Model:            model,
		Messages:         msgs,
		MaxTokens:        opts.MaxTokens,
		StopSequences:    opts.StopSequences,
		Temperature:      opts.Temperature,
		Seed:             opts.Seed,
		FrequencyPenalty: opts.FrequencyPenalty,
		PresencePenalty:  opts.PresencePenalty,
		K:                opts.K,
		P:                opts.P,
	}

	if opts.SafetyMode != "" {
		if !safetyModes[opts.SafetyMode] {
			return nil, aiprovider.InvalidRequest(fmt.Errorf("cohere: provider options: safety_mode %q", opts.SafetyMode))
		}

		out.SafetyMode = opts.SafetyMode
	}

	if out.Tools, err = tools(req.Tools); err != nil {
		return nil, err
	}

	if len(req.ResponseSchema) > 0 {
		schema, err := object(req.ResponseSchema)
		if err != nil {
			return nil, aiprovider.InvalidRequest(fmt.Errorf("cohere: response schema: %w", err))
		}

		out.ResponseFormat = &responseFormat{Type: "json_object", JSONSchema: schema}
	}

	return out, nil
}

func messages(req aiprovider.LLMRequest) ([]chatMessage, error) {
	out := make([]chatMessage, 0, len(req.Messages)+1)

	if req.Instructions != "" {
		out = append(out, chatMessage{Role: "system", Content: &req.Instructions})
	}

	for _, m := range req.Messages {
		converted, err := message(m)
		if err != nil {
			return nil, err
		}

		out = append(out, converted...)
	}

	return out, nil
}

// message converts one Hub message. A message that carries several tool results
// becomes one Cohere tool message per result.
func message(m aiprovider.Message) ([]chatMessage, error) {
	switch {
	case len(m.ToolResults) > 0:
		return toolResults(m.ToolResults), nil
	case m.Role == aiprovider.RoleTool:
		return nil, aiprovider.InvalidRequest(errors.New("cohere: a tool message needs tool results"))
	case len(m.ToolCalls) > 0:
		return toolCallMessage(m)
	case m.Role == aiprovider.RoleAssistant:
		return []chatMessage{{Role: "assistant", Content: ptr(m.Text())}}, nil
	default:
		return []chatMessage{{Role: "user", Content: ptr(m.Text())}}, nil
	}
}

func toolResults(results []aiprovider.ToolResult) []chatMessage {
	out := make([]chatMessage, 0, len(results))

	for _, r := range results {
		output := string(r.Output)
		if output == "" {
			output = "{}"
		}

		out = append(out, chatMessage{Role: "tool", ToolCallID: r.ID, Content: &output})
	}

	return out
}

func toolCallMessage(m aiprovider.Message) ([]chatMessage, error) {
	calls := make([]toolCall, 0, len(m.ToolCalls))

	for _, tc := range m.ToolCalls {
		args := string(tc.Args)
		if args == "" {
			args = "{}"
		}

		if !json.Valid([]byte(args)) {
			return nil, aiprovider.InvalidRequest(fmt.Errorf("cohere: arguments of tool call %q are not JSON", tc.Name))
		}

		calls = append(calls, toolCall{ID: tc.ID, Type: "function", Function: toolFunction{Name: tc.Name, Arguments: args}})
	}

	a := chatMessage{Role: "assistant", ToolCalls: calls, ToolPlan: toolPlanOf(m.State)}

	if text := m.Text(); text != "" {
		a.Content = &text
	}

	return []chatMessage{a}, nil
}

// toolPlanOf returns the tool plan this adapter stored; state of another
// provider is ignored.
func toolPlanOf(s *aiprovider.ProviderState) string {
	if s == nil || s.Provider != providerName {
		return ""
	}

	var st state
	if json.Unmarshal(s.Data, &st) != nil {
		return ""
	}

	return st.ToolPlan
}

func tools(in []aiprovider.Tool) ([]tool, error) {
	if len(in) == 0 {
		return nil, nil
	}

	out := make([]tool, 0, len(in))

	for _, t := range in {
		params := map[string]any{"type": "object", "properties": make(map[string]any)}

		if len(t.Parameters) > 0 {
			p, err := object(t.Parameters)
			if err != nil {
				return nil, aiprovider.InvalidRequest(fmt.Errorf("cohere: parameters of tool %q: %w", t.Name, err))
			}

			params = p
		}

		out = append(out, tool{Type: "function", Function: toolDef{Name: t.Name, Description: t.Description, Parameters: params}})
	}

	return out, nil
}

// object decodes a JSON object; any other JSON value is an error.
func object(raw json.RawMessage) (map[string]any, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return nil, errors.New("not a JSON object")
	}

	return m, nil
}

func ptr[T any](v T) *T { return &v }
