package model

import (
	"time"

	"github.com/google/uuid"
)

// StatusOK is the status of a successful call. A failed one has the class of its error.
const StatusOK = "ok"

// LedgerRecord is one call to a provider (table ai.ledger). The JSON names are
// the columns: a batch is inserted as one JSON document.
//
//nolint:tagliatelle // columns are snake_case
type LedgerRecord struct {
	ID                uuid.UUID  `json:"id"`
	DomainID          int64      `json:"domain_id"`
	ProfileID         uuid.UUID  `json:"profile_id"`
	ConnectionID      uuid.UUID  `json:"connection_id"`
	Mode              int16      `json:"mode"`
	Type              int16      `json:"type"`
	Provider          string     `json:"provider"`
	ModelName         string     `json:"model_name"`
	ConversationID    *string    `json:"conversation_id"`
	Source            string     `json:"source"`
	FallbackFromID    *uuid.UUID `json:"fallback_from_id"`
	StartedAt         time.Time  `json:"started_at"`
	DurationMs        int64      `json:"duration_ms"`
	Status            string     `json:"status"`
	InputTokens       int64      `json:"input_tokens"`
	OutputTokens      int64      `json:"output_tokens"`
	CachedInputTokens int64      `json:"cached_input_tokens"`
	CacheWriteTokens  int64      `json:"cache_write_tokens"`
	ReasoningTokens   int64      `json:"reasoning_tokens"`
	AudioMs           int64      `json:"audio_ms"`
	Characters        int64      `json:"characters"`
	RerankSearchUnits int64      `json:"rerank_search_units"`
	// Content is stored only when the data policy of the profile allows it.
	RequestContent  *string    `json:"request_content"`
	ResponseContent *string    `json:"response_content"`
	ContentExpireAt *time.Time `json:"content_expire_at"`
}

// ContentSize is how many bytes of content the record holds.
func (r *LedgerRecord) ContentSize() int {
	size := 0

	for _, content := range []*string{r.RequestContent, r.ResponseContent} {
		if content != nil {
			size += len(*content)
		}
	}

	return size
}

// DropContent leaves only the accounting.
func (r *LedgerRecord) DropContent() {
	r.RequestContent, r.ResponseContent, r.ContentExpireAt = nil, nil, nil
}
