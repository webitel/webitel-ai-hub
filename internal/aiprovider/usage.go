package aiprovider

import "time"

// TokenUsage is consumption counted in tokens: one unary LLM or Transcribe
// call, or the token part of a realtime session. Zero means omitted or reported
// zero. A vendor that bills audio time and reports nothing leaves a Transcribe
// usage zero; the runtime meters the duration of the recording it supplied.
// Mapping rules: usage.md.
type TokenUsage struct {
	// PromptTokens is the full processed input after vendor mapping (§5.3 / usage.md).
	PromptTokens int64
	// ResponseTokens is the vendor top-level output/completion count.
	ResponseTokens int64
	// ThinkingTokens is reasoning/thoughts; relation to ResponseTokens via ThoughtsOutsideResponse.
	ThinkingTokens int64
	// CachedReadTokens is prompt-cache hit/read (not write).
	CachedReadTokens int64
	// CacheWriteTokens is prompt-cache creation/write.
	CacheWriteTokens int64
	// ThoughtsOutsideResponse means ThinkingTokens are outside ResponseTokens (see usage.md).
	ThoughtsOutsideResponse bool
}

// UnitsIn returns PromptTokens (full mapped input).
func (u TokenUsage) UnitsIn() int64 { return u.PromptTokens }

// UnitsOut returns billed output tokens. When ThoughtsOutsideResponse is set,
// ThinkingTokens are added to ResponseTokens.
func (u TokenUsage) UnitsOut() int64 {
	if u.ThoughtsOutsideResponse {
		return u.ResponseTokens + u.ThinkingTokens
	}

	return u.ResponseTokens
}

// RealtimeUsage is session totals after Close. Tool payloads are Events, not fields.
type RealtimeUsage struct {
	Tokens TokenUsage

	// AudioIn is adapter-measured input audio duration.
	AudioIn time.Duration
	// AudioOut is adapter-measured output audio duration.
	AudioOut time.Duration
	// Session is wall time from Open to Close.
	Session time.Duration
	// AudioInTokens is vendor-reported input audio tokens.
	AudioInTokens int64
	// AudioOutTokens is vendor-reported output audio tokens.
	AudioOutTokens int64
	// ToolUsePromptTokens is tokens of tool results re-fed to the model (not call count/payloads).
	ToolUsePromptTokens int64
}

// EmbedUsage is consumption for one Embed call.
type EmbedUsage struct {
	// Tokens is input tokens when the vendor reports them.
	Tokens int64
	// Chunks is the number of embedded inputs in the request.
	Chunks int64
}

// RerankUsage is consumption for one Rerank call.
type RerankUsage struct {
	// SearchUnits is the vendor's billed rerank unit. Cohere bills one unit per
	// query with up to 100 documents.
	SearchUnits int64
}

// TTSUsage is consumption after Speech EOF.
type TTSUsage struct {
	// Characters is billed character count when reported.
	Characters int64
	// AudioOut is synthesized audio duration.
	AudioOut time.Duration
}

// STTUsage is consumption after STT session Close.
type STTUsage struct {
	// AudioIn is input audio duration.
	AudioIn time.Duration
}

// Usage is implemented by every usage type of this package.
type Usage interface {
	isUsage()
}
