package gemini

import (
	"encoding/json"
	"time"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// events turns one server frame into Hub events, in a fixed order: content,
// tool calls, turn end, usage.
func (s *liveSession) events(msg *genai.LiveServerMessage) []aiprovider.Event {
	out := make([]aiprovider.Event, 0, 4)

	// The setup of the first connection is confirmed before the session is opened.
	if msg.SetupComplete != nil {
		return reconnectedEvents(msg.ServerContent)
	}

	if sc := msg.ServerContent; sc != nil {
		out = append(out, s.contentEvents(sc)...)
	}

	if tc := msg.ToolCall; tc != nil {
		for _, fc := range tc.FunctionCalls {
			call := toolCall(fc)
			out = append(out, aiprovider.Event{Type: aiprovider.EventToolCall, ToolCall: &call})
		}
	}

	if msg.ToolCallCancellation != nil && len(msg.ToolCallCancellation.IDs) > 0 {
		// The port has no cancellation event; Interrupted tells the host to drop
		// results of in-flight tools.
		out = append(out, aiprovider.Event{Type: aiprovider.EventInterrupted, Text: "tool_call_canceled"})
	}

	if sc := msg.ServerContent; sc != nil {
		out = append(out, turnEnd(sc)...)
	}

	if msg.UsageMetadata != nil {
		if s.tap != nil {
			if raw, err := json.Marshal(msg.UsageMetadata); err == nil {
				s.tap(raw)
			}
		}

		out = append(out, aiprovider.Event{Type: aiprovider.EventUsage, Usage: s.usageOf(msg.UsageMetadata)})
	}

	return out
}

func (s *liveSession) contentEvents(sc *genai.LiveServerContent) []aiprovider.Event {
	out := make([]aiprovider.Event, 0, 3)

	if sc.ModelTurn != nil {
		for _, p := range sc.ModelTurn.Parts {
			if p.Thought || p.InlineData == nil || len(p.InlineData.Data) == 0 {
				continue
			}

			s.meter.AddOut(p.InlineData.Data)
			out = append(out, aiprovider.Event{Type: aiprovider.EventAudioOut, Audio: p.InlineData.Data})
		}
	}

	// Live sends the caller and the model in separate fields, so the field
	// tells who spoke.
	for _, src := range []struct {
		tr   *genai.Transcription
		role aiprovider.Role
	}{
		{sc.InputTranscription, aiprovider.RoleUser},
		{sc.OutputTranscription, aiprovider.RoleAssistant},
	} {
		if src.tr == nil || src.tr.Text == "" {
			continue
		}

		typ := aiprovider.EventTranscriptPartial
		if src.tr.Finished {
			typ = aiprovider.EventTranscriptFinal
		}

		out = append(out, aiprovider.Event{Type: typ, Role: src.role, Text: src.tr.Text})
	}

	return out
}

func turnEnd(sc *genai.LiveServerContent) []aiprovider.Event {
	switch {
	case sc.Interrupted:
		return []aiprovider.Event{{Type: aiprovider.EventInterrupted}}
	case sc.TurnComplete:
		return []aiprovider.Event{{Type: aiprovider.EventTurnComplete}}
	default:
		return nil
	}
}

// mediaTotals is what our own meter read at the last usage report.
type mediaTotals struct {
	in, out, session time.Duration
}

// usageOf converts one usage report. Live reports tokens per turn and bills
// each turn on the full context, so the token fields are taken as reported:
// subtracting the previous report would drop most of the charge. Audio and
// session durations come from our own running meter, so those are increments.
func (s *liveSession) usageOf(m *genai.UsageMetadata) aiprovider.RealtimeUsage {
	in, out, session := s.meter.Snapshot()
	cur := mediaTotals{in: in, out: out, session: session}

	p := s.prev
	s.prev = cur

	return aiprovider.RealtimeUsage{
		Tokens: aiprovider.TokenUsage{
			PromptTokens:            int64(m.PromptTokenCount),
			ResponseTokens:          int64(m.ResponseTokenCount),
			ThinkingTokens:          int64(m.ThoughtsTokenCount),
			CachedReadTokens:        int64(m.CachedContentTokenCount),
			ThoughtsOutsideResponse: true,
		},
		AudioIn:             cur.in - p.in,
		AudioOut:            cur.out - p.out,
		Session:             cur.session - p.session,
		AudioInTokens:       audioTokens(m.PromptTokensDetails),
		AudioOutTokens:      audioTokens(m.ResponseTokensDetails),
		ToolUsePromptTokens: int64(m.ToolUsePromptTokenCount),
	}
}

func audioTokens(details []*genai.ModalityTokenCount) int64 {
	var total int64

	for _, d := range details {
		if d.Modality == genai.MediaModalityAudio {
			total += int64(d.TokenCount)
		}
	}

	return total
}

func reconnectedEvents(sc *genai.LiveServerContent) []aiprovider.Event {
	out := []aiprovider.Event{{Type: aiprovider.EventReconnected}}

	if sc == nil {
		return out
	}

	if sc.InputTranscription != nil {
		out[0].Text = sc.InputTranscription.Text
	}

	if sc.Interrupted {
		out = append(out, aiprovider.Event{Type: aiprovider.EventInterrupted})
	}

	return out
}
