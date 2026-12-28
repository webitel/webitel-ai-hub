package model

import (
	"time"

	"github.com/google/uuid"
)

// CapabilityType values of ai/v1 that the service rules refer to.
const (
	TypeLLM       int16 = 1
	TypeTTS       int16 = 2
	TypeEmbedding int16 = 4
	TypeRealtime  int16 = 5
)

// ProfileState values of ai/v1.
const (
	StateActive   int16 = 1
	StateDisabled int16 = 2
	StateArchived int16 = 3
)

// ContentCaptureMode values of ai/v1.
const (
	CaptureAll    int16 = 1
	CaptureErrors int16 = 2
)

// ProfileConfigVersion is the schema_version written to the config column.
const ProfileConfigVersion = 1

// ProfileConfig is the config column of a profile.
type ProfileConfig struct {
	SchemaVersion int            `json:"schema_version"`
	Params        map[string]any `json:"params"`
	Limits        ProfileLimits  `json:"limits"`
}

// ProfileLimits are the runtime caps of a profile; zero means no cap.
type ProfileLimits struct {
	MaxSessionMin int32 `json:"max_session_min,omitempty"`
}

// DataPolicy is how the data of a profile's calls is handled.
// ContentCaptureMode and ContentCaptureTTLDays are both nil or both set; nil
// means Hub does not store content.
type DataPolicy struct {
	ProviderStorageDisabled bool   `db:"provider_storage_disabled"`
	ContentCaptureMode      *int16 `db:"content_capture_mode"`
	ContentCaptureTTLDays   *int32 `db:"content_capture_ttl_days"`
}

// Profile binds a catalog model to a connection for one tenant (table ai.profile).
//
// Type and State hold the numbers of the ai/v1 enums CapabilityType and
// ProfileState. Config and ProviderOptions are nil when the client sent none.
// The *Name fields come from the referenced rows and are only read.
type Profile struct {
	DataPolicy

	ID                  uuid.UUID      `db:"id"`
	DomainID            int64          `db:"domain_id"`
	ConnectionID        uuid.UUID      `db:"connection_id"`
	ConnectionName      string         `db:"connection_name"`
	Name                string         `db:"name"`
	Type                int16          `db:"type"`
	ModelID             uuid.UUID      `db:"model_id"`
	ModelName           string         `db:"model_name"`
	State               int16          `db:"state"`
	IsDefault           bool           `db:"is_default"`
	FallbackProfileID   *uuid.UUID     `db:"fallback_profile_id"`
	FallbackProfileName *string        `db:"fallback_profile_name"`
	Config              *ProfileConfig `db:"config"`
	ProviderOptions     map[string]any `db:"provider_options"`
	EmbeddingDimensions *int32         `db:"embedding_dimensions"`
	CreatedAt           time.Time      `db:"created_at"`
	UpdatedAt           time.Time      `db:"updated_at"`
	CreatedBy           *int64         `db:"created_by"`
	UpdatedBy           *int64         `db:"updated_by"`
}
