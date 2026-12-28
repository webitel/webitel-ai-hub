package service

import (
	"slices"

	"github.com/webitel/webitel-ai-hub/internal/model"
)

// setting tells whether a connection of a provider has a parameter.
type setting int

const (
	unsupported setting = iota
	optional
	required
)

type surface struct {
	provider string
	tier     int16
}

// surfaceRules are the connection parameters of one provider API.
type surfaceRules struct {
	credentials []model.CredentialsType
	baseURL     setting
	region      setting
}

var surfaces = map[surface]surfaceRules{
	{"openai", model.TierConsumer}: {
		credentials: []model.CredentialsType{model.CredentialsAPIKey},
		region:      optional,
	},
	// Azure OpenAI: every resource has its own address, which also sets the region.
	{"openai", model.TierEnterprise}: {
		credentials: []model.CredentialsType{model.CredentialsAPIKey, model.CredentialsAzureAD},
		baseURL:     required,
	},
	{"gemini", model.TierConsumer}: {
		credentials: []model.CredentialsType{model.CredentialsAPIKey},
	},
	// Vertex AI.
	{"gemini", model.TierEnterprise}: {
		credentials: []model.CredentialsType{model.CredentialsGCPServiceAccount},
		region:      required,
	},
	{"anthropic", model.TierConsumer}: {
		credentials: []model.CredentialsType{model.CredentialsAPIKey},
		region:      optional,
	},
	{"elevenlabs", model.TierConsumer}: {
		credentials: []model.CredentialsType{model.CredentialsAPIKey},
		region:      optional,
	},
	{"cohere", model.TierConsumer}: {
		credentials: []model.CredentialsType{model.CredentialsAPIKey},
	},
	{"openai_compatible", model.TierConsumer}: {
		credentials: []model.CredentialsType{model.CredentialsAPIKey},
		baseURL:     required,
	},
}

// validateSurface checks the connection against the rules of its provider and tier.
func validateSurface(conn *model.Connection) error {
	rules, ok := surfaces[surface{conn.Provider, conn.Tier}]
	if !ok {
		return invalidField("ai_hub.connection.provider_unsupported", "provider", "is not supported on this tier")
	}

	if conn.Credentials == nil {
		return invalidField("ai_hub.connection.credentials_required", "credentials", "are required")
	}

	if !slices.Contains(rules.credentials, conn.Credentials.Type) {
		return invalidField("ai_hub.connection.credentials_unsupported",
			string(conn.Credentials.Type), "is not accepted by this provider and tier")
	}

	if err := rules.baseURL.check("base_url", conn.BaseURL != nil); err != nil {
		return err
	}

	return rules.region.check("region", conn.Region != nil)
}

func (s setting) check(field string, set bool) error {
	switch {
	case s == required && !set:
		return invalidField("ai_hub.connection."+field+"_required", field, "is required by this provider and tier")
	case s == unsupported && set:
		return invalidField("ai_hub.connection."+field+"_unsupported", field, "is not used by this provider and tier")
	default:
		return nil
	}
}
