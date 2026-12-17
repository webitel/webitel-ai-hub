package aiprovider

// CapabilityType is what a model is for.
type CapabilityType string

const (
	CapabilityTypeLLM       CapabilityType = "llm"
	CapabilityTypeEmbedding CapabilityType = "embedding"
	CapabilityTypeReranker  CapabilityType = "reranker"
	CapabilityTypeRealtime  CapabilityType = "realtime"
)

// ModelInfo is one model the vendor offers to a credential.
type ModelInfo struct {
	// ID is the vendor model id, usable as Endpoint.EffectiveModel.
	ID          string `json:"id"`
	DisplayName string `json:"display_name,omitempty"`
	// Types is derived from Operations. Empty means the vendor does not say, not
	// that the model can do nothing.
	Types []CapabilityType `json:"types,omitempty"`
	// Operations are the vendor's own names of what the model supports.
	Operations []string `json:"operations,omitempty"`
	// InputTokenLimit and OutputTokenLimit are 0 when the vendor does not report them.
	InputTokenLimit  int  `json:"input_token_limit,omitempty"`
	OutputTokenLimit int  `json:"output_token_limit,omitempty"`
	Deprecated       bool `json:"deprecated,omitempty"`
}
