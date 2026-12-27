package grpc

import (
	"context"

	"github.com/google/uuid"

	aiv1 "github.com/webitel/webitel-ai-hub/api/ai/v1"
	"github.com/webitel/webitel-ai-hub/internal/auth"
	"github.com/webitel/webitel-ai-hub/internal/model"
	"github.com/webitel/webitel-ai-hub/internal/service"
	"github.com/webitel/webitel-ai-hub/internal/store"
)

var (
	connectionListFields = projection{"id", "name", "provider", "tier", "mode", "enabled"}
	connectionGetFields  = projection{"id", "name", "provider", "tier", "mode", "enabled", "base_url", "region"}

	connectionOutputOnly = []string{
		"id", "domain_id", "enabled", "created_at", "updated_at", "created_by", "updated_by",
	}
)

// ConnectionServer serves ai.v1.ConnectionService.
type ConnectionServer struct {
	aiv1.UnimplementedConnectionServiceServer

	service *service.ConnectionService
}

func NewConnectionServer(connections *service.ConnectionService) *ConnectionServer {
	return &ConnectionServer{service: connections}
}

func (s *ConnectionServer) ListConnections(
	ctx context.Context, req *aiv1.ListConnectionsRequest,
) (*aiv1.ListConnectionsResponse, error) {
	caller, err := auth.FromContext(ctx)
	if err != nil {
		return nil, err
	}

	fields, err := newProjection(&aiv1.Connection{}, req.GetFields(), connectionListFields)
	if err != nil {
		return nil, err
	}

	items, next, err := s.service.List(ctx, caller, store.ConnectionFilter{
		Name:     req.GetQ(),
		Provider: req.GetProvider(),
		Modes:    enumNumbers(req.GetModes()),
		Tiers:    enumNumbers(req.GetTiers()),
		Enabled:  req.Enabled,
	}, pageFromProto(req))
	if err != nil {
		return nil, err
	}

	resp := &aiv1.ListConnectionsResponse{Items: make([]*aiv1.Connection, 0, len(items)), Next: next}

	for _, item := range items {
		connection := connectionToProto(item)
		fields.apply(connection)
		resp.Items = append(resp.Items, connection)
	}

	return resp, nil
}

func (s *ConnectionServer) GetConnection(
	ctx context.Context, req *aiv1.GetConnectionRequest,
) (*aiv1.GetConnectionResponse, error) {
	caller, err := auth.FromContext(ctx)
	if err != nil {
		return nil, err
	}

	fields, err := newProjection(&aiv1.Connection{}, req.GetFields(), connectionGetFields)
	if err != nil {
		return nil, err
	}

	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, err
	}

	item, err := s.service.Get(ctx, caller, id)
	if err != nil {
		return nil, err
	}

	connection := connectionToProto(item)
	fields.apply(connection)

	return &aiv1.GetConnectionResponse{Connection: connection}, nil
}

func (s *ConnectionServer) CreateConnection(
	ctx context.Context, req *aiv1.CreateConnectionRequest,
) (*aiv1.CreateConnectionResponse, error) {
	caller, err := auth.FromContext(ctx)
	if err != nil {
		return nil, err
	}

	in, secret := connectionFromProto(req.GetConnection())

	created, err := s.service.Create(ctx, caller, in, secret)
	if err != nil {
		return nil, err
	}

	return &aiv1.CreateConnectionResponse{Connection: connectionToProto(created)}, nil
}

func (s *ConnectionServer) UpdateConnection(
	ctx context.Context, req *aiv1.UpdateConnectionRequest,
) (*aiv1.UpdateConnectionResponse, error) {
	caller, err := auth.FromContext(ctx)
	if err != nil {
		return nil, err
	}

	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, err
	}

	mask, err := updateMask(req.GetConnection(), req.GetXJsonMask(), connectionOutputOnly)
	if err != nil {
		return nil, err
	}

	in, secret := connectionFromProto(req.GetConnection())

	updated, err := s.service.Update(ctx, caller, id, mask, in, secret)
	if err != nil {
		return nil, err
	}

	return &aiv1.UpdateConnectionResponse{Connection: connectionToProto(updated)}, nil
}

func (s *ConnectionServer) EnableConnection(
	ctx context.Context, req *aiv1.EnableConnectionRequest,
) (*aiv1.EnableConnectionResponse, error) {
	connection, err := s.setEnabled(ctx, req.GetId(), true)
	if err != nil {
		return nil, err
	}

	return &aiv1.EnableConnectionResponse{Connection: connection}, nil
}

