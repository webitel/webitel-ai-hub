package aiprovider_test

import (
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestMessageTextJoinsTextParts(t *testing.T) {
	t.Parallel()

	m := aiprovider.Message{
		Role: aiprovider.RoleAssistant,
		Parts: []aiprovider.Part{
			{Type: aiprovider.PartText, Text: "hel"},
			{Type: aiprovider.PartText, Text: "lo"},
		},
	}

	if got := m.Text(); got != "hello" {
		t.Fatalf("Text = %q", got)
	}

	if got := (aiprovider.Message{}).Text(); got != "" {
		t.Fatalf("empty Text = %q", got)
	}
}
