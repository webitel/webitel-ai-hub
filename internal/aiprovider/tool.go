package aiprovider

import "encoding/json"

// Tool is a function schema the model may call.
type Tool struct {
	Name        string
	Description string
	Parameters  json.RawMessage // JSON Schema
	// Background lets the model of a realtime session go on while the function
	// runs. An adapter refuses it for a model that can only wait.
	Background bool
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
	// Scheduling is when the model reacts to the result of a Background tool.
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

// ToolScheduling is when a model reacts to the result of a Background tool.
type ToolScheduling int

const (
	ToolSchedulingUnspecified ToolScheduling = iota // the vendor default
	ToolSchedulingInterrupt
	ToolSchedulingWhenIdle
	ToolSchedulingSilent
)
