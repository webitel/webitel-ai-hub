package model

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Connection is a tenant-scoped provider endpoint configuration (table ai.connection).
//
// Tier and Mode hold the numbers of the ai/v1 enums Tier and ConnectionMode.
// Credentials is the non-secret part of the credentials, with the kind in its
// "type" key; it is nil when the connection has no authentication. Secret is the
// single encrypted secret and is write-only: store reads never populate it.
type Connection struct {
	ID          uuid.UUID       `json:"id" db:"id"`
	DomainID    int64           `json:"domain_id" db:"domain_id"`
	Name        string          `json:"name" db:"name"`
	Provider    string          `json:"provider" db:"provider"`
	Tier        int16           `json:"tier" db:"tier"`
	Mode        int16           `json:"mode" db:"mode"`
	Credentials json.RawMessage `json:"credentials,omitempty" db:"credentials"`
	Secret      []byte          `json:"-" db:"secret"`
	BaseURL     *string         `json:"base_url,omitempty" db:"base_url"`
	Region      *string         `json:"region,omitempty" db:"region"`
	Enabled     bool            `json:"enabled" db:"enabled"`
	CreatedAt   time.Time       `json:"created_at" db:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at" db:"updated_at"`
	CreatedBy   *int64          `json:"created_by,omitempty" db:"created_by"`
	UpdatedBy   *int64          `json:"updated_by,omitempty" db:"updated_by"`
}
