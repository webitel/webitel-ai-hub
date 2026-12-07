package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestFormatDemoErr(t *testing.T) {
	t.Parallel()

	err := aiprovider.Failed(fmt.Errorf("gemini: live setup: thinkingConfig not supported"))

	got := formatDemoErr(err)
	if !strings.Contains(got, "provider request failed") || !strings.Contains(got, "thinkingConfig") {
		t.Fatalf("formatDemoErr = %q", got)
	}
}

func TestFormatRealtimeUsage(t *testing.T) {
	t.Parallel()

	got := formatRealtimeUsage(aiprovider.RealtimeUsage{
		BaseTokenUsage: aiprovider.BaseTokenUsage{
			PromptTokens:            380,
			ResponseTokens:          82,
			ThinkingTokens:          39,
			ThoughtsOutsideResponse: true,
		},
		AudioOutTokens: 82,
	})

	for _, want := range []string{
		"usage",
		"prompt_tokens:     380",
		"response_tokens:   82",
		"thinking_tokens:   39",
		"thoughts_outside:  true",
		"audio_out_tokens:  82",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("formatRealtimeUsage() missing %q in:\n%s", want, got)
		}
	}

	if strings.Contains(got, "{") {
		t.Fatalf("formatRealtimeUsage() still looks like JSON:\n%s", got)
	}
}

func TestFormatUsageDelta(t *testing.T) {
	t.Parallel()

	u := aiprovider.RealtimeUsage{AudioOutTokens: 7, AudioInMs: 20, SessionMs: 900}
	u.PromptTokens = 123

	got := formatUsageDelta(u)

	for _, want := range []string{"prompt=123", "audio_out_tok=7", "audio_in_ms=20", "session_ms=900"} {
		if !strings.Contains(got, want) {
			t.Fatalf("formatUsageDelta() missing %q in %q", want, got)
		}
	}

	if strings.Contains(got, "\n") {
		t.Fatalf("must be one line: %q", got)
	}
}

func TestFormatUsageLine_showsIncrementAndTotal(t *testing.T) {
	t.Parallel()

	delta := aiprovider.RealtimeUsage{}
	delta.PromptTokens = 10

	total := aiprovider.RealtimeUsage{}
	total.PromptTokens = 30

	got := formatUsageLine(delta, total)

	if !strings.Contains(got, "prompt=10") || !strings.Contains(got, "total: prompt=30") {
		t.Fatalf("formatUsageLine() = %q", got)
	}
}
