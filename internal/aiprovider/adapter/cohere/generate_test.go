package cohere

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

const textReply = `{"id":"c1","finish_reason":"COMPLETE","message":{"role":"assistant","content":[{"type":"text","text":"Hello"},{"type":"text","text":" there"}]},` +
	`"usage":{"billed_units":{"input_tokens":10,"output_tokens":4},"tokens":{"input_tokens":50,"output_tokens":6},"cached_tokens":3}}`

const toolReply = `{"id":"c2","finish_reason":"TOOL_CALL","message":{"role":"assistant","tool_plan":"I will look it up.",` +
	`"tool_calls":[{"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{\"q\":\"x\"}"}}]},` +
	`"usage":{"billed_units":{"input_tokens":20,"output_tokens":9}}}`

func userText(s string) aiprovider.Message {
	return aiprovider.Message{Role: aiprovider.RoleUser, Parts: []aiprovider.Part{{Type: aiprovider.PartText, Text: s}}}
}

func llmFor(t *testing.T, v *vendor, ep aiprovider.Endpoint) aiprovider.LLMClient {
	t.Helper()

	if ep.ModelName == "" {
		ep.ModelName = "command-a-03-2025"
	}

	return resolve(t, v, (*registry.Registry).LLM, aiprovider.TierConsumer, ep)
}

