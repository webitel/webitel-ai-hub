package grpc_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"

	aiv1 "github.com/webitel/webitel-ai-hub/api/ai/v1"
)

func updateConnection(
	ctx context.Context, id string, in *aiv1.Connection, mask ...string,
) (*aiv1.Connection, error) {
	resp, err := call(ctx, api.connections.UpdateConnection,
		&aiv1.UpdateConnectionRequest{Id: id, Connection: in, XJsonMask: mask})

	return resp.GetConnection(), err
}

func storedSecret(t *testing.T, id string) string {
	t.Helper()

	var secret []byte
	if err := api.db.QueryRow("SELECT secret FROM ai.connection WHERE id = $1", id).Scan(&secret); err != nil {
		t.Fatal(err)
	}

	return string(secret)
}

func azureCredentials(secret string) *aiv1.Connection_AzureAd {
	return &aiv1.Connection_AzureAd{AzureAd: &aiv1.AzureAd{
		TenantId: "tenant", ClientId: "1f1e6bb4-6a3c-4a3a-9b52-0d6b9f1f0c11", ClientSecret: secret,
	}}
}

func azureConnection(name string) *aiv1.Connection {
	return &aiv1.Connection{
		Name: name, Provider: "openai", Tier: aiv1.Tier_TIER_ENTERPRISE,
		Mode: aiv1.ConnectionMode_CONNECTION_MODE_BYOK, BaseUrl: "https://acme.openai.azure.com",
		Credentials: &aiv1.Connection_ApiKey{ApiKey: &aiv1.ApiKey{Value: "azure-key"}},
	}
}

func TestCreateConnection(t *testing.T) {
	ctx := newDomain(t)
	created := createConnection(t, ctx, geminiConnection("main"))

	if created.GetDomainId() == 0 || !created.GetEnabled() || created.GetCreatedAt() == 0 ||
		created.GetCreatedBy().GetId() != userID || created.GetUpdatedBy().GetId() != userID {
		t.Errorf("output only fields are not filled: %v", created)
	}

	if key := created.GetApiKey(); key.GetValue() != "" || !key.GetValueSet() {
		t.Errorf("api_key = %v, want only value_set", key)
	}

	if got := storedSecret(t, created.GetId()); got != "sealed:key-1" {
		t.Errorf("stored secret = %q, want the sealed one", got)
	}

	_, err := call(ctx, api.connections.CreateConnection,
		&aiv1.CreateConnectionRequest{Connection: geminiConnection("main")})
	wantError(t, err, codes.AlreadyExists, "ai_hub.connection.name_taken")

	createConnection(t, newDomain(t), geminiConnection("main"))
}

func TestCreateConnectionProviderRules(t *testing.T) {
	ctx := newDomain(t)

	tests := []struct {
		name   string
		change func(*aiv1.Connection)
		wantID string
	}{
		{"unknown provider", func(c *aiv1.Connection) { c.Provider = "acme" }, "ai_hub.connection.provider_unsupported"},
		{"tier the provider lacks", func(c *aiv1.Connection) {
			c.Provider, c.Tier = "cohere", aiv1.Tier_TIER_ENTERPRISE
		}, "ai_hub.connection.provider_unsupported"},
		{"credentials of another provider", func(c *aiv1.Connection) {
			c.Credentials = azureCredentials("secret")
		}, "ai_hub.connection.credentials_unsupported"},
		{"address the provider does not use", func(c *aiv1.Connection) {
			c.BaseUrl = "https://example.com"
		}, "ai_hub.connection.base_url_unsupported"},
		{"region the provider does not use", func(c *aiv1.Connection) {
			c.Region = "eu"
		}, "ai_hub.connection.region_unsupported"},
		{"own endpoint without address", func(c *aiv1.Connection) {
			c.Provider = "openai_compatible"
		}, "ai_hub.connection.base_url_required"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := geminiConnection(tt.name)
			tt.change(in)

			_, err := call(ctx, api.connections.CreateConnection, &aiv1.CreateConnectionRequest{Connection: in})
			wantError(t, err, codes.InvalidArgument, tt.wantID)
		})
	}
}

