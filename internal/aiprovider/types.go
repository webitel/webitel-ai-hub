// Package aiprovider is the vendor port of the on-box Hub runtime.
//
// An adapter turns one Hub request into one vendor call and the answer back
// into a Hub type. Adapters register one constructor per capability in
// package registry; the runtime resolves a bound client per call.
// Retry, fallback, tracing and usage recording belong to the runtime.
package aiprovider

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// Tier is the vendor API surface. It mirrors ai_connection.channel.
type Tier string

const (
	TierConsumer   Tier = "consumer"
	TierEnterprise Tier = "enterprise"
)

// Descriptor identifies the vendor surface an adapter covers.
type Descriptor struct {
	Provider string
	Tier     Tier
}

// Endpoint is the vendor target for one call. The runtime fills it from the
// connection and the profile. Mode, limits, price class and profile id stay
// outside.
type Endpoint struct {
	// EffectiveModel is the vendor model id. For Azure it is the deployment name.
	EffectiveModel string
	// BaseURL is empty for the vendor default host.
	BaseURL string
	// Region is validated by the adapter constructor.
	Region string
	// Project is the cloud project of an enterprise connection (Vertex AI).
	// Empty for vendors that do not scope calls to a project.
	Project string
	// ZeroRetention mirrors ai_connection.zero_retention. The adapter sends
	// store=false and does not enable stateful vendor features (background
	// mode, stored conversations, explicit caching).
	ZeroRetention   bool
	Params          json.RawMessage // profile config.params only; limits stay in the runtime
	ProviderOptions json.RawMessage // profile provider_options; the runtime merges call overrides
}

// Role is the author of a chat turn.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// PartType is the kind of one message part. Image, audio and file parts are
// added here without changing Message.
type PartType int

const (
	PartText PartType = iota
)

// Part is one piece of message content.
type Part struct {
	Type PartType
	Text string
}

// ProviderState is an opaque blob an adapter returns and expects back on the
// next turn (OpenAI reasoning items, Gemini thought signatures). An adapter
// ignores state whose Provider is not its own, for example after a fallback
// to another vendor.
type ProviderState struct {
	Provider string
	Data     json.RawMessage
}

// Message is one chat turn.
type Message struct {
	Role        Role
	Parts       []Part
	ToolCalls   []ToolCall
	ToolResults []ToolResult
	State       *ProviderState
}

// Text joins the text parts of the message.
func (m Message) Text() string {
	var b strings.Builder

	for _, p := range m.Parts {
		if p.Type == PartText {
			b.WriteString(p.Text)
		}
	}

	return b.String()
}

// Tool is a function schema the model may call.
type Tool struct {
	Name        string
	Description string
	Parameters  json.RawMessage // JSON Schema
}

// ToolCall is a normalized model function call.
type ToolCall struct {
	ID   string
	Name string
	Args json.RawMessage
}

// ToolResult is the host answer to a ToolCall.
type ToolResult struct {
	ID     string
	Name   string
	Output json.RawMessage
	// Scheduling is an opaque live-session hint. Empty means the vendor default.
	Scheduling string
}

// Meta is vendor-side identity of one response, for telemetry and support.
type Meta struct {
	// ResponseModel is the model that actually answered.
	ResponseModel string
	ResponseID    string
	// RequestID is the vendor request id to quote in a support ticket.
	RequestID string
}

// MetaProvider is implemented by every unary response type.
type MetaProvider interface {
	ResponseMeta() Meta
}

// ---- LLM ----

// FinishReason is why the model stopped.
type FinishReason int

const (
	FinishUnspecified FinishReason = iota
	FinishStop
	FinishToolCalls
	FinishLength
	FinishContentFilter
)

// LLMRequest is the input for LLMClient.Generate and LLMClient.Stream.
type LLMRequest struct {
	Instructions string
	Messages     []Message
	Tools        []Tool
	// ResponseSchema is a JSON Schema for structured output. Empty means free text.
	ResponseSchema json.RawMessage
}

// LLMResponse is one assistant turn. Message carries State for the next request.
type LLMResponse struct {
	Message      Message
	FinishReason FinishReason
	Meta         Meta
}

// ResponseMeta implements MetaProvider.
func (r LLMResponse) ResponseMeta() Meta { return r.Meta }

// LLMEventType classifies a streamed LLM event.
type LLMEventType int

const (
	LLMEventUnspecified LLMEventType = iota
	LLMEventTextDelta
	LLMEventToolCall
	LLMEventCompleted
)

// LLMEvent is one frame of a streamed LLM answer.
type LLMEvent struct {
	Type     LLMEventType
	Text     string       // LLMEventTextDelta
	ToolCall *ToolCall    // LLMEventToolCall
	Response *LLMResponse // LLMEventCompleted
	Usage    *TokenUsage  // LLMEventCompleted
}

// ---- Embed ----

