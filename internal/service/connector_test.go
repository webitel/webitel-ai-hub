package service_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/credential/gcp"
	"github.com/webitel/webitel-ai-hub/internal/model"
	"github.com/webitel/webitel-ai-hub/internal/service"
)

type prefixCipher struct{}

func (prefixCipher) Decrypt(_ context.Context, sealed []byte) ([]byte, bool, error) {
	secret, ok := bytes.CutPrefix(sealed, []byte("sealed:"))

	return secret, ok, nil
}

type googleTokens struct {
	version time.Time
	account gcp.ServiceAccount
}

func (g *googleTokens) Credential(
	_ context.Context, _ uuid.UUID, version time.Time, account gcp.ServiceAccount,
) (aiprovider.Credential, string, error) {
	g.version, g.account = version, account

	return aiprovider.NewCredential(aiprovider.CredentialBearer, "token"), account.ProjectID, nil
}

func TestConnectorTarget(t *testing.T) {
	region, updated := "europe-west1", time.Unix(1700000000, 0)
	google := &googleTokens{}
	connector := service.NewConnector(prefixCipher{}, google)

	got, err := connector.Target(t.Context(), &model.Connection{
		Provider: "cohere", Tier: model.TierConsumer, EncryptedSecret: []byte("sealed:key"),
		Credentials: &model.Credentials{Type: model.CredentialsAPIKey},
	})
	if err != nil {
		t.Fatal(err)
	}

	if want := (aiprovider.Descriptor{Provider: "cohere", Tier: aiprovider.TierConsumer}); got.Descriptor != want {
		t.Errorf("descriptor = %v, want %v", got.Descriptor, want)
	}

	if got.Credential.Type != aiprovider.CredentialAPIKey || got.Credential.Secret() != "key" {
		t.Errorf("credential = %v %q, want the opened api key", got.Credential.Type, got.Credential.Secret())
	}

	got, err = connector.Target(t.Context(), &model.Connection{
		Provider: "gemini", Tier: model.TierEnterprise, Region: &region, UpdatedAt: updated,
		EncryptedSecret: []byte("sealed:pem"),
		Credentials: &model.Credentials{
			Type: model.CredentialsGCPServiceAccount, ProjectID: "acme", ClientEmail: "hub@acme", PrivateKeyID: "1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	if got.Endpoint.Project != "acme" || got.Endpoint.Region != region || got.Credential.Secret() != "token" {
		t.Errorf("target = %+v, want the project, the region and the access token", got)
	}

	want := gcp.ServiceAccount{ProjectID: "acme", ClientEmail: "hub@acme", PrivateKeyID: "1", PrivateKey: "pem"}
	if google.account != want || !google.version.Equal(updated) {
		t.Errorf("the token was asked for another account or version")
	}
}

func TestConnectorRefuses(t *testing.T) {
	tests := []struct {
		name   string
		typ    model.CredentialsType
		sealed string
		wantID string
	}{
		{"a secret that is not sealed", model.CredentialsAPIKey, "key", "ai_hub.connection.decrypt_failed"},
		{"credentials without an adapter", model.CredentialsAzureAD, "sealed:key", "ai_hub.connection.credentials_not_callable"},
	}

	for _, tt := range tests {
		_, err := service.NewConnector(prefixCipher{}, &googleTokens{}).Target(t.Context(), &model.Connection{
			Credentials: &model.Credentials{Type: tt.typ}, EncryptedSecret: []byte(tt.sealed),
		})
		if errors.ID(err) != tt.wantID {
			t.Errorf("%s: error = %v, want %s", tt.name, err, tt.wantID)
		}
	}
}
