package service

import (
	"context"

	"github.com/google/uuid"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/webitel-ai-hub/internal/auth"
	"github.com/webitel/webitel-ai-hub/internal/model"
	"github.com/webitel/webitel-ai-hub/internal/store"
)

// Encrypter seals a connection secret for storage.
type Encrypter interface {
	Encrypt(ctx context.Context, data []byte) ([]byte, error)
}

// ConnectionService manages the provider connections of a domain.
type ConnectionService struct {
	store  store.ConnectionStore
	cipher Encrypter
}

func NewConnectionService(connections store.ConnectionStore, cipher Encrypter) *ConnectionService {
	return &ConnectionService{store: connections, cipher: cipher}
}

func (s *ConnectionService) List(
	ctx context.Context, caller auth.Caller, filter store.ConnectionFilter, page store.Page,
) ([]*model.Connection, bool, error) {
	return s.store.List(ctx, caller.DomainID, filter, page)
}

func (s *ConnectionService) Get(ctx context.Context, caller auth.Caller, id uuid.UUID) (*model.Connection, error) {
	return s.store.Get(ctx, caller.DomainID, id)
}

// Create registers an enabled connection. The secret is stored encrypted and
// is never returned.
func (s *ConnectionService) Create(
	ctx context.Context, caller auth.Caller, in *model.Connection, secret string,
) (*model.Connection, error) {
	conn := *in
	conn.DomainID = caller.DomainID
	conn.Enabled = true
	conn.CreatedBy = caller.Author()
	conn.UpdatedBy = caller.Author()

	if err := validateSurface(&conn); err != nil {
		return nil, err
	}

	encrypted, err := s.encrypt(ctx, secret)
	if err != nil {
		return nil, err
	}

	conn.EncryptedSecret = encrypted

	return s.store.Create(ctx, &conn)
}

// Update changes the fields named in mask, which holds the contract names of
// the fields. An empty secret keeps the stored one.
func (s *ConnectionService) Update(
	ctx context.Context, caller auth.Caller, id uuid.UUID, mask []string, in *model.Connection, secret string,
) (*model.Connection, error) {
	encrypted, err := s.encrypt(ctx, secret)
	if err != nil {
		return nil, err
	}

	return s.store.Update(ctx, caller.DomainID, id, func(conn *model.Connection) error {
		conn.UpdatedBy = caller.Author()
		address := conn.BaseURL

		for _, field := range mask {
			if err := setConnectionField(conn, field, in, encrypted); err != nil {
				return err
			}
		}

		if err := validateSurface(conn); err != nil {
			return err
		}

		return checkAddress(address, conn)
	})
}

// checkAddress asks for the secret again when base_url changes. Otherwise anyone
// who may edit the connection could send the stored secret to their own server.
func checkAddress(old *string, conn *model.Connection) error {
	if !conn.SecretSet || conn.EncryptedSecret != nil || conn.BaseURL == nil || (old != nil && *old == *conn.BaseURL) {
		return nil
	}

	return invalidField("ai_hub.connection.secret_required", string(conn.Credentials.Type),
		"needs its secret when base_url changes")
}

// SetEnabled switches whether the connection accepts new use.
func (s *ConnectionService) SetEnabled(
	ctx context.Context, caller auth.Caller, id uuid.UUID, enabled bool,
) (*model.Connection, error) {
	return s.store.Update(ctx, caller.DomainID, id, func(conn *model.Connection) error {
		conn.UpdatedBy = caller.Author()
		conn.Enabled = enabled

		return nil
	})
}

func (s *ConnectionService) encrypt(ctx context.Context, secret string) ([]byte, error) {
	if secret == "" {
		return nil, nil
	}

	encrypted, err := s.cipher.Encrypt(ctx, []byte(secret))
	if err != nil {
		return nil, errors.Internal("failed to store the connection secret",
			errors.WithID("ai_hub.connection.encrypt_failed"), errors.WithCause(err))
	}

	return encrypted, nil
}

func setConnectionField(conn *model.Connection, field string, in *model.Connection, encrypted []byte) error {
	const immutable = "ai_hub.connection.immutable_field"

	switch field {
	case "name":
		if in.Name == "" {
			return invalidField("ai_hub.connection.name_required", field, "is required")
		}

		conn.Name = in.Name
	case "provider":
		return requireImmutable(immutable, field, conn.Provider == in.Provider)
	case "tier":
		return requireImmutable(immutable, field, conn.Tier == in.Tier)
	case "mode":
		return requireImmutable(immutable, field, conn.Mode == in.Mode)
	case "base_url":
		conn.BaseURL = in.BaseURL
	case "region":
		conn.Region = in.Region
	case string(model.CredentialsAPIKey), string(model.CredentialsGCPServiceAccount), string(model.CredentialsAzureAD):
		return setCredentials(conn, field, in.Credentials, encrypted)
	}

	return nil
}

// setCredentials replaces the credentials. The stored secret can be kept only
// while the type stays the same: a key of one type is no secret of another.
func setCredentials(conn *model.Connection, field string, in *model.Credentials, encrypted []byte) error {
	if in == nil || string(in.Type) != field {
		return invalidField("ai_hub.connection.credentials_required", field, "is empty")
	}

	if missing := missingCredential(in); missing != "" {
		return invalidField("ai_hub.connection.credentials_incomplete", field+"."+missing, "is required")
	}

	sameType := conn.Credentials != nil && conn.Credentials.Type == in.Type
	if encrypted == nil && (!sameType || !conn.SecretSet) {
		return invalidField("ai_hub.connection.secret_required", field,
			"needs its secret when the credentials type changes")
	}

	conn.Credentials = in
	conn.EncryptedSecret = encrypted

	return nil
}

// missingCredential names the first empty non-secret field of the credentials.
func missingCredential(c *model.Credentials) string {
	switch {
	case c.Type == model.CredentialsGCPServiceAccount && c.ProjectID == "":
		return "project_id"
	case c.Type == model.CredentialsGCPServiceAccount && c.ClientEmail == "":
		return "client_email"
	case c.Type == model.CredentialsGCPServiceAccount && c.PrivateKeyID == "":
		return "private_key_id"
	case c.Type == model.CredentialsAzureAD && c.TenantID == "":
		return "tenant_id"
	case c.Type == model.CredentialsAzureAD && c.ClientID == "":
		return "client_id"
	default:
		return ""
	}
}
