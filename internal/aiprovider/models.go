package aiprovider

// CapabilityType is what a model is for. The set and the names follow
// CapabilityType in webitel.ai.v1.
type CapabilityType string

const (
	CapabilityTypeLLM       CapabilityType = "llm"
	CapabilityTypeTTS       CapabilityType = "tts"
	CapabilityTypeSTT       CapabilityType = "stt"
	CapabilityTypeEmbedding CapabilityType = "embedding"
	CapabilityTypeRealtime  CapabilityType = "realtime"
	CapabilityTypeReranker  CapabilityType = "reranker"
)

// Model is one model the vendor offers to a credential.
type Model struct {
	// Name is the vendor model id, usable as Endpoint.ModelName.
	Name        string
	DisplayName string
	// Types is derived from Operations. Empty means the vendor does not say, not
	// that the model can do nothing.
	Types []CapabilityType
	// Operations are the vendor's own names of what the model supports.
	Operations []string
	// InputTokenLimit and OutputTokenLimit are 0 when the vendor does not report them.
	InputTokenLimit  int
	OutputTokenLimit int
	Deprecated       bool
}
