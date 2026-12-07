package hub

import (
	"time"

	"github.com/google/uuid"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// Kind is the capability a record was spent on.
type Kind string

// Capabilities a call can be spent on.
const (
	KindChat       Kind = "chat"
	KindEmbed      Kind = "embed"
	KindRerank     Kind = "rerank"
	KindTranscribe Kind = "transcribe"
	KindVoice      Kind = "voice"
)

// Outcome says whether the call delivered.
type Outcome string

// Call outcomes.
const (
	OutcomeOK    Outcome = "ok"
	OutcomeError Outcome = "error"
)

// UsageRecord is the spend of one call. Exactly one usage field matches Kind.
type UsageRecord struct {
	// ID identifies the call. A ledger treats a second record with the same ID
	// as the first.
	ID uuid.UUID
	// ConnectionID is the connection the call was made on; zero when the target
	// was not a stored connection.
	ConnectionID uuid.UUID
	At           time.Time
	Profile      string
	Provider     string
	Model        string
	Kind         Kind
	Outcome      Outcome
	// Err is the failure text when Outcome is OutcomeError.
	Err string
	// Streamed marks a call that was read as a stream.
	Streamed bool

	Tokens     *aiprovider.TokenUsage // KindChat
	Embed      *aiprovider.EmbedUsage
	Rerank     *aiprovider.RerankUsage
	Transcribe *aiprovider.TranscribeUsage
	Voice      *aiprovider.RealtimeUsage
}

// Ledger receives one record per call, whether it succeeded or not.
type Ledger interface {
	Record(r UsageRecord)
}
