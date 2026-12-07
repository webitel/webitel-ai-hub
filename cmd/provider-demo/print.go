package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// formatDemoErr keeps the sentinel text but appends wrapped causes so Live
// setup failures are not just "provider request failed".
func formatDemoErr(err error) string {
	if err == nil {
		return ""
	}

	var parts []string

	for e := err; e != nil; e = errors.Unwrap(e) {
		msg := strings.TrimSpace(e.Error())
		if msg == "" {
			continue
		}

		if len(parts) == 0 || parts[len(parts)-1] != msg {
			parts = append(parts, msg)
		}
	}

	return strings.Join(parts, ": ")
}

func printLLM(w io.Writer, text string, calls []aiprovider.ToolCall, usage aiprovider.TokenUsage) {
	text = strings.TrimSpace(text)
	if text == "" && len(calls) == 0 {
		fmt.Fprintln(w, "(empty response)")
	}

	if text != "" {
		fmt.Fprintln(w, text)
	}

	printToolCalls(w, calls)
	printTokenUsage(w, usage)
}

func printToolCalls(w io.Writer, calls []aiprovider.ToolCall) {
	for _, call := range calls {
		fmt.Fprintf(w, "tool_call id=%s name=%s args=%s\n", call.ID, call.Name, string(call.Args))
	}
}

func printTokenUsage(w io.Writer, usage aiprovider.TokenUsage) {
	fmt.Fprintf(w, "\n# usage in=%d out=%d prompt=%d response=%d thinking=%d cache_read=%d cache_write=%d\n",
		usage.UnitsIn(), usage.UnitsOut(),
		usage.PromptTokens, usage.ResponseTokens, usage.ThinkingTokens,
		usage.CachedReadTokens, usage.CacheWriteTokens)
}

func printRerank(w io.Writer, resp aiprovider.RerankResponse, usage aiprovider.RerankUsage) {
	for _, hit := range resp.Hits {
		fmt.Fprintf(w, "rank index=%d id=%s score=%.6f\n", hit.Index, hit.ID, hit.Score)
	}

	fmt.Fprintf(w, "\n# usage pairs=%d\n", usage.Pairs)
}

func printRealtimeUsage(w io.Writer, usage aiprovider.RealtimeUsage) {
	fmt.Fprintln(w)
	fmt.Fprint(w, formatRealtimeUsage(usage))
}

func formatRealtimeUsage(usage aiprovider.RealtimeUsage) string {
	return fmt.Sprintf(
		"usage\n"+
			"  prompt_tokens:     %d\n"+
			"  response_tokens:   %d\n"+
			"  thinking_tokens:   %d\n"+
			"  cached_read:       %d\n"+
			"  thoughts_outside:  %t\n"+
			"  audio_in_tokens:   %d\n"+
			"  audio_out_tokens:  %d\n"+
			"  tool_use_prompt:   %d\n"+
			"  audio_in_ms:       %d\n"+
			"  audio_out_ms:      %d\n"+
			"  session_ms:        %d",
		usage.PromptTokens,
		usage.ResponseTokens,
		usage.ThinkingTokens,
		usage.CachedReadTokens,
		usage.ThoughtsOutsideResponse,
		usage.AudioInTokens,
		usage.AudioOutTokens,
		usage.ToolUsePromptTokens,
		usage.AudioInMs,
		usage.AudioOutMs,
		usage.SessionMs,
	)
}

// formatUsageDelta is a one-line view of one usage increment (or a running total).
func formatUsageDelta(u aiprovider.RealtimeUsage) string {
	return fmt.Sprintf("prompt=%d response=%d thinking=%d cached=%d audio_in_tok=%d audio_out_tok=%d tool_use=%d audio_in_ms=%d audio_out_ms=%d session_ms=%d",
		u.PromptTokens, u.ResponseTokens, u.ThinkingTokens, u.CachedReadTokens,
		u.AudioInTokens, u.AudioOutTokens, u.ToolUsePromptTokens,
		u.AudioInMs, u.AudioOutMs, u.SessionMs)
}

// formatUsageLine is the per-event usage line: the increment and the running total.
func formatUsageLine(delta, total aiprovider.RealtimeUsage) string {
	return fmt.Sprintf("%s | total: %s", formatUsageDelta(delta), formatUsageDelta(total))
}

func eventLabel(t aiprovider.EventType) string {
	switch t {
	case aiprovider.EventUnspecified:
		return "unspecified"
	case aiprovider.EventAudioOut:
		return "audio_out"
	case aiprovider.EventTranscriptPartial:
		return "transcript_partial"
	case aiprovider.EventTranscriptFinal:
		return "transcript_final"
	case aiprovider.EventToolCall:
		return "tool_call"
	case aiprovider.EventTurnComplete:
		return "turn_complete"
	case aiprovider.EventInterrupted:
		return "interrupted"
	case aiprovider.EventUsage:
		return "usage"
	default:
		return fmt.Sprintf("event_%d", int(t))
	}
}
