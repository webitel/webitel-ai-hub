package aiprovider_test

import (
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestTokenUsageUnitsOut(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		u    aiprovider.TokenUsage
		want int64
	}{
		{
			name: "openai_style_thinking_inside_response",
			u: aiprovider.TokenUsage{
				BaseTokenUsage: aiprovider.BaseTokenUsage{
					ResponseTokens:          100,
					ThinkingTokens:          40,
					ThoughtsOutsideResponse: false,
				},
			},
			want: 100,
		},
		{
			name: "gemini_style_thinking_outside_response",
			u: aiprovider.TokenUsage{
				BaseTokenUsage: aiprovider.BaseTokenUsage{
					ResponseTokens:          4,
					ThinkingTokens:          7,
					ThoughtsOutsideResponse: true,
				},
			},
			want: 11,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := tt.u.UnitsOut(); got != tt.want {
				t.Fatalf("UnitsOut() = %d, want %d", got, tt.want)
			}

			if tt.u.UnitsIn() != tt.u.PromptTokens {
				t.Fatalf("UnitsIn() = %d, want PromptTokens %d", tt.u.UnitsIn(), tt.u.PromptTokens)
			}
		})
	}
}

func TestEveryUsageTypeFitsAnEvent(t *testing.T) {
	t.Parallel()

	usages := []aiprovider.Usage{
		aiprovider.TokenUsage{},
		aiprovider.RealtimeUsage{},
		aiprovider.EmbedUsage{},
		aiprovider.RerankUsage{},
		aiprovider.TTSUsage{},
		aiprovider.STTUsage{AudioInMs: 10},
	}

	ev := aiprovider.Event{Type: aiprovider.EventUsage, Usage: usages[len(usages)-1]}

	stt, ok := ev.Usage.(aiprovider.STTUsage)
	if !ok || stt.AudioInMs != 10 {
		t.Fatalf("usage = %#v", ev.Usage)
	}
}
