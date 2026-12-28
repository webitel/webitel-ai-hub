package aiprovider

// AudioFormat describes an audio stream.
type AudioFormat struct {
	// MIME is an IANA media type. "audio/pcm" is 16-bit little-endian mono.
	MIME         string
	SampleRateHz uint32
}

// TTSRequest is the text to speak. Voice and language stay in Endpoint.Params.
type TTSRequest struct {
	Text string
	// Format is the wanted audio; a zero field means the vendor default. An
	// adapter refuses a format the vendor cannot give.
	Format AudioFormat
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

// ToolScheduling is when a model reacts to a function result.
type ToolScheduling int

const (
	ToolSchedulingUnspecified ToolScheduling = iota // the vendor default
	ToolSchedulingInterrupt
	ToolSchedulingWhenIdle
	ToolSchedulingSilent
)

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
	// EventReconnected reports that the adapter replaced the connection to the
	// vendor and the session goes on. Text is the end of the transcript of
	// the person that the vendor will send once more. EventInterrupted follows when
	// the speech of the model was cut.
	EventReconnected
)

// Event is one normalized frame from an STT or realtime session.
type Event struct {
	Type  EventType
	Audio []byte
	// Text of a transcript event is what was added since the previous one of the
	// same speaker. EventTranscriptFinal ends a phrase; a vendor may send none.
	Text string
	// Role is who spoke a transcript event: RoleUser for the caller,
	// RoleAssistant for the model. Empty for every other event type.
	Role     Role
	ToolCall *ToolCall
	Usage    Usage // EventUsage only: STTUsage or RealtimeUsage
}