func TestUpdateConnection(t *testing.T) {
	ctx := newDomain(t)
	id := createConnection(t, ctx, azureConnection("azure")).GetId()

	// The client sends back what it read: immutable fields keep their values,
	// output only ones are ignored and the empty secret keeps the stored one.
	sent := azureConnection("renamed")
	sent.Credentials = &aiv1.Connection_ApiKey{ApiKey: &aiv1.ApiKey{ValueSet: true}}

	updated, err := updateConnection(ctx, id, sent, "id", "name", "provider", "tier", "mode", "enabled", "apiKey.valueSet")
	if err != nil {
		t.Fatal(err)
	}

	if updated.GetName() != "renamed" || !updated.GetEnabled() || !updated.GetApiKey().GetValueSet() {
		t.Errorf("updated = %v", updated)
	}

	if got := storedSecret(t, id); got != "sealed:azure-key" {
		t.Errorf("stored secret = %q, want the previous one", got)
	}

	// Fields outside the mask do not change.
	updated, err = updateConnection(ctx, id, &aiv1.Connection{
		Name: "ignored", Credentials: &aiv1.Connection_ApiKey{ApiKey: &aiv1.ApiKey{Value: "azure-key-2"}},
	}, "api_key.value")
	if err != nil {
		t.Fatal(err)
	}

	if updated.GetName() != "renamed" || updated.GetBaseUrl() == "" {
		t.Errorf("an unnamed field changed: %v", updated)
	}

	if got := storedSecret(t, id); got != "sealed:azure-key-2" {
		t.Errorf("stored secret = %q, want the new one", got)
	}
}

func TestUpdateConnectionCredentialsType(t *testing.T) {
	ctx := newDomain(t)
	id := createConnection(t, ctx, azureConnection("azure")).GetId()

	_, err := updateConnection(ctx, id, &aiv1.Connection{Credentials: azureCredentials("")}, "azure_ad")
	wantError(t, err, codes.InvalidArgument, "ai_hub.connection.secret_required")

	updated, err := updateConnection(ctx, id, &aiv1.Connection{Credentials: azureCredentials("client-secret")}, "azure_ad")
	if err != nil {
		t.Fatal(err)
	}

	if ad := updated.GetAzureAd(); ad.GetTenantId() != "tenant" || !ad.GetClientSecretSet() || ad.GetClientSecret() != "" {
		t.Errorf("azure_ad = %v", ad)
	}

	if got := storedSecret(t, id); got != "sealed:client-secret" {
		t.Errorf("stored secret = %q", got)
	}
}

// TestUpdateConnectionAddress checks that a stored secret is never sent to an
// address it was not entered for.
func TestUpdateConnectionAddress(t *testing.T) {
	const address = "https://other.openai.azure.com"

	ctx := newDomain(t)
	in := azureConnection("azure")
	id := createConnection(t, ctx, in).GetId()

	_, err := updateConnection(ctx, id, &aiv1.Connection{BaseUrl: address}, "base_url")
	wantError(t, err, codes.InvalidArgument, "ai_hub.connection.secret_required")

	_, err = updateConnection(ctx, id,
		&aiv1.Connection{BaseUrl: address, Credentials: &aiv1.Connection_ApiKey{ApiKey: &aiv1.ApiKey{}}},
		"base_url", "api_key")
	wantError(t, err, codes.InvalidArgument, "ai_hub.connection.secret_required")

	same, err := updateConnection(ctx, id, &aiv1.Connection{Name: "renamed", BaseUrl: in.GetBaseUrl()}, "name", "base_url")
	if err != nil || same.GetName() != "renamed" {
		t.Fatalf("update with the same address = %v, %v", same, err)
	}

	moved, err := updateConnection(ctx, id,
		&aiv1.Connection{BaseUrl: address, Credentials: &aiv1.Connection_ApiKey{ApiKey: &aiv1.ApiKey{Value: "key-2"}}},
		"base_url", "api_key")
	if err != nil {
		t.Fatal(err)
	}

	if got := storedSecret(t, id); moved.GetBaseUrl() != address || got != "sealed:key-2" {
		t.Errorf("address = %q, stored secret = %q", moved.GetBaseUrl(), got)
	}
}

