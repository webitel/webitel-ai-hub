package gemini

import (
	"encoding/json"
	"testing"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestUsageTapSeesTheWireUsageBeforeMapping(t *testing.T) {
	t.Parallel()

	var got []json.RawMessage

	ctx := WithUsageTap(t.Context(), func(raw json.RawMessage) { got = append(got, raw) })

	f := newFakeLive()

	s, err := rtClient(f).Open(ctx, aiprovider.RealtimeConfig{})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = s.Close() })

	f.incoming <- &genai.LiveServerMessage{UsageMetadata: &genai.UsageMetadata{PromptTokenCount: 10, ResponseTokenCount: 4}}

	if ev := recv(t, s); ev.Type != aiprovider.EventUsage {
		t.Fatalf("event = %+v", ev)
	}

	if len(got) != 1 {
		t.Fatalf("tap saw %d frames", len(got))
	}

	var m map[string]float64
	if err := json.Unmarshal(got[0], &m); err != nil {
		t.Fatal(err)
	}

	if m["promptTokenCount"] != 10 || m["responseTokenCount"] != 4 {
		t.Fatalf("raw = %s", got[0])
	}
}