func TestGenerate_TextRoundTrip(t *testing.T) {
	t.Parallel()

	v := newVendor(t, jsonReply(200, textReply))
	llm := llmFor(t, v, aiprovider.Endpoint{})

	resp, usage, err := llm.Generate(context.Background(), aiprovider.LLMRequest{
		Instructions: "be brief",
		Messages: []aiprovider.Message{
			userText("hi"),
			{Role: aiprovider.RoleAssistant, Parts: []aiprovider.Part{{Type: aiprovider.PartText, Text: "hello"}}},
			userText("again"),
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	if got := resp.Message.Text(); got != "Hello there" || resp.Message.Role != aiprovider.RoleAssistant {
		t.Errorf("message = %q (%s)", got, resp.Message.Role)
	}

	if resp.FinishReason != aiprovider.FinishStop {
		t.Errorf("finish = %v, want stop", resp.FinishReason)
	}

	if resp.Meta.ResponseID != "c1" || resp.Meta.ResponseModel != "command-a-03-2025" {
		t.Errorf("meta = %+v", resp.Meta)
	}

	// Billed units, not the raw token counts, are what the ledger needs.
	want := aiprovider.TokenUsage{PromptTokens: 10, ResponseTokens: 4, CachedReadTokens: 3}
	if usage != want {
		t.Errorf("usage = %+v, want %+v", usage, want)
	}

	body := v.body(0)
	if body["model"] != "command-a-03-2025" {
		t.Errorf("model = %v", body["model"])
	}

	wantMsgs := []any{
		map[string]any{"role": "system", "content": "be brief"},
		map[string]any{"role": "user", "content": "hi"},
		map[string]any{"role": "assistant", "content": "hello"},
		map[string]any{"role": "user", "content": "again"},
	}
	if !reflect.DeepEqual(body["messages"], wantMsgs) {
		t.Errorf("messages = %v, want %v", body["messages"], wantMsgs)
	}

	if _, streaming := body["stream"]; streaming && body["stream"] != false {
		t.Errorf("a unary call must not stream: %v", body["stream"])
	}

	if v.paths[0] != "/v2/chat" || v.authHdrs[0] != "Bearer secret-key" {
		t.Errorf("path %q auth %q", v.paths[0], v.authHdrs[0])
	}
}

func TestGenerate_UsageFallsBackToTokenCountsWhenNotBilled(t *testing.T) {
	t.Parallel()

	v := newVendor(t, jsonReply(200, `{"id":"c","finish_reason":"COMPLETE","message":{"role":"assistant","content":[{"type":"text","text":"x"}]},"usage":{"tokens":{"input_tokens":7,"output_tokens":2}}}`))

	_, usage, err := llmFor(t, v, aiprovider.Endpoint{}).Generate(context.Background(), aiprovider.LLMRequest{Messages: []aiprovider.Message{userText("hi")}})
	if err != nil {
		t.Fatal(err)
	}

	if usage.PromptTokens != 7 || usage.ResponseTokens != 2 {
		t.Errorf("usage = %+v, want 7 in, 2 out", usage)
	}
}

func TestGenerate_ProviderOptionsReachTheWire(t *testing.T) {
	t.Parallel()

	v := newVendor(t, jsonReply(200, textReply))
	llm := llmFor(t, v, aiprovider.Endpoint{ProviderOptions: json.RawMessage(
		`{"cohere":{"temperature":0.2,"p":0.9,"k":40,"max_tokens":100,"seed":7,"stop_sequences":["END"],` +
			`"frequency_penalty":0.1,"presence_penalty":0.2,"safety_mode":"STRICT"},"gemini":{"temperature":2}}`,
	)})

	if _, _, err := llm.Generate(context.Background(), aiprovider.LLMRequest{Messages: []aiprovider.Message{userText("hi")}}); err != nil {
		t.Fatal(err)
	}

	body := v.body(0)
	want := map[string]any{
		"temperature": 0.2, "p": 0.9, "k": float64(40), "max_tokens": float64(100), "seed": float64(7),
		"stop_sequences": []any{"END"}, "frequency_penalty": 0.1, "presence_penalty": 0.2, "safety_mode": "STRICT",
	}

	for k, w := range want {
		if !reflect.DeepEqual(body[k], w) {
			t.Errorf("%s = %v, want %v", k, body[k], w)
		}
	}
}

func TestGenerate_BadProviderOptionsAreInvalidRequests(t *testing.T) {
	t.Parallel()

	for name, raw := range map[string]string{
		"unknown field":   `{"cohere":{"top_q":1}}`,
		"model override":  `{"cohere":{"model":"other"}}`,
		"wrong type":      `{"cohere":{"temperature":"hot"}}`,
		"not an object":   `[1]`,
		"bad safety mode": `{"cohere":{"safety_mode":"LAX"}}`,
	} {
		ep := aiprovider.Endpoint{ModelName: "m", ProviderOptions: json.RawMessage(raw)}

		_, err := Consumer(&http.Client{}).LLM(ep, aiprovider.NewCredential(aiprovider.CredentialAPIKey, "k"))
		if !errors.Is(err, aiprovider.ErrInvalidRequest) {
			t.Errorf("%s: err = %v, want ErrInvalidRequest", name, err)
		}
	}
}

func TestGenerate_ToolsAndSchemaReachTheWire(t *testing.T) {
	t.Parallel()

	v := newVendor(t, jsonReply(200, textReply))
	llm := llmFor(t, v, aiprovider.Endpoint{})

	_, _, err := llm.Generate(context.Background(), aiprovider.LLMRequest{
		Messages: []aiprovider.Message{userText("hi")},
		Tools: []aiprovider.Tool{
			{Name: "lookup", Description: "find a thing", Parameters: json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}},"required":["q"]}`)},
			{Name: "ping"},
		},
		ResponseSchema: json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}}}`),
	})
	if err != nil {
		t.Fatal(err)
	}

	body := v.body(0)

	wantTools := []any{
		map[string]any{"type": "function", "function": map[string]any{
			"name": "lookup", "description": "find a thing",
			"parameters": map[string]any{"type": "object", "properties": map[string]any{"q": map[string]any{"type": "string"}}, "required": []any{"q"}},
		}},
		map[string]any{"type": "function", "function": map[string]any{
			"name": "ping", "parameters": map[string]any{"type": "object", "properties": map[string]any{}},
		}},
	}
	if !reflect.DeepEqual(body["tools"], wantTools) {
		t.Errorf("tools = %v\nwant %v", body["tools"], wantTools)
	}

	wantFormat := map[string]any{"type": "json_object", "json_schema": map[string]any{"type": "object", "properties": map[string]any{"ok": map[string]any{"type": "boolean"}}}}
	if !reflect.DeepEqual(body["response_format"], wantFormat) {
		t.Errorf("response_format = %v, want %v", body["response_format"], wantFormat)
	}
}

func TestGenerate_ToolCallTurnReplaysWithToolPlan(t *testing.T) {
	t.Parallel()

	replies := []string{toolReply, textReply}
	n := 0
	v := newVendor(t, func(w http.ResponseWriter, p string, b map[string]any) {
		jsonReply(200, replies[n])(w, p, b)
		n++
	})
	llm := llmFor(t, v, aiprovider.Endpoint{})

	history := make([]aiprovider.Message, 0, 3)
	history = append(history, userText("find x"))

	first, usage, err := llm.Generate(context.Background(), aiprovider.LLMRequest{Messages: history})
	if err != nil {
		t.Fatal(err)
	}

	if first.FinishReason != aiprovider.FinishToolCalls {
		t.Errorf("finish = %v, want tool calls", first.FinishReason)
	}

	if len(first.Message.ToolCalls) != 1 {
		t.Fatalf("tool calls = %+v", first.Message.ToolCalls)
	}

	tc := first.Message.ToolCalls[0]
	if tc.ID != "call_1" || tc.Name != "lookup" || string(tc.Args) != `{"q":"x"}` {
		t.Errorf("tool call = %+v", tc)
	}

	if usage.PromptTokens != 20 || usage.ResponseTokens != 9 {
		t.Errorf("usage = %+v", usage)
	}

	if first.Message.State == nil || first.Message.State.Provider != "cohere" {
		t.Fatalf("state = %+v, want cohere state", first.Message.State)
	}

	history = append(history, first.Message, aiprovider.Message{
		Role:        aiprovider.RoleTool,
		ToolResults: []aiprovider.ToolResult{{ID: "call_1", Name: "lookup", Output: json.RawMessage(`{"found":true}`)}},
	})

	second, _, err := llm.Generate(context.Background(), aiprovider.LLMRequest{Messages: history})
	if err != nil {
		t.Fatal(err)
	}

	if second.Message.Text() != "Hello there" {
		t.Errorf("second answer = %q", second.Message.Text())
	}

	wantMsgs := []any{
		map[string]any{"role": "user", "content": "find x"},
		map[string]any{
			"role": "assistant", "tool_plan": "I will look it up.",
			"tool_calls": []any{map[string]any{"id": "call_1", "type": "function", "function": map[string]any{"name": "lookup", "arguments": `{"q":"x"}`}}},
		},
		map[string]any{"role": "tool", "tool_call_id": "call_1", "content": `{"found":true}`},
	}
	if got := v.body(1)["messages"]; !reflect.DeepEqual(got, wantMsgs) {
		t.Errorf("replayed messages = %v\nwant %v", got, wantMsgs)
	}
}

func TestGenerate_SeveralToolResultsBecomeSeveralToolMessages(t *testing.T) {
	t.Parallel()

	v := newVendor(t, jsonReply(200, textReply))
	llm := llmFor(t, v, aiprovider.Endpoint{})

	_, _, err := llm.Generate(context.Background(), aiprovider.LLMRequest{Messages: []aiprovider.Message{
		userText("go"),
		{Role: aiprovider.RoleAssistant, ToolCalls: []aiprovider.ToolCall{{ID: "a", Name: "f"}, {ID: "b", Name: "g", Args: json.RawMessage(`{"n":1}`)}}},
		{Role: aiprovider.RoleTool, ToolResults: []aiprovider.ToolResult{
			{ID: "a", Name: "f", Output: json.RawMessage(`"fine"`)},
			{ID: "b", Name: "g"},
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}

	msgs, _ := v.body(0)["messages"].([]any)
	if len(msgs) != 4 {
		t.Fatalf("messages = %v, want user, assistant and two tool messages", msgs)
	}

	assistant, _ := msgs[1].(map[string]any)
	calls, _ := assistant["tool_calls"].([]any)

	first, _ := calls[0].(map[string]any)["function"].(map[string]any)
	if first["arguments"] != "{}" {
		t.Errorf("a call without args must send {}, got %v", first["arguments"])
	}

	if tool, _ := msgs[3].(map[string]any); tool["tool_call_id"] != "b" || tool["content"] != "{}" {
		t.Errorf("a result without output must send {}, got %v", tool)
	}
}

func TestGenerate_FinishReasons(t *testing.T) {
	t.Parallel()

	reply := func(reason string) string {
		return `{"id":"c","finish_reason":"` + reason + `","message":{"role":"assistant","content":[{"type":"text","text":"x"}]}}`
	}

	tests := []struct {
		reason string
		finish aiprovider.FinishReason
		err    error
	}{
		{"COMPLETE", aiprovider.FinishStop, nil},
		{"STOP_SEQUENCE", aiprovider.FinishStop, nil},
		{"MAX_TOKENS", aiprovider.FinishLength, nil},
		{"ERROR", 0, aiprovider.ErrFailed},
		{"TIMEOUT", 0, aiprovider.ErrTimeout},
	}

	for _, tt := range tests {
		v := newVendor(t, jsonReply(200, reply(tt.reason)))

		resp, _, err := llmFor(t, v, aiprovider.Endpoint{}).Generate(context.Background(), aiprovider.LLMRequest{Messages: []aiprovider.Message{userText("hi")}})

		switch {
		case tt.err != nil && !errors.Is(err, tt.err):
			t.Errorf("%s: err = %v, want %v", tt.reason, err, tt.err)
		case tt.err == nil && (err != nil || resp.FinishReason != tt.finish):
			t.Errorf("%s: finish = %v, err = %v, want %v", tt.reason, resp.FinishReason, err, tt.finish)
		}
	}
}

// The reasoning count comes in tokens, and the reasoning is inside the output:
// a live reply of 39 reasoning tokens and the text "OK" billed 40 output tokens.
func TestGenerate_ReasoningTokensAreThinkingInsideTheOutput(t *testing.T) {
	t.Parallel()

	reply := `{"id":"c3","finish_reason":"COMPLETE","message":{"role":"assistant","content":[` +
		`{"type":"thinking","thinking":"one word"},{"type":"text","text":"OK"}]},` +
		`"usage":{"billed_units":{"input_tokens":12,"output_tokens":40},"tokens":{"input_tokens":37,"output_tokens":44,"reasoning_tokens":39},"cached_tokens":0}}`

	llm := llmFor(t, newVendor(t, jsonReply(200, reply)), aiprovider.Endpoint{})

	_, usage, err := llm.Generate(context.Background(), aiprovider.LLMRequest{Messages: []aiprovider.Message{userText("hi")}})
	if err != nil {
		t.Fatal(err)
	}

	want := aiprovider.TokenUsage{PromptTokens: 12, ResponseTokens: 40, ThinkingTokens: 39}
	if usage != want {
		t.Errorf("usage = %+v, want %+v", usage, want)
	}

	if usage.UnitsOut() != 40 {
		t.Errorf("UnitsOut = %d, want 40: thinking must not be added again", usage.UnitsOut())
	}
}

func TestGenerate_ThinkingIsNotPartOfTheAnswer(t *testing.T) {
	t.Parallel()

	v := newVendor(t, jsonReply(200, `{"id":"c","finish_reason":"COMPLETE","message":{"role":"assistant","content":[{"type":"thinking","thinking":"hmm"},{"type":"text","text":"answer"}]}}`))

	resp, _, err := llmFor(t, v, aiprovider.Endpoint{}).Generate(context.Background(), aiprovider.LLMRequest{Messages: []aiprovider.Message{userText("hi")}})
	if err != nil {
		t.Fatal(err)
	}

	if resp.Message.Text() != "answer" || len(resp.Message.Parts) != 1 {
		t.Errorf("message = %+v, want the answer only", resp.Message)
	}
}

func TestGenerate_RejectsBadRequestsBeforeTheNetwork(t *testing.T) {
	t.Parallel()

	v := newVendor(t, jsonReply(200, textReply))
	llm := llmFor(t, v, aiprovider.Endpoint{})

	for name, req := range map[string]aiprovider.LLMRequest{
		"no messages":     {},
		"tool role alone": {Messages: []aiprovider.Message{{Role: aiprovider.RoleTool}}},
		"tool schema is not an object": {
			Messages: []aiprovider.Message{userText("x")},
			Tools:    []aiprovider.Tool{{Name: "f", Parameters: json.RawMessage(`[1]`)}},
		},
		"response schema is not an object": {
			Messages:       []aiprovider.Message{userText("x")},
			ResponseSchema: json.RawMessage(`"text"`),
		},
		"tool call args are not json": {
			Messages: []aiprovider.Message{userText("x"), {Role: aiprovider.RoleAssistant, ToolCalls: []aiprovider.ToolCall{{ID: "a", Name: "f", Args: json.RawMessage(`{oops`)}}}},
		},
	} {
		if _, _, err := llm.Generate(context.Background(), req); !errors.Is(err, aiprovider.ErrInvalidRequest) {
			t.Errorf("%s: err = %v, want ErrInvalidRequest", name, err)
		}
	}

	if v.calls() != 0 {
		t.Errorf("vendor calls = %d, want 0", v.calls())
	}
}

func TestGenerate_VendorAnswerThatBreaksTheContractIsAFailure(t *testing.T) {
	t.Parallel()

	for name, reply := range map[string]string{
		"no message":             `{"id":"c","finish_reason":"COMPLETE"}`,
		"tool args not json":     `{"id":"c","finish_reason":"TOOL_CALL","message":{"role":"assistant","tool_calls":[{"id":"a","type":"function","function":{"name":"f","arguments":"{oops"}}]}}`,
		"tool call without name": `{"id":"c","finish_reason":"TOOL_CALL","message":{"role":"assistant","tool_calls":[{"id":"a","type":"function","function":{"arguments":"{}"}}]}}`,
	} {
		v := newVendor(t, jsonReply(200, reply))

		_, _, err := llmFor(t, v, aiprovider.Endpoint{}).Generate(context.Background(), aiprovider.LLMRequest{Messages: []aiprovider.Message{userText("hi")}})
		if !errors.Is(err, aiprovider.ErrFailed) {
			t.Errorf("%s: err = %v, want ErrFailed", name, err)
		}
	}
}

func TestGenerate_VendorErrorsKeepTheirClass(t *testing.T) {
	t.Parallel()

	tests := []struct {
		status int
		body   string
		want   error
	}{
		{429, `{"message":"limit"}`, aiprovider.ErrQuotaExceeded},
		{401, `{"message":"invalid api token"}`, aiprovider.ErrAuthFailed},
		{400, `{"message":"too many tokens: total number of tokens in the prompt exceeded the limit of 4096"}`, aiprovider.ErrContextLength},
		{498, `{"message":"blocked"}`, aiprovider.ErrContentFiltered},
	}

	for _, tt := range tests {
		v := newVendor(t, jsonReply(tt.status, tt.body))

		_, _, err := llmFor(t, v, aiprovider.Endpoint{}).Generate(context.Background(), aiprovider.LLMRequest{Messages: []aiprovider.Message{userText("hi")}})
		if !errors.Is(err, tt.want) {
			t.Errorf("status %d: err = %v, want %v", tt.status, err, tt.want)
		}
	}
}

// Cohere reports TOOL_CALL for a tool turn. If a COMPLETE answer still carries
// tool calls, the caller must see them as a tool turn, or it would drop them.
func TestGenerate_ToolCallsWinOverCompleteFinish(t *testing.T) {
	t.Parallel()

	v := newVendor(t, jsonReply(200, `{"id":"c","finish_reason":"COMPLETE","message":{"role":"assistant",`+
		`"tool_calls":[{"id":"a","type":"function","function":{"name":"f","arguments":"{}"}}]}}`))

	resp, _, err := llmFor(t, v, aiprovider.Endpoint{}).Generate(context.Background(), aiprovider.LLMRequest{Messages: []aiprovider.Message{userText("hi")}})
	if err != nil {
		t.Fatal(err)
	}

	if resp.FinishReason != aiprovider.FinishToolCalls || len(resp.Message.ToolCalls) != 1 {
		t.Errorf("finish = %v, calls = %d, want a tool turn", resp.FinishReason, len(resp.Message.ToolCalls))
	}
}

// State written by another provider is not ours: it must not reach the wire.
func TestGenerate_IgnoresStateOfAnotherProvider(t *testing.T) {
	t.Parallel()

	v := newVendor(t, jsonReply(200, textReply))

	_, _, err := llmFor(t, v, aiprovider.Endpoint{}).Generate(context.Background(), aiprovider.LLMRequest{Messages: []aiprovider.Message{
		userText("go"),
		{
			Role:      aiprovider.RoleAssistant,
			ToolCalls: []aiprovider.ToolCall{{ID: "a", Name: "f"}},
			State:     &aiprovider.ProviderState{Provider: "gemini", Data: json.RawMessage(`{"tool_plan":"not ours"}`)},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}

	msgs, _ := v.body(0)["messages"].([]any)
	assistant, _ := msgs[1].(map[string]any)

	if _, has := assistant["tool_plan"]; has {
		t.Errorf("assistant message = %v, want no tool_plan", assistant)
	}
}

func TestGenerate_ParamsWinOverProviderOptions(t *testing.T) {
	t.Parallel()

	v := newVendor(t, jsonReply(200, textReply))
	llm := llmFor(t, v, aiprovider.Endpoint{
		Params:          json.RawMessage(`{"temperature":0,"max_output_tokens":50}`),
		ProviderOptions: json.RawMessage(`{"cohere":{"temperature":1,"max_tokens":10,"k":3}}`),
	})

	if _, _, err := llm.Generate(t.Context(), aiprovider.LLMRequest{Messages: []aiprovider.Message{userText("hi")}}); err != nil {
		t.Fatal(err)
	}

	body := v.body(0)
	if body["temperature"] != 0.0 || body["max_tokens"] != 50.0 || body["k"] != 3.0 {
		t.Errorf("body = %v", body)
	}
}