// EmbedInputType is the role of the texts in one Embed call.
// EmbedInputTypeUnspecified leaves the vendor default. An adapter maps it onto
// the vendor wire: Cohere input_type, Gemini taskType or a text prefix.
type EmbedInputType int

const (
	EmbedInputTypeUnspecified EmbedInputType = iota
	EmbedInputTypeSearchQuery
	EmbedInputTypeSearchDocument
	EmbedInputTypeClassification
	EmbedInputTypeClustering
)

// EmbedRequest is the input for EmbedClient.Embed.
type EmbedRequest struct {
	Inputs    []string
	InputType EmbedInputType
	// Dimensions is ai_profile.embedding_dimensions. Zero keeps the vendor default.
	Dimensions int
}

// EmbedResponse is the output of EmbedClient.Embed.
type EmbedResponse struct {
	Vectors []Embedding
	Meta    Meta
}

// ResponseMeta implements MetaProvider.
func (r EmbedResponse) ResponseMeta() Meta { return r.Meta }

// Embedding is one vector from an embedding call.
type Embedding struct {
	Index  int
	Vector []float32
}

// ---- Rerank ----

// Document is one rerank candidate. The query stays on RerankRequest.Query.
type Document struct {
	ID   string
	Text string
}

// RerankRequest is the input for RerankClient.Rerank.
type RerankRequest struct {
	Query     string
	Documents []Document
}

// RerankResponse is the output of RerankClient.Rerank.
type RerankResponse struct {
	Hits []RankHit
	Meta Meta
}

// ResponseMeta implements MetaProvider.
func (r RerankResponse) ResponseMeta() Meta { return r.Meta }

// RankHit is one reranked document.
type RankHit struct {
	Index int
	ID    string
	Score float64
}

// ---- Transcribe ----

// TranscribeRequest is one finished recording to transcribe. For live audio use
// STTClient.
type TranscribeRequest struct {
	// Audio is the recording. The adapter reads it once and does not close it.
	Audio io.Reader
	// MIME is the container or codec of Audio, for example "audio/wav". It
	// carries no parameters.
	MIME string
	// Language is a BCP 47 tag such as "uk" or "en-US". Empty lets the vendor
	// detect it; a vendor that cannot detect it rejects the call.
	Language string
}

var (
	mimePattern     = regexp.MustCompile(`^audio/[A-Za-z0-9][A-Za-z0-9.+-]*$`)
	languagePattern = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8}){0,3}$`)
)

// Validate checks what every adapter needs before it touches the audio. A
// language reaches vendor prompts, so only a language tag may pass.
func (r TranscribeRequest) Validate() error {
	switch {
	case r.Audio == nil:
		return InvalidRequest(errors.New("transcribe: audio is missing"))
	case !mimePattern.MatchString(r.MIME):
		return InvalidRequest(fmt.Errorf("transcribe: %q is not an audio MIME type without parameters", r.MIME))
	case r.Language != "" && !languagePattern.MatchString(r.Language):
		return InvalidRequest(errors.New("transcribe: language is not a language tag"))
	}

	return nil
}

// TranscribeResponse is the transcript of one recording. Text is empty when the
// recording holds no speech.
type TranscribeResponse struct {
	Text string
	Meta Meta
}

// ResponseMeta implements MetaProvider.
func (r TranscribeResponse) ResponseMeta() Meta { return r.Meta }

// ---- TTS / STT / Realtime ----

// TTSRequest is the text to speak. Voice and sample rate stay in Endpoint.Params.
type TTSRequest struct {
	Text string
}

// STTConfig is the listen setup that is not already on the profile.
type STTConfig struct {
	InputRateHz uint32
}

// RealtimeConfig is the live-session setup that is not already on the profile.
// A zero rate means the caller did not set one.
type RealtimeConfig struct {
	Instructions string
	Tools        []Tool
	StartMessage string
	InputRateHz  uint32
	OutputRateHz uint32
}

// EventType classifies a session event.
// EventUnspecified is the zero value. An adapter maps a vendor frame onto one
// of the other values.
type EventType int

const (
	EventUnspecified EventType = iota
	EventAudioOut
	EventTranscriptPartial
	EventTranscriptFinal
	EventToolCall
	EventTurnComplete
	EventInterrupted
	// EventUsage carries Event.Usage: the increment since the previous
	// EventUsage of this session, not a running total.
	EventUsage
)

// Event is one normalized frame from an STT or realtime session.
type Event struct {
	Type  EventType
	Audio []byte
	Text  string
	// Role is who spoke a transcript event: RoleUser for the caller,
	// RoleAssistant for the model. Empty for every other event type.
	Role     Role
	ToolCall *ToolCall
	Usage    Usage // EventUsage only: STTUsage or RealtimeUsage
}

// Usage is implemented by every usage type of this package.
type Usage interface {
	isUsage()
}
