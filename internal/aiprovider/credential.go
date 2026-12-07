package aiprovider

import "log/slog"

// CredentialKind says how the secret goes on the wire.
type CredentialKind int

const (
	// CredentialNone is for endpoints without authentication (byom).
	CredentialNone CredentialKind = iota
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
	Kind   CredentialKind
	Secret string
}

// String implements fmt.Stringer.
func (Credential) String() string { return redacted }

// GoString implements fmt.GoStringer.
func (Credential) GoString() string { return "aiprovider.Credential{" + redacted + "}" }

// LogValue implements slog.LogValuer.
func (Credential) LogValue() slog.Value { return slog.StringValue(redacted) }

// MarshalJSON implements json.Marshaler.
func (Credential) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }
