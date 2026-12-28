package aiprovider

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Params are the provider-neutral settings of a profile with the overrides of
// one call. An adapter maps the ones its capability has; a set one wins over the
// same setting in provider options.
type Params struct {
	Temperature     *float64 `json:"temperature"`
	MaxOutputTokens *int32   `json:"max_output_tokens"` //nolint:tagliatelle // names of the ai/v1 contract
	Voice           string   `json:"voice"`
	// Language is a BCP 47 tag.
	Language string `json:"language"`
	// Speech detection of a realtime session, in milliseconds.
	PrefixPaddingMs   *int32 `json:"prefix_padding_ms"`   //nolint:tagliatelle // names of the ai/v1 contract
	SilenceDurationMs *int32 `json:"silence_duration_ms"` //nolint:tagliatelle // names of the ai/v1 contract
	// AllowInterruption lets the person interrupt the model of a realtime
	// session. Unset means the default of the vendor, which allows it.
	AllowInterruption *bool `json:"allow_interruption"` //nolint:tagliatelle // names of the ai/v1 contract
}

// DecodeParams reads Endpoint.Params. Absent params are the zero value.
func (e Endpoint) DecodeParams() (Params, error) {
	var p Params

	if len(bytes.TrimSpace(e.Params)) == 0 {
		return p, nil
	}

	if err := json.Unmarshal(e.Params, &p); err != nil {
		return Params{}, InvalidRequest(fmt.Errorf("params: %w", err))
	}

	return p, nil
}
