package aiprovider

import (
	"encoding/json"
	"strings"
)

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
	// PartUnspecified is the zero value. An adapter rejects it.
	PartUnspecified PartType = iota
	PartText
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
			_, _ = b.WriteString(p.Text) // strings.Builder never returns an error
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
	// Scheduling is when the model of a realtime session reacts to the result.
	Scheduling ToolScheduling
}

// ToolResultText is a result for a model that can't get it as an answer to its call.
// It is only data: what to do with it is up to the instructions and the description
// of the tool, which belong to the caller.
func ToolResultText(name string, args, output json.RawMessage) (string, error) {
	text, err := json.Marshal(struct {
		Function  string          `json:"function"`
		Arguments json.RawMessage `json:"arguments,omitempty"`
		Result    json.RawMessage `json:"result,omitempty"`
	}{name, args, output})

	return string(text), err
}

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
