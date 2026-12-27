package gemini

import (
	"encoding/json"
	"errors"
	"testing"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestBuildRequest_MapsConversation(t *testing.T) {
	t.Parallel()

	req := aiprovider.LLMRequest{
		Instructions: "be brief",
		Messages: []aiprovider.Message{
			{Role: aiprovider.RoleUser, Parts: []aiprovider.Part{{Type: aiprovider.PartText, Text: "weather?"}}},
			{Role: aiprovider.RoleAssistant, ToolCalls: []aiprovider.ToolCall{{ID: "c1", Name: "weather", Args: json.RawMessage(`{"city":"Kyiv"}`)}}},
			{Role: aiprovider.RoleTool, ToolResults: []aiprovider.ToolResult{{ID: "c1", Name: "weather", Output: json.RawMessage(`{"temp":3}`)}}},
		},
		Tools: []aiprovider.Tool{{Name: "weather", Description: "d", Parameters: json.RawMessage(`{"type":"object"}`)}},
	}

	cfg := &genai.GenerateContentConfig{}

	contents, err := buildRequest(req, cfg)
	if err != nil {
		t.Fatal(err)
	}

	if len(contents) != 3 {
		t.Fatalf("contents = %d, want 3", len(contents))
	}

	if contents[0].Role != "user" || contents[0].Parts[0].Text != "weather?" {
		t.Errorf("user turn = %+v", contents[0])
	}

	call := contents[1].Parts[0].FunctionCall
	if contents[1].Role != "model" || call == nil || call.Name != "weather" || call.Args["city"] != "Kyiv" {
		t.Errorf("model turn = %+v", contents[1])
	}

	resp := contents[2].Parts[0].FunctionResponse
	if contents[2].Role != "user" || resp == nil || resp.Response["temp"] != float64(3) {
		t.Errorf("tool turn = %+v", contents[2])
	}

	if cfg.SystemInstruction == nil || cfg.SystemInstruction.Parts[0].Text != "be brief" {
		t.Errorf("system = %+v", cfg.SystemInstruction)
	}

	if len(cfg.Tools) != 1 || cfg.Tools[0].FunctionDeclarations[0].Name != "weather" {
		t.Errorf("tools = %+v", cfg.Tools)
	}
}

func TestBuildRequest_ToolOutputThatIsNotAnObjectIsWrapped(t *testing.T) {
	t.Parallel()

	req := aiprovider.LLMRequest{Messages: []aiprovider.Message{
		{Role: aiprovider.RoleTool, ToolResults: []aiprovider.ToolResult{{Name: "n", Output: json.RawMessage(`"ok"`)}}},
	}}

	contents, err := buildRequest(req, &genai.GenerateContentConfig{})
	if err != nil {
		t.Fatal(err)
	}

	if got := contents[0].Parts[0].FunctionResponse.Response["result"]; got != "ok" {
		t.Errorf("wrapped result = %v", got)
	}
}

func TestBuildRequest_StructuredOutput(t *testing.T) {
	t.Parallel()

	req := aiprovider.LLMRequest{
		Messages:       []aiprovider.Message{{Role: aiprovider.RoleUser, Parts: []aiprovider.Part{{Type: aiprovider.PartText, Text: "x"}}}},
		ResponseSchema: json.RawMessage(`{"type":"object"}`),
	}

	cfg := &genai.GenerateContentConfig{}

	_, err := buildRequest(req, cfg)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.ResponseMIMEType != "application/json" || cfg.ResponseJsonSchema == nil {
		t.Errorf("cfg = %+v", cfg)
	}
}

func TestBuildRequest_ProviderOptionsFillConfig(t *testing.T) {
	t.Parallel()

	opts := json.RawMessage(`{"gemini":{"maxOutputTokens":64,"thinkingConfig":{"thinkingBudget":0}},"openai":{"x":1}}`)

	cfg, err := configFromOptions(opts)
	if err != nil {
		t.Fatal(err)
	}

	_, err = buildRequest(aiprovider.LLMRequest{
		Messages: []aiprovider.Message{{Role: aiprovider.RoleUser, Parts: []aiprovider.Part{{Type: aiprovider.PartText, Text: "x"}}}},
	}, cfg)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.MaxOutputTokens != 64 || cfg.ThinkingConfig == nil || *cfg.ThinkingConfig.ThinkingBudget != 0 {
		t.Errorf("cfg = %+v", cfg)
	}
}

func TestBuildRequest_RejectsEmptyAndBadOptions(t *testing.T) {
	t.Parallel()

	if _, err := buildRequest(aiprovider.LLMRequest{}, &genai.GenerateContentConfig{}); err == nil {
		t.Error("empty messages must fail")
	}

	if _, err := configFromOptions(json.RawMessage(`{"gemini":`)); err == nil {
		t.Error("bad provider options must fail")
	}
}

func TestThoughtSignatureRoundTripsThroughState(t *testing.T) {
	t.Parallel()

	resp := &genai.GenerateContentResponse{Candidates: []*genai.Candidate{{
		FinishReason: genai.FinishReasonStop,
		Content: &genai.Content{Parts: []*genai.Part{
			{FunctionCall: &genai.FunctionCall{ID: "c1", Name: "f", Args: map[string]any{"a": 1.0}}, ThoughtSignature: []byte("sig")},
		}},
	}}}

	out, _, err := parseResponse(resp)
	if err != nil {
		t.Fatal(err)
	}

	if out.Message.State == nil || out.Message.State.Provider != providerName {
		t.Fatalf("state = %+v", out.Message.State)
	}

	contents, err := buildRequest(aiprovider.LLMRequest{Messages: []aiprovider.Message{out.Message}}, &genai.GenerateContentConfig{})
	if err != nil {
		t.Fatal(err)
	}

	if got := string(contents[0].Parts[0].ThoughtSignature); got != "sig" {
		t.Errorf("signature = %q", got)
	}
}

func TestStateFromAnotherProviderIsIgnored(t *testing.T) {
	t.Parallel()

	msg := aiprovider.Message{
		Role:      aiprovider.RoleAssistant,
		ToolCalls: []aiprovider.ToolCall{{ID: "c", Name: "f"}},
		State:     &aiprovider.ProviderState{Provider: "openai", Data: json.RawMessage(`{"signatures":["eA=="]}`)},
	}

	contents, err := buildRequest(aiprovider.LLMRequest{Messages: []aiprovider.Message{msg}}, &genai.GenerateContentConfig{})
	if err != nil {
		t.Fatal(err)
	}

	if len(contents[0].Parts[0].ThoughtSignature) != 0 {
		t.Error("foreign state leaked into the request")
	}
}

func TestParseResponse_TextUsageFinishMeta(t *testing.T) {
	t.Parallel()

	resp := &genai.GenerateContentResponse{
		ResponseID:   "r1",
		ModelVersion: "gemini-x",
		Candidates: []*genai.Candidate{{
			FinishReason: genai.FinishReasonMaxTokens,
			Content:      &genai.Content{Parts: []*genai.Part{{Text: "he"}, {Text: "llo"}, {Text: "hidden", Thought: true}}},
		}},
		UsageMetadata: &genai.GenerateContentResponseUsageMetadata{
			PromptTokenCount: 10, CandidatesTokenCount: 5, ThoughtsTokenCount: 2, CachedContentTokenCount: 4,
		},
	}

	out, usage, err := parseResponse(resp)
	if err != nil {
		t.Fatal(err)
	}

	if out.Message.Text() != "hello" || out.Message.Role != aiprovider.RoleAssistant {
		t.Errorf("message = %+v", out.Message)
	}

	if out.FinishReason != aiprovider.FinishLength {
		t.Errorf("finish = %v", out.FinishReason)
	}

	if out.Meta.ResponseID != "r1" || out.Meta.ResponseModel != "gemini-x" {
		t.Errorf("meta = %+v", out.Meta)
	}

	if usage.PromptTokens != 10 || usage.ResponseTokens != 5 || usage.ThinkingTokens != 2 || usage.CachedReadTokens != 4 || !usage.ThoughtsOutsideResponse {
		t.Errorf("usage = %+v", usage)
	}
}

func TestParseResponse_FinishReasons(t *testing.T) {
	t.Parallel()

	toolCall := &genai.Part{FunctionCall: &genai.FunctionCall{Name: "f"}}

	cases := []struct {
		name   string
		reason genai.FinishReason
		parts  []*genai.Part
		want   aiprovider.FinishReason
	}{
		{"stop", genai.FinishReasonStop, []*genai.Part{{Text: "a"}}, aiprovider.FinishStop},
		{"tool", genai.FinishReasonStop, []*genai.Part{toolCall}, aiprovider.FinishToolCalls},
		{"safety", genai.FinishReasonSafety, nil, aiprovider.FinishContentFilter},
		{"prohibited", genai.FinishReasonProhibitedContent, nil, aiprovider.FinishContentFilter},
	}

	for _, tc := range cases {
		out, _, err := parseResponse(&genai.GenerateContentResponse{Candidates: []*genai.Candidate{{
			FinishReason: tc.reason, Content: &genai.Content{Parts: tc.parts},
		}}})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}

		if out.FinishReason != tc.want {
			t.Errorf("%s: finish = %v, want %v", tc.name, out.FinishReason, tc.want)
		}
	}
}

func TestParseResponse_NoCandidatesIsAnError(t *testing.T) {
	t.Parallel()

	if _, _, err := parseResponse(&genai.GenerateContentResponse{}); err == nil {
		t.Error("response without candidates must be an error")
	}
}

func TestMessageToContent_RejectsAnUnspecifiedPart(t *testing.T) {
	t.Parallel()

	_, err := messageToContent(aiprovider.Message{Role: aiprovider.RoleUser, Parts: []aiprovider.Part{{Text: "x"}}})
	if !errors.Is(err, aiprovider.ErrInvalidRequest) {
		t.Errorf("err = %v, want ErrInvalidRequest", err)
	}
}
