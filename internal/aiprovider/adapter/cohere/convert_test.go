package cohere

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestParseOptions_NotAnObjectIsInvalid(t *testing.T) {
	t.Parallel()

	for _, raw := range []string{`"text"`, `[1]`, `{bad`, `42`} {
		if err := parseOptions(json.RawMessage(raw), &options{}); !errors.Is(err, aiprovider.ErrInvalidRequest) {
			t.Errorf("options %s: err = %v, want ErrInvalidRequest", raw, err)
		}
	}
}

func TestParseOptions_AbsentOptionsAreTheZeroValue(t *testing.T) {
	t.Parallel()

	for _, raw := range []string{``, `  `, `{}`, `{"gemini":{"temperature":2}}`} {
		var opts options

		err := parseOptions(json.RawMessage(raw), &opts)
		if err != nil || opts.Temperature != nil || opts.SafetyMode != "" {
			t.Errorf("options %q: opts = %+v, err = %v, want the zero value", raw, opts, err)
		}
	}
}

func TestMessage_RejectsAnUnspecifiedPart(t *testing.T) {
	t.Parallel()

	_, err := message(aiprovider.Message{Role: aiprovider.RoleUser, Parts: []aiprovider.Part{{Text: "x"}}})
	if !errors.Is(err, aiprovider.ErrInvalidRequest) {
		t.Errorf("err = %v, want ErrInvalidRequest", err)
	}
}

func TestToolCallMessage_ArgumentsMustBeJSON(t *testing.T) {
	t.Parallel()

	m := aiprovider.Message{Role: aiprovider.RoleAssistant, ToolCalls: []aiprovider.ToolCall{{ID: "c1", Name: "find", Args: json.RawMessage("{bad")}}}

	if _, err := toolCallMessage(m); !errors.Is(err, aiprovider.ErrInvalidRequest) {
		t.Errorf("err = %v, want ErrInvalidRequest", err)
	}
}

func TestToolCallMessage_EmptyArgsAndForeignPlan(t *testing.T) {
	t.Parallel()

	m := aiprovider.Message{
		Role:      aiprovider.RoleAssistant,
		ToolCalls: []aiprovider.ToolCall{{ID: "c1", Name: "find"}},
		State:     &aiprovider.ProviderState{Provider: providerName, Data: []byte("not json")},
	}

	out, err := toolCallMessage(m)
	if err != nil {
		t.Fatal(err)
	}

	if got := out[0].ToolCalls[0].Function.Arguments; got != "{}" {
		t.Errorf("arguments = %q, want {} for none", got)
	}

	if out[0].ToolPlan != "" {
		t.Errorf("tool plan = %q, want none from unreadable state", out[0].ToolPlan)
	}
}

func TestToolCallMessage_KeepsTheTextBesideTheCalls(t *testing.T) {
	t.Parallel()

	m := aiprovider.Message{
		Role:      aiprovider.RoleAssistant,
		Parts:     []aiprovider.Part{{Type: aiprovider.PartText, Text: "let me look"}},
		ToolCalls: []aiprovider.ToolCall{{ID: "c1", Name: "find", Args: json.RawMessage(`{"q":1}`)}},
	}

	out, err := toolCallMessage(m)
	if err != nil {
		t.Fatal(err)
	}

	if out[0].Content == nil || *out[0].Content != "let me look" || len(out[0].ToolCalls) != 1 {
		t.Errorf("message = %+v, want the text and one call", out[0])
	}
}
