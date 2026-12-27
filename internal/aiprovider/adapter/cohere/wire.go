package cohere

import (
	"encoding/json"
	"math"
)

// Wire types of the Cohere v2 API: only the fields this adapter sends or reads.
// Names follow the vendor's JSON.

// ---- chat request ----

type chatRequest struct {
	Model            string          `json:"model"`
	Messages         []chatMessage   `json:"messages"`
	Tools            []tool          `json:"tools,omitempty"`
	ResponseFormat   *responseFormat `json:"response_format,omitempty"`
	Stream           bool            `json:"stream,omitempty"`
	MaxTokens        *int            `json:"max_tokens,omitempty"`
	StopSequences    []string        `json:"stop_sequences,omitempty"`
	Temperature      *float64        `json:"temperature,omitempty"`
	Seed             *int            `json:"seed,omitempty"`
	FrequencyPenalty *float64        `json:"frequency_penalty,omitempty"`
	PresencePenalty  *float64        `json:"presence_penalty,omitempty"`
	K                *int            `json:"k,omitempty"`
	P                *float64        `json:"p,omitempty"`
	SafetyMode       string          `json:"safety_mode,omitempty"`
	Thinking         *thinking       `json:"thinking,omitempty"`
	Priority         *int            `json:"priority,omitempty"`
}

// chatMessage is one message of any role; each role uses its own fields.
type chatMessage struct {
	Role       string     `json:"role"`
	Content    *string    `json:"content,omitempty"`
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
	ToolPlan   string     `json:"tool_plan,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type toolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type,omitempty"`
	Function toolFunction `json:"function"`
}

type toolFunction struct {
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

type tool struct {
	Type     string  `json:"type"`
	Function toolDef `json:"function"`
}

type toolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters"`
}

// responseFormat asks for JSON that follows a schema.
type responseFormat struct {
	Type       string         `json:"type"`
	JSONSchema map[string]any `json:"json_schema,omitempty"`
}

// ---- chat response ----

type chatResponse struct {
	ID           string       `json:"id"`
	FinishReason string       `json:"finish_reason"`
	Message      *respMessage `json:"message"`
	Usage        *usage       `json:"usage"`
}

type respMessage struct {
	// Content holds text and thinking items; only text is part of the answer.
	Content   []contentItem `json:"content"`
	ToolPlan  string        `json:"tool_plan"`
	ToolCalls []toolCall    `json:"tool_calls"`
}

type contentItem struct {
	Text *string `json:"text"`
}

type usage struct {
	BilledUnits  *units   `json:"billed_units"`
	Tokens       *units   `json:"tokens"`
	CachedTokens *float64 `json:"cached_tokens"`
}

// units are Cohere's counters; the vendor reports them as JSON numbers that may
// be fractional, so they are floats until count reads them.
type units struct {
	InputTokens  *float64 `json:"input_tokens"`
	OutputTokens *float64 `json:"output_tokens"`
	SearchUnits  *float64 `json:"search_units"`

	// ReasoningTokens is in tokens only, not in billed_units.
	ReasoningTokens *float64 `json:"reasoning_tokens"`
}

func (u *units) input() int64 {
	if u == nil {
		return 0
	}

	return count(u.InputTokens)
}

func (u *units) output() int64 {
	if u == nil {
		return 0
	}

	return count(u.OutputTokens)
}

func (u *units) reasoning() int64 {
	if u == nil {
		return 0
	}

	return count(u.ReasoningTokens)
}

func (u *units) search() int64 {
	if u == nil {
		return 0
	}

	return count(u.SearchUnits)
}

// count reads an optional vendor number (Cohere reports counts as JSON numbers
// that may be fractional). A missing, negative or non-finite value is 0.
func count(p *float64) int64 {
	if p == nil || *p < 0 || math.IsNaN(*p) || math.IsInf(*p, 0) {
		return 0
	}

	return int64(*p)
}

// ---- chat stream ----

// streamEvent is one SSE event; the fields that apply depend on Type.
type streamEvent struct {
	Type  string       `json:"type"`
	ID    string       `json:"id"`
	Index *int         `json:"index"`
	Delta *streamDelta `json:"delta"`
}

type streamDelta struct {
	Message      *streamMessage `json:"message"`
	Error        string         `json:"error"`
	FinishReason string         `json:"finish_reason"`
	Usage        *usage         `json:"usage"`
}

// streamMessage keeps content and tool_calls raw: message-start sends them as
// empty arrays, while content and tool-call events send one object. Each event
// type reads only the shape it carries.
type streamMessage struct {
	Content   json.RawMessage `json:"content"`
	ToolPlan  string          `json:"tool_plan"`
	ToolCalls json.RawMessage `json:"tool_calls"`
}

// text reads the text of a content event; thinking and empty content give nil.
func (m *streamMessage) text() *string {
	if m == nil {
		return nil
	}

	var c struct {
		Text *string `json:"text"`
	}

	if json.Unmarshal(m.Content, &c) != nil {
		return nil
	}

	return c.Text
}

// call reads the tool call of a tool-call event.
func (m *streamMessage) call() *toolCall {
	if m == nil {
		return nil
	}

	var tc toolCall

	if json.Unmarshal(m.ToolCalls, &tc) != nil {
		return nil
	}

	return &tc
}

// ---- embed, rerank ----

type embedRequest struct {
	Model           string   `json:"model"`
	InputType       string   `json:"input_type"`
	Texts           []string `json:"texts"`
	EmbeddingTypes  []string `json:"embedding_types"`
	OutputDimension *int     `json:"output_dimension,omitempty"`
	Truncate        string   `json:"truncate,omitempty"`
	MaxTokens       *int     `json:"max_tokens,omitempty"`
	Priority        *int     `json:"priority,omitempty"`
}

type embedResponse struct {
	ID         string `json:"id"`
	Embeddings struct {
		Float [][]float64 `json:"float"`
	} `json:"embeddings"`
	Meta *struct {
		BilledUnits *units `json:"billed_units"`
	} `json:"meta"`
}

type rerankRequest struct {
	Model     string   `json:"model"`
	Query     string   `json:"query"`
	Documents []string `json:"documents"`

	MaxTokensPerDoc *int `json:"max_tokens_per_doc,omitempty"`
	Priority        *int `json:"priority,omitempty"`
}

type rerankResponse struct {
	ID      string `json:"id"`
	Results []struct {
		Index          int     `json:"index"`
		RelevanceScore float64 `json:"relevance_score"`
	} `json:"results"`
	Meta *struct {
		BilledUnits *units `json:"billed_units"`
	} `json:"meta"`
}
