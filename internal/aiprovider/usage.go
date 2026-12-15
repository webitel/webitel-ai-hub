package aiprovider

// BaseTokenUsage holds token counters shared by unary LLM and realtime sessions.
// Zero means omitted or reported zero. Mapping rules: usage.md.
type BaseTokenUsage struct {
	// PromptTokens is the full processed input after vendor mapping (§5.3 / usage.md).
	PromptTokens int64
	// ResponseTokens is the vendor top-level output/completion count.
	ResponseTokens int64
	// ThinkingTokens is reasoning/thoughts; relation to ResponseTokens via ThoughtsOutsideResponse.
	ThinkingTokens int64
	// CachedReadTokens is prompt-cache hit/read (not write).
	CachedReadTokens int64
	// ThoughtsOutsideResponse means ThinkingTokens are outside ResponseTokens (see usage.md).
	ThoughtsOutsideResponse bool
}

// TokenUsage is consumption for one unary LLM Generate call.
type TokenUsage struct {
	BaseTokenUsage

	// CacheWriteTokens is prompt-cache creation/write for this call.
	CacheWriteTokens int64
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
	BaseTokenUsage

	// AudioInMs is adapter-measured input audio duration in milliseconds.
	AudioInMs int64
	// AudioOutMs is adapter-measured output audio duration in milliseconds.
	AudioOutMs int64
	// SessionMs is wall time from Open to Close in milliseconds.
	SessionMs int64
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
	// AudioOutMs is synthesized audio duration in milliseconds.
	AudioOutMs int64
}

// STTUsage is consumption after STT session Close.
type STTUsage struct {
	// AudioInMs is input audio duration in milliseconds.
	AudioInMs int64
}

// TranscribeUsage is consumption for one Transcribe call: the tokens the vendor
// reports. A vendor that bills audio time and reports nothing leaves it zero;
// the runtime meters the duration of the recording it supplied.
type TranscribeUsage struct {
	BaseTokenUsage
}

// Usage is implemented by every usage type of this package.
type Usage interface {
	isUsage()
}
