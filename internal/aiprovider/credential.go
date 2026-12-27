package aiprovider

import "log/slog"

// CredentialType says how the secret goes on the wire.
type CredentialType int

const (
	// CredentialUnspecified is the zero value. An adapter rejects it.
	CredentialUnspecified CredentialType = iota
	// CredentialNone is for endpoints without authentication (byom).
	CredentialNone
	// CredentialAPIKey is a static key. The adapter picks the vendor header:
	// Azure api-key, OpenAI Bearer, Gemini x-goog-api-key.
	CredentialAPIKey
	// CredentialBearer is an access token the runtime minted from azure_ad or
	// gcp_service_account.
	CredentialBearer
)

const redacted = "***"

// Credential is the secret for one call. The runtime opens a stored key or
// mints an access token. The adapter only sends it. Every formatter prints
// the redacted form, so a log line or a JSON dump cannot leak the secret.
type Credential struct {
	Type CredentialType
	// secret is a pointer because fmt does not call String on an unexported
	// field of a client that holds the credential: it prints only the address.
	secret *string
}

// NewCredential returns the credential of one call.
func NewCredential(t CredentialType, secret string) Credential {
	return Credential{Type: t, secret: &secret}
}

// Secret returns the value to send to the vendor. Never log it.
func (c Credential) Secret() string {
	if c.secret == nil {
		return ""
	}

	return *c.secret
}

// String implements fmt.Stringer.
func (Credential) String() string { return redacted }

// GoString implements fmt.GoStringer.
func (Credential) GoString() string { return "aiprovider.Credential{" + redacted + "}" }

// LogValue implements slog.LogValuer.
func (Credential) LogValue() slog.Value { return slog.StringValue(redacted) }

// MarshalJSON implements json.Marshaler.
func (Credential) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }
