package gemini

import (
	"bytes"
	"encoding/json"
	"fmt"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// The option structs name what a profile may set in the "gemini" object of
// provider_options, one per call surface. Any other key is refused. The SDK
// config types also carry HTTPOptions (base URL and headers), tools,
// instructions and cached content, so provider options are never decoded into
// them directly. See docs/provider-options.md.

// generateOptions are the options of Generate and Stream.
//
//nolint:tagliatelle // keys follow the Gemini REST API
type generateOptions struct {
	Temperature      *float32               `json:"temperature"`
	TopP             *float32               `json:"topP"`
	TopK             *float32               `json:"topK"`
	MaxOutputTokens  int32                  `json:"maxOutputTokens"`
	Seed             *int32                 `json:"seed"`
	StopSequences    []string               `json:"stopSequences"`
	PresencePenalty  *float32               `json:"presencePenalty"`
	FrequencyPenalty *float32               `json:"frequencyPenalty"`
	SafetySettings   []*genai.SafetySetting `json:"safetySettings"`
	ThinkingConfig   *genai.ThinkingConfig  `json:"thinkingConfig"`
}

// ttsOptions are the options of Synthesize. Voice and language come from the
// profile params, and the adapter sets the response modality.
type ttsOptions struct {
	Temperature *float32 `json:"temperature"`
	Seed        *int32   `json:"seed"`
}

// liveOptions are the options of a realtime session.
//
//nolint:tagliatelle // keys follow the Gemini REST API
type liveOptions struct {
	Temperature              *float32                              `json:"temperature"`
	TopP                     *float32                              `json:"topP"`
	TopK                     *float32                              `json:"topK"`
	MaxOutputTokens          int32                                 `json:"maxOutputTokens"`
	Seed                     *int32                                `json:"seed"`
	ThinkingConfig           *genai.ThinkingConfig                 `json:"thinkingConfig"`
	ResponseModalities       []genai.Modality                      `json:"responseModalities"`
	SpeechConfig             *genai.SpeechConfig                   `json:"speechConfig"`
	RealtimeInputConfig      *genai.RealtimeInputConfig            `json:"realtimeInputConfig"`
	ContextWindowCompression *genai.ContextWindowCompressionConfig `json:"contextWindowCompression"`
}

// embedOptions are the options of Embed: none. Task type and dimensions come
// from the request. The SDK drops autoTruncate=false (omitempty), so the key
// could not turn truncation off.
type embedOptions struct{}

// decodeOptions reads the "gemini" object of provider options into opts and
// refuses keys opts does not name. Absent options leave opts unchanged.
func decodeOptions(raw json.RawMessage, opts any) error {
	section, err := section(raw)
	if err != nil || len(section) == 0 {
		return err
	}

	dec := json.NewDecoder(bytes.NewReader(section))
	dec.DisallowUnknownFields()

	if err := dec.Decode(opts); err != nil {
		return aiprovider.InvalidRequest(fmt.Errorf("gemini: provider options: %w", err))
	}

	return nil
}
