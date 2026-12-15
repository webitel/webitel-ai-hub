package aiprovider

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
