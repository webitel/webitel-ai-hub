package cohere

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// The option structs name what a profile may set in the "cohere" object of
// provider_options, one per call. Anything else is refused, so a profile cannot
// override the model or the messages. See docs/provider-options.md.

// options are the options of chat.
type options struct {
	Temperature      *float64  `json:"temperature"`
	P                *float64  `json:"p"`
	K                *int      `json:"k"`
	MaxTokens        *int      `json:"max_tokens"`
	Seed             *int      `json:"seed"`
	StopSequences    []string  `json:"stop_sequences"`
	FrequencyPenalty *float64  `json:"frequency_penalty"`
	PresencePenalty  *float64  `json:"presence_penalty"`
	SafetyMode       string    `json:"safety_mode"`
	Thinking         *thinking `json:"thinking"`
	Priority         *int      `json:"priority"`
}

// thinking controls the reasoning of a reasoning model.
type thinking struct {
	Type        string `json:"type,omitempty"`
	TokenBudget *int   `json:"token_budget,omitempty"`
}

type embedOptions struct {
	Truncate  string `json:"truncate"`
	MaxTokens *int   `json:"max_tokens"`
	Priority  *int   `json:"priority"`
}

type rerankOptions struct {
	MaxTokensPerDoc *int `json:"max_tokens_per_doc"`
	Priority        *int `json:"priority"`
}

// thinkingTypes and truncateModes are the values Cohere accepts.
var (
	thinkingTypes = map[string]bool{"": true, "enabled": true, "disabled": true}
	truncateModes = map[string]bool{"": true, "NONE": true, "START": true, "END": true}
)

// parseOptions reads the "cohere" object of provider options into opts and
// refuses keys opts does not name. Absent options leave opts unchanged.
func parseOptions(raw json.RawMessage, opts any) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}

	var sections map[string]json.RawMessage
	if err := json.Unmarshal(raw, &sections); err != nil {
		return aiprovider.InvalidRequest(fmt.Errorf("cohere: provider options: %w", err))
	}

	section := bytes.TrimSpace(sections[providerName])
	if len(section) == 0 {
		return nil
	}

	dec := json.NewDecoder(bytes.NewReader(section))
	dec.DisallowUnknownFields()

	if err := dec.Decode(opts); err != nil {
		return aiprovider.InvalidRequest(fmt.Errorf("cohere: provider options: %w", err))
	}

	return nil
}

// safetyModes are the values Cohere accepts for safety_mode.
var safetyModes = map[string]bool{"": true, "CONTEXTUAL": true, "STRICT": true, "OFF": true}