func (s *ConnectionServer) DisableConnection(
	ctx context.Context, req *aiv1.DisableConnectionRequest,
) (*aiv1.DisableConnectionResponse, error) {
	connection, err := s.setEnabled(ctx, req.GetId(), false)
	if err != nil {
		return nil, err
	}

	return &aiv1.DisableConnectionResponse{Connection: connection}, nil
}

func (s *ConnectionServer) setEnabled(ctx context.Context, rawID string, enabled bool) (*aiv1.Connection, error) {
	caller, err := auth.FromContext(ctx)
	if err != nil {
		return nil, err
	}

	id, err := uuid.Parse(rawID)
	if err != nil {
		return nil, err
	}

	updated, err := s.service.SetEnabled(ctx, caller, id, enabled)
	if err != nil {
		return nil, err
	}

	return connectionToProto(updated), nil
}

// connectionFromProto splits the request resource into the connection and its
// plain secret.
func connectionFromProto(in *aiv1.Connection) (*model.Connection, string) {
	credentials, secret := credentialsFromProto(in)

	return &model.Connection{
		Name:        in.GetName(),
		Provider:    in.GetProvider(),
		Tier:        enumNumber(in.GetTier()),
		Mode:        enumNumber(in.GetMode()),
		Credentials: credentials,
		BaseURL:     optionalString(in.GetBaseUrl()),
		Region:      optionalString(in.GetRegion()),
	}, secret
}

func credentialsFromProto(in *aiv1.Connection) (*model.Credentials, string) {
	switch c := in.GetCredentials().(type) {
	case *aiv1.Connection_ApiKey:
		return &model.Credentials{Type: model.CredentialsAPIKey}, c.ApiKey.GetValue()
	case *aiv1.Connection_GcpServiceAccount:
		return &model.Credentials{
			Type:         model.CredentialsGCPServiceAccount,
			ProjectID:    c.GcpServiceAccount.GetProjectId(),
			ClientEmail:  c.GcpServiceAccount.GetClientEmail(),
			PrivateKeyID: c.GcpServiceAccount.GetPrivateKeyId(),
		}, c.GcpServiceAccount.GetPrivateKey()
	case *aiv1.Connection_AzureAd:
		return &model.Credentials{
			Type:     model.CredentialsAzureAD,
			TenantID: c.AzureAd.GetTenantId(),
			ClientID: c.AzureAd.GetClientId(),
		}, c.AzureAd.GetClientSecret()
	default:
		return nil, ""
	}
}

func connectionToProto(c *model.Connection) *aiv1.Connection {
	out := &aiv1.Connection{
		Id:        c.ID.String(),
		DomainId:  c.DomainID,
		Name:      c.Name,
		Provider:  c.Provider,
		Tier:      aiv1.Tier(c.Tier),
		Mode:      aiv1.ConnectionMode(c.Mode),
		BaseUrl:   stringValue(c.BaseURL),
		Region:    stringValue(c.Region),
		Enabled:   c.Enabled,
		CreatedAt: unixMilli(c.CreatedAt),
		UpdatedAt: unixMilli(c.UpdatedAt),
		CreatedBy: userToProto(c.CreatedBy),
		UpdatedBy: userToProto(c.UpdatedBy),
	}

	if c.Credentials == nil {
		return out
	}

	switch c.Credentials.Type {
	case model.CredentialsAPIKey:
		out.Credentials = &aiv1.Connection_ApiKey{ApiKey: &aiv1.ApiKey{ValueSet: c.SecretSet}}
	case model.CredentialsGCPServiceAccount:
		out.Credentials = &aiv1.Connection_GcpServiceAccount{GcpServiceAccount: &aiv1.GcpServiceAccount{
			ProjectId:     c.Credentials.ProjectID,
			ClientEmail:   c.Credentials.ClientEmail,
			PrivateKeyId:  c.Credentials.PrivateKeyID,
			PrivateKeySet: c.SecretSet,
		}}
	case model.CredentialsAzureAD:
		out.Credentials = &aiv1.Connection_AzureAd{AzureAd: &aiv1.AzureAd{
			TenantId:        c.Credentials.TenantID,
			ClientId:        c.Credentials.ClientID,
			ClientSecretSet: c.SecretSet,
		}}
	}

	return out
}