func vertexCredentials(keyID, privateKey string) *aiv1.Connection_GcpServiceAccount {
	return &aiv1.Connection_GcpServiceAccount{GcpServiceAccount: &aiv1.GcpServiceAccount{
		ProjectId: "acme-prod", ClientEmail: "hub@acme-prod.iam.gserviceaccount.com",
		PrivateKeyId: keyID, PrivateKey: privateKey,
	}}
}

func TestVertexConnection(t *testing.T) {
	const (
		oldKey = "-----BEGIN PRIVATE KEY-----\nb2xk\n-----END PRIVATE KEY-----\n"
		newKey = "-----BEGIN PRIVATE KEY-----\nbmV3\n-----END PRIVATE KEY-----\n"
	)

	ctx := newDomain(t)

	in := &aiv1.Connection{
		Name: "vertex", Provider: "gemini", Tier: aiv1.Tier_TIER_ENTERPRISE,
		Mode: aiv1.ConnectionMode_CONNECTION_MODE_BYOK, Credentials: vertexCredentials("key-1", oldKey),
	}

	_, err := call(ctx, api.connections.CreateConnection, &aiv1.CreateConnectionRequest{Connection: in})
	wantError(t, err, codes.InvalidArgument, "ai_hub.connection.region_required")

	in.Region = "europe-west4"
	id := createConnection(t, ctx, in).GetId()

	// Each step checks what a client reads back and which key is stored.
	check := func(step, wantKeyID, wantSecret string) {
		t.Helper()

		want := vertexCredentials(wantKeyID, "").GcpServiceAccount
		want.PrivateKeySet = true

		got := mustCall(t, ctx, api.connections.GetConnection,
			&aiv1.GetConnectionRequest{Id: id, Fields: []string{"gcp_service_account"}}).GetConnection()
		if !proto.Equal(got.GetGcpServiceAccount(), want) {
			t.Errorf("%s: credentials = %v, want %v", step, got.GetGcpServiceAccount(), want)
		}

		if secret := storedSecret(t, id); secret != "sealed:"+wantSecret {
			t.Errorf("%s: a wrong private key is stored", step)
		}
	}

	check("create", "key-1", oldKey)

	const field = "gcp_service_account"

	if _, err := updateConnection(ctx, id, &aiv1.Connection{Credentials: vertexCredentials("key-1", "")}, field); err != nil {
		t.Fatal(err)
	}

	check("update without a key", "key-1", oldKey)

	if _, err := updateConnection(ctx, id, &aiv1.Connection{Credentials: vertexCredentials("key-2", newKey)}, field); err != nil {
		t.Fatal(err)
	}

	check("update with a key", "key-2", newKey)

	clearField := map[string]func(*aiv1.GcpServiceAccount){
		"project_id":     func(c *aiv1.GcpServiceAccount) { c.ProjectId = "" },
		"client_email":   func(c *aiv1.GcpServiceAccount) { c.ClientEmail = "" },
		"private_key_id": func(c *aiv1.GcpServiceAccount) { c.PrivateKeyId = "" },
	}
	for name, change := range clearField {
		credentials := vertexCredentials("key-3", newKey)
		change(credentials.GcpServiceAccount)

		_, err := updateConnection(ctx, id, &aiv1.Connection{Credentials: credentials}, field)
		wantError(t, err, codes.InvalidArgument, "ai_hub.connection.credentials_incomplete")

		if !strings.Contains(err.Error(), name) {
			t.Errorf("error = %q, want it to name %s", err, name)
		}
	}

	check("rejected updates", "key-2", newKey)
}

