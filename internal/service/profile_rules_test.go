package service

import (
	"testing"

	"google.golang.org/grpc/codes"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/webitel-ai-hub/internal/model"
)

func TestValidateSettingsParams(t *testing.T) {
	const typeReranker = 6

	tests := []struct {
		name  string
		typ   int16
		param string
		value any
		want  codes.Code
	}{
		{"temperature", model.TypeLLM, "temperature", 0.0, codes.OK},
		{"negative temperature", model.TypeLLM, "temperature", -0.1, codes.InvalidArgument},
		{"temperature as text", model.TypeLLM, "temperature", "0.5", codes.InvalidArgument},
		{"no output tokens", model.TypeLLM, "max_output_tokens", 0.0, codes.InvalidArgument},
		{"too many output tokens", model.TypeLLM, "max_output_tokens", 1e12, codes.InvalidArgument},
		{"voice", model.TypeTTS, "voice", "Kore", codes.OK},
		{"empty voice", model.TypeTTS, "voice", "", codes.InvalidArgument},
		{"temperature of speech", model.TypeTTS, "temperature", 0.5, codes.InvalidArgument},
		{"no padding", model.TypeRealtime, "prefix_padding_ms", 0.0, codes.OK},
		{"interruption", model.TypeRealtime, "allow_interruption", false, codes.OK},
		{"interruption as number", model.TypeRealtime, "allow_interruption", 1.0, codes.InvalidArgument},
		{"type without parameters", typeReranker, "temperature", 0.5, codes.InvalidArgument},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateSettings(&model.Profile{
				Type:   tt.typ,
				Config: &model.ProfileConfig{Params: map[string]any{tt.param: tt.value}},
			})
			if got := errors.Code(err); (err == nil) != (tt.want == codes.OK) || (err != nil && got != tt.want) {
				t.Errorf("validateSettings(%s=%v) = %v, want %v", tt.param, tt.value, err, tt.want)
			}
		})
	}
}
