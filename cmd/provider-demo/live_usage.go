package main

import "github.com/webitel/webitel-ai-hub/internal/aiprovider"

// realtimeUsageOf reads the usage an EventUsage carries.
func realtimeUsageOf(ev aiprovider.Event) (aiprovider.RealtimeUsage, bool) {
	if ev.Type != aiprovider.EventUsage {
		return aiprovider.RealtimeUsage{}, false
	}

	u, ok := ev.Usage.(aiprovider.RealtimeUsage)

	return u, ok
}

// addRealtimeUsage sums two usage increments. A session reports usage as
// EventUsage increments, so the demo adds them up to show session totals.
func addRealtimeUsage(a, b aiprovider.RealtimeUsage) aiprovider.RealtimeUsage {
	return aiprovider.RealtimeUsage{
		BaseTokenUsage: aiprovider.BaseTokenUsage{
			PromptTokens:            a.PromptTokens + b.PromptTokens,
			ResponseTokens:          a.ResponseTokens + b.ResponseTokens,
			ThinkingTokens:          a.ThinkingTokens + b.ThinkingTokens,
			CachedReadTokens:        a.CachedReadTokens + b.CachedReadTokens,
			ThoughtsOutsideResponse: a.ThoughtsOutsideResponse || b.ThoughtsOutsideResponse,
		},
		AudioInMs:           a.AudioInMs + b.AudioInMs,
		AudioOutMs:          a.AudioOutMs + b.AudioOutMs,
		SessionMs:           a.SessionMs + b.SessionMs,
		AudioInTokens:       a.AudioInTokens + b.AudioInTokens,
		AudioOutTokens:      a.AudioOutTokens + b.AudioOutTokens,
		ToolUsePromptTokens: a.ToolUsePromptTokens + b.ToolUsePromptTokens,
	}
}
