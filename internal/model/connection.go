package model

import (
	"time"

	"github.com/google/uuid"

	aiv1 "github.com/webitel/webitel-ai-hub/api/ai/v1"
)

// Tier values of ai/v1 that the service rules refer to.
const (
	TierConsumer   = int16(aiv1.Tier_TIER_CONSUMER)
	TierEnterprise = int16(aiv1.Tier_TIER_ENTERPRISE)
)

// CredentialsType is the kind of credentials, stored in the "type" key.
type CredentialsType string

const (
	CredentialsAPIKey            CredentialsType = "api_key"
	CredentialsGCPServiceAccount CredentialsType = "gcp_service_account"
	CredentialsAzureAD           CredentialsType = "azure_ad"
)

// Credentials is the non-secret part of the connection credentials (column
// credentials). Which fields are set depends on Type.
type Credentials struct {
	Type CredentialsType `json:"type"`

	ProjectID    string `json:"project_id,omitempty"`
	ClientEmail  string `json:"client_email,omitempty"`
	PrivateKeyID string `json:"private_key_id,omitempty"`

	TenantID string `json:"tenant_id,omitempty"`
	ClientID string `json:"client_id,omitempty"`
}

// Connection is a tenant-scoped provider endpoint configuration (table ai.connection).
//
// Tier and Mode hold the numbers of the ai/v1 enums Tier and ConnectionMode.
// Credentials is nil when the connection has no authentication. EncryptedSecret
// is filled only by the read that serves provider calls (GetSealed); after any
// other read SecretSet tells whether a secret is stored.
type Connection struct {
	ID              uuid.UUID    `db:"id"`
	DomainID        int64        `db:"domain_id"`
	Name            string       `db:"name"`
	Provider        string       `db:"provider"`
	Tier            int16        `db:"tier"`
	Mode            int16        `db:"mode"`
	Credentials     *Credentials `db:"credentials"`
	EncryptedSecret []byte       `db:"-"`
	SecretSet       bool         `db:"secret_set"`
	BaseURL         *string      `db:"base_url"`
	Region          *string      `db:"region"`
	Enabled         bool         `db:"enabled"`
	CreatedAt       time.Time    `db:"created_at"`
	UpdatedAt       time.Time    `db:"updated_at"`
	CreatedBy       *int64       `db:"created_by"`
	UpdatedBy       *int64       `db:"updated_by"`
}
