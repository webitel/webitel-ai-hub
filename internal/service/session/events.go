package session

import "github.com/webitel/webitel-ai-hub/internal/aiprovider"

// Command is a message of the caller. Exactly one field is set.
type Command struct {
	Tool    *ToolReply
	Timeout *TimeoutReply
	// Err is why the caller can no longer be read.
	Err error
}

// ToolReply is a result of a function call. More of the same call may follow.
type ToolReply struct {
	Result       aiprovider.ToolResult
	WillContinue bool
}

// TimeoutReply is the text a fired timer gives the model, maybe none.
type TimeoutReply struct {
	ID     string
	Output string
}

// Event is a message to the caller. Exactly one field is set.
type Event struct {
	ToolCall   *aiprovider.ToolCall
	Timeout    *Timeout
	Transcript *Transcript
}

// Timeout is one firing of a timer.
type Timeout struct {
	ID   string
	Name string
}

// Transcript is one finished phrase of the person or of the model.
type Transcript struct {
	Role aiprovider.Role
	Text string
}
