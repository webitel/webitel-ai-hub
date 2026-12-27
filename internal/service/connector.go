package service

import (
	"context"
	"encoding/json"
	"maps"
	"time"

	"github.com/google/uuid"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/credential/gcp"
	"github.com/webitel/webitel-ai-hub/internal/model"
)

// Decrypter opens a stored connection secret. The flag is false for a value
// that was never sealed.
type Decrypter interface {
	Decrypt(ctx context.Context, sealed []byte) ([]byte, bool, error)
}

// GoogleTokens exchanges a Google service account for an access token. version
// tells apart the credentials a connection had over time.
type GoogleTokens interface {
	Credential(
		ctx context.Context, connection uuid.UUID, version time.Time, account gcp.ServiceAccount,
	) (aiprovider.Credential, string, error)
}

// Target is where and as whom a connection calls its provider. The model and
// the settings of a profile are added to Endpoint by the caller.
type Target struct {
	Descriptor aiprovider.Descriptor
	Endpoint   aiprovider.Endpoint
	Credential aiprovider.Credential
	// Mode is the ai/v1 ConnectionMode, for the ledger.
	Mode int16
}

// Connector turns a stored connection into a call target.
type Connector struct {
	cipher Decrypter
	google GoogleTokens
}

func NewConnector(cipher Decrypter, google GoogleTokens) *Connector {
	return &Connector{cipher: cipher, google: google}
}

// Target opens the secret of the connection, conn.EncryptedSecret, for one call.
func (c *Connector) Target(ctx context.Context, conn *model.Connection) (Target, error) {
	target := placeOf(conn)

	if conn.Credentials == nil {
		target.Credential = aiprovider.NewCredential(aiprovider.CredentialNone, "")

		return target, nil
	}

	secret, err := c.open(ctx, conn.EncryptedSecret)
	if err != nil {
		return Target{}, err
	}

	switch conn.Credentials.Type {
	case model.CredentialsAPIKey:
		target.Credential = aiprovider.NewCredential(aiprovider.CredentialAPIKey, secret)
	case model.CredentialsGCPServiceAccount:
		target.Credential, target.Endpoint.Project, err = c.google.Credential(ctx, conn.ID, conn.UpdatedAt, gcp.ServiceAccount{
			ProjectID:    conn.Credentials.ProjectID,
			ClientEmail:  conn.Credentials.ClientEmail,
			PrivateKeyID: conn.Credentials.PrivateKeyID,
			PrivateKey:   gcp.PrivateKey(secret),
		})
	case model.CredentialsAzureAD:
		fallthrough
	default:
		err = errors.FailedPrecondition("calls with these credentials are not supported yet",
			errors.WithID("ai_hub.connection.credentials_not_callable"),
			errors.WithValue("type", string(conn.Credentials.Type)))
	}

	if err != nil {
		return Target{}, err
	}

	return target, nil
}

// placeOf is the target of a connection without its credential.
func placeOf(conn *model.Connection) Target {
	return Target{
		Descriptor: aiprovider.Descriptor{Provider: conn.Provider, Tier: providerTier(conn.Tier)},
		Endpoint:   aiprovider.Endpoint{BaseURL: valueOf(conn.BaseURL), Region: valueOf(conn.Region)},
		Mode:       conn.Mode,
	}
}

// formOf is a target of the same form as Target gives, with a made-up secret. It is
// enough to build a client and opens no secret and asks Google for no token.
func formOf(conn *model.Connection) Target {
	const secret = "not-a-secret"

	target := placeOf(conn)
	target.Credential = aiprovider.NewCredential(aiprovider.CredentialNone, "")

	if conn.Credentials == nil {
		return target
	}

	switch conn.Credentials.Type {
	case model.CredentialsAPIKey:
		target.Credential = aiprovider.NewCredential(aiprovider.CredentialAPIKey, secret)
	case model.CredentialsGCPServiceAccount:
		target.Credential = aiprovider.NewCredential(aiprovider.CredentialBearer, secret)
		target.Endpoint.Project = conn.Credentials.ProjectID
	case model.CredentialsAzureAD: // no adapter takes it yet
	}

	return target
}

// profileEndpoint adds the model and the settings of a profile to the endpoint of its
// connection. overrides are the params of one call.
func profileEndpoint(
	ep aiprovider.Endpoint, p *model.Profile, modelName string, overrides map[string]any,
) (aiprovider.Endpoint, error) {
	ep.ModelName = modelName
	ep.ProviderStorageDisabled = p.ProviderStorageDisabled

	values := maps.Clone(configOf(p).Params)
	if values == nil {
		values = make(map[string]any, len(overrides))
	}

	maps.Copy(values, overrides)

	var err error
	if ep.Params, err = json.Marshal(values); err != nil {
		return aiprovider.Endpoint{}, err
	}

	if len(p.ProviderOptions) > 0 {
		if ep.ProviderOptions, err = json.Marshal(p.ProviderOptions); err != nil {
			return aiprovider.Endpoint{}, err
		}
	}

	return ep, nil
}

func (c *Connector) open(ctx context.Context, sealed []byte) (string, error) {
	secret, encrypted, err := c.cipher.Decrypt(ctx, sealed)

	// The service only stores sealed secrets, so an open one was put there by
	// somebody else.
	if err == nil && !encrypted {
		err = errors.New("the stored secret is not encrypted")
	}

	if err != nil {
		return "", errors.Internal("failed to open the connection secret",
			errors.WithID("ai_hub.connection.decrypt_failed"), errors.WithCause(err))
	}

	return string(secret), nil
}

func providerTier(tier int16) aiprovider.Tier {
	if tier == model.TierEnterprise {
		return aiprovider.TierEnterprise
	}

	return aiprovider.TierConsumer
}

func valueOf(s *string) string {
	if s == nil {
		return ""
	}

	return *s
}