func TestUpdateConnectionRejects(t *testing.T) {
	ctx := newDomain(t)
	id := createConnection(t, ctx, azureConnection("azure")).GetId()

	tests := []struct {
		name   string
		in     *aiv1.Connection
		mask   []string
		wantID string
	}{
		{"no mask", &aiv1.Connection{Name: "x"}, nil, "ai_hub.update.mask_required"},
		{"unknown field", &aiv1.Connection{}, []string{"title"}, "ai_hub.update.field_unknown"},
		{"empty name", &aiv1.Connection{}, []string{"name"}, "ai_hub.connection.name_required"},
		{"provider change", &aiv1.Connection{Provider: "gemini"}, []string{"provider"}, "ai_hub.connection.immutable_field"},
		{"tier change", &aiv1.Connection{Tier: 1}, []string{"tier"}, "ai_hub.connection.immutable_field"},
		{"mode change", &aiv1.Connection{Mode: 1}, []string{"mode"}, "ai_hub.connection.immutable_field"},
		{"required address cleared", &aiv1.Connection{}, []string{"base_url"}, "ai_hub.connection.base_url_required"},
		{"credentials cleared", &aiv1.Connection{}, []string{"api_key"}, "ai_hub.connection.credentials_required"},
		{"incomplete credentials", &aiv1.Connection{Credentials: &aiv1.Connection_AzureAd{
			AzureAd: &aiv1.AzureAd{TenantId: "tenant", ClientSecret: "s"},
		}}, []string{"azure_ad"}, "ai_hub.connection.credentials_incomplete"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := updateConnection(ctx, id, tt.in, tt.mask...)
			wantError(t, err, codes.InvalidArgument, tt.wantID)
		})
	}
}

func TestSetConnectionEnabled(t *testing.T) {
	ctx := newDomain(t)
	id := createConnection(t, ctx, geminiConnection("main")).GetId()

	for range 2 {
		resp := mustCall(t, ctx, api.connections.DisableConnection, &aiv1.DisableConnectionRequest{Id: id})
		if resp.GetConnection().GetEnabled() {
			t.Fatal("the connection is still enabled")
		}
	}

	resp := mustCall(t, ctx, api.connections.EnableConnection, &aiv1.EnableConnectionRequest{Id: id})
	if !resp.GetConnection().GetEnabled() {
		t.Fatal("the connection is still disabled")
	}

	if got := storedSecret(t, id); got != "sealed:key-1" {
		t.Errorf("stored secret = %q, want it unchanged", got)
	}
}

func TestConnectionOfAnotherDomain(t *testing.T) {
	id := createConnection(t, newDomain(t), geminiConnection("main")).GetId()
	stranger := newDomain(t)

	_, err := call(stranger, api.connections.GetConnection, &aiv1.GetConnectionRequest{Id: id})
	wantError(t, err, codes.NotFound, "ai_hub.connection.not_found")

	_, err = updateConnection(stranger, id, &aiv1.Connection{Name: "x"}, "name")
	wantError(t, err, codes.NotFound, "ai_hub.connection.not_found")

	_, err = call(stranger, api.connections.DisableConnection, &aiv1.DisableConnectionRequest{Id: id})
	wantError(t, err, codes.NotFound, "ai_hub.connection.not_found")

	_, err = call(t.Context(), api.connections.GetConnection, &aiv1.GetConnectionRequest{Id: id})
	wantError(t, err, codes.Unauthenticated, "")
}

