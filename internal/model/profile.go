package model

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// DefaultProfileConfig is the config of a profile created without one. The column
// is NULL in that case, so the code applies this value where the config is read
// and the create response shows what the client sent.
var DefaultProfileConfig = json.RawMessage(`{"schema_version":1,"params":{},"limits":{}}`)

// Profile binds a catalog model to a connection for one tenant (table ai.profile).
//
// Type, State and ContentCaptureMode hold the numbers of the ai/v1 enums
// CapabilityType, ProfileState and ContentCaptureMode. Config and ProviderOptions
// are nil when the client sent none. ContentCaptureMode and ContentCaptureTTLDays
// are both nil or both set; nil means Hub does not store content.
type Profile struct {
	ID                      uuid.UUID       `json:"id" db:"id"`
	DomainID                int64           `json:"domain_id" db:"domain_id"`
	ConnectionID            uuid.UUID       `json:"connection_id" db:"connection_id"`
	Name                    string          `json:"name" db:"name"`
	Type                    int16           `json:"type" db:"type"`
	ModelID                 uuid.UUID       `json:"model_id" db:"model_id"`
	State                   int16           `json:"state" db:"state"`
	IsDefault               bool            `json:"is_default" db:"is_default"`
	FallbackProfileID       *uuid.UUID      `json:"fallback_profile_id,omitempty" db:"fallback_profile_id"`
	Config                  json.RawMessage `json:"config,omitempty" db:"config"`
	ProviderOptions         json.RawMessage `json:"provider_options,omitempty" db:"provider_options"`
	EmbeddingDimensions     *int            `json:"embedding_dimensions,omitempty" db:"embedding_dimensions"`
	ProviderStorageDisabled bool            `json:"provider_storage_disabled" db:"provider_storage_disabled"`
	ContentCaptureMode      *int16          `json:"content_capture_mode,omitempty" db:"content_capture_mode"`
	ContentCaptureTTLDays   *int            `json:"content_capture_ttl_days,omitempty" db:"content_capture_ttl_days"`
	CreatedAt               time.Time       `json:"created_at" db:"created_at"`
	UpdatedAt               time.Time       `json:"updated_at" db:"updated_at"`
	CreatedBy               *int64          `json:"created_by,omitempty" db:"created_by"`
	UpdatedBy               *int64          `json:"updated_by,omitempty" db:"updated_by"`
}