func TestGetConnectionFields(t *testing.T) {
	ctx := newDomain(t)
	created := createConnection(t, ctx, azureConnection("azure"))

	tests := []struct {
		name   string
		fields []string
		want   *aiv1.Connection
	}{
		{"default", nil, &aiv1.Connection{
			Id: created.GetId(), Name: "azure", Provider: "openai", Tier: 2, Mode: 2, Enabled: true,
			BaseUrl: "https://acme.openai.azure.com",
		}},
		{"requested", []string{"name", "api_key"}, &aiv1.Connection{
			Id: created.GetId(), Name: "azure",
			Credentials: &aiv1.Connection_ApiKey{ApiKey: &aiv1.ApiKey{ValueSet: true}},
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mustCall(t, ctx, api.connections.GetConnection,
				&aiv1.GetConnectionRequest{Id: created.GetId(), Fields: tt.fields}).GetConnection()
			if !proto.Equal(got, tt.want) {
				t.Errorf("connection = %v, want %v", got, tt.want)
			}
		})
	}

	_, err := call(ctx, api.connections.GetConnection,
		&aiv1.GetConnectionRequest{Id: created.GetId(), Fields: []string{"secret"}})
	wantError(t, err, codes.InvalidArgument, "ai_hub.list.field_unknown")
}

func TestListConnections(t *testing.T) {
	ctx := newDomain(t)

	createConnection(t, ctx, geminiConnection("sales 100%"))
	createConnection(t, ctx, azureConnection("support"))
	off := createConnection(t, ctx, geminiConnection("archive_1"))
	mustCall(t, ctx, api.connections.DisableConnection, &aiv1.DisableConnectionRequest{Id: off.GetId()})
	createConnection(t, newDomain(t), geminiConnection("foreign"))

	tests := []struct {
		name     string
		req      *aiv1.ListConnectionsRequest
		want     string
		wantNext bool
	}{
		{"default order", &aiv1.ListConnectionsRequest{}, "archive_1,sales 100%,support", false},
		{"descending", &aiv1.ListConnectionsRequest{Sort: "-name"}, "support,sales 100%,archive_1", false},
		{"two sort fields", &aiv1.ListConnectionsRequest{Sort: "-provider, -name"}, "support,sales 100%,archive_1", false},
		{"first page", &aiv1.ListConnectionsRequest{Size: 2}, "archive_1,sales 100%", true},
		{"second page", &aiv1.ListConnectionsRequest{Size: 2, Page: 2}, "support", false},
		{"search inside the name", &aiv1.ListConnectionsRequest{Q: "UPP"}, "support", false},
		{"search with wildcard", &aiv1.ListConnectionsRequest{Q: "s*t"}, "support", false},
		{"percent is literal", &aiv1.ListConnectionsRequest{Q: "0%"}, "sales 100%", false},
		{"underscore is literal", &aiv1.ListConnectionsRequest{Q: "_"}, "archive_1", false},
		{"provider", &aiv1.ListConnectionsRequest{Provider: "openai"}, "support", false},
		{"tiers", &aiv1.ListConnectionsRequest{Tiers: []aiv1.Tier{1}}, "archive_1,sales 100%", false},
		{"modes", &aiv1.ListConnectionsRequest{Modes: []aiv1.ConnectionMode{1, 3}}, "", false},
		{"enabled", &aiv1.ListConnectionsRequest{Enabled: proto.Bool(false)}, "archive_1", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := mustCall(t, ctx, api.connections.ListConnections, tt.req)

			names := make([]string, 0, len(resp.GetItems()))
			for _, item := range resp.GetItems() {
				names = append(names, item.GetName())

				if item.GetCreatedAt() != 0 || item.GetCredentials() != nil {
					t.Errorf("item has fields outside the default set: %v", item)
				}
			}

			if got := strings.Join(names, ","); got != tt.want || resp.GetNext() != tt.wantNext {
				t.Errorf("list = %q next %v, want %q next %v", got, resp.GetNext(), tt.want, tt.wantNext)
			}
		})
	}

	for _, sort := range []string{"title", "name,name", "secret"} {
		_, err := call(ctx, api.connections.ListConnections, &aiv1.ListConnectionsRequest{Sort: sort})
		wantError(t, err, codes.InvalidArgument, "ai_hub.list.sort_invalid")
	}
}
