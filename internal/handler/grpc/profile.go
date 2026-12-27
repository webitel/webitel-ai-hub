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
	profileListFields = projection{"id", "name", "type", "state", "default", "connection", "model"}
	profileGetFields  = projection{
		"id", "name", "type", "state", "default", "connection", "model", "fallback_profile",
		"params", "limits", "embedding_dimensions", "provider_options", "data_policy",
	}

	profileOutputOnly = []string{
		"id", "domain_id", "state", "created_at", "updated_at", "created_by", "updated_by",
	}
)

// ProfileServer serves ai.v1.ProfileService.
type ProfileServer struct {
	aiv1.UnimplementedProfileServiceServer

	service *service.ProfileService
}

func NewProfileServer(profiles *service.ProfileService) *ProfileServer {
	return &ProfileServer{service: profiles}
}

func (s *ProfileServer) ListProfiles(
	ctx context.Context, req *aiv1.ListProfilesRequest,
) (*aiv1.ListProfilesResponse, error) {
	caller, err := auth.FromContext(ctx)
	if err != nil {
		return nil, err
	}

	fields, err := newProjection(&aiv1.Profile{}, req.GetFields(), profileListFields)
	if err != nil {
		return nil, err
	}

	connectionIDs := make([]uuid.UUID, 0, len(req.GetConnectionIds()))

	for _, value := range req.GetConnectionIds() {
		id, err := uuid.Parse(value)
		if err != nil {
			return nil, err
		}

		connectionIDs = append(connectionIDs, id)
	}

	items, next, err := s.service.List(ctx, caller, store.ProfileFilter{
		Name:          req.GetQ(),
		ConnectionIDs: connectionIDs,
		Types:         enumNumbers(req.GetTypes()),
		States:        enumNumbers(req.GetStates()),
		Default:       req.Default,
	}, pageFromProto(req))
	if err != nil {
		return nil, err
	}

	resp := &aiv1.ListProfilesResponse{Items: make([]*aiv1.Profile, 0, len(items)), Next: next}

	for _, item := range items {
		profile, err := profileToProto(item)
		if err != nil {
			return nil, err
		}

		fields.apply(profile)
		resp.Items = append(resp.Items, profile)
	}

	return resp, nil
}

func (s *ProfileServer) GetProfile(
	ctx context.Context, req *aiv1.GetProfileRequest,
) (*aiv1.GetProfileResponse, error) {
	caller, err := auth.FromContext(ctx)
	if err != nil {
		return nil, err
	}

	fields, err := newProjection(&aiv1.Profile{}, req.GetFields(), profileGetFields)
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

	profile, err := profileToProto(item)
	if err != nil {
		return nil, err
	}

	fields.apply(profile)

	return &aiv1.GetProfileResponse{Profile: profile}, nil
}

func (s *ProfileServer) CreateProfile(
	ctx context.Context, req *aiv1.CreateProfileRequest,
) (*aiv1.CreateProfileResponse, error) {
	caller, err := auth.FromContext(ctx)
	if err != nil {
		return nil, err
	}

	in, err := profileFromProto(req.GetProfile())
	if err != nil {
		return nil, err
	}

	created, err := s.service.Create(ctx, caller, in)
	if err != nil {
		return nil, err
	}

	profile, err := profileToProto(created)
	if err != nil {
		return nil, err
	}

	return &aiv1.CreateProfileResponse{Profile: profile}, nil
}

func (s *ProfileServer) UpdateProfile(
	ctx context.Context, req *aiv1.UpdateProfileRequest,
) (*aiv1.UpdateProfileResponse, error) {
	caller, err := auth.FromContext(ctx)
	if err != nil {
		return nil, err
	}

	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, err
	}

	mask, err := updateMask(req.GetProfile(), req.GetXJsonMask(), profileOutputOnly)
	if err != nil {
		return nil, err
	}

	in, err := profileFromProto(req.GetProfile())
	if err != nil {
		return nil, err
	}

	updated, err := s.service.Update(ctx, caller, id, mask, in)
	if err != nil {
		return nil, err
	}

	profile, err := profileToProto(updated)
	if err != nil {
		return nil, err
	}

	return &aiv1.UpdateProfileResponse{Profile: profile}, nil
}

func (s *ProfileServer) EnableProfile(
	ctx context.Context, req *aiv1.EnableProfileRequest,
) (*aiv1.EnableProfileResponse, error) {
	profile, err := s.setState(ctx, req.GetId(), model.StateActive)
	if err != nil {
		return nil, err
	}

	return &aiv1.EnableProfileResponse{Profile: profile}, nil
}

func (s *ProfileServer) DisableProfile(
	ctx context.Context, req *aiv1.DisableProfileRequest,
) (*aiv1.DisableProfileResponse, error) {
	profile, err := s.setState(ctx, req.GetId(), model.StateDisabled)
	if err != nil {
		return nil, err
	}

	return &aiv1.DisableProfileResponse{Profile: profile}, nil
}

func (s *ProfileServer) ArchiveProfile(
	ctx context.Context, req *aiv1.ArchiveProfileRequest,
) (*aiv1.ArchiveProfileResponse, error) {
	profile, err := s.setState(ctx, req.GetId(), model.StateArchived)
	if err != nil {
		return nil, err
	}

	return &aiv1.ArchiveProfileResponse{Profile: profile}, nil
}

func (s *ProfileServer) setState(ctx context.Context, rawID string, state int16) (*aiv1.Profile, error) {
	caller, err := auth.FromContext(ctx)
	if err != nil {
		return nil, err
	}

	id, err := uuid.Parse(rawID)
	if err != nil {
		return nil, err
	}

	updated, err := s.service.SetState(ctx, caller, id, state)
	if err != nil {
		return nil, err
	}

	return profileToProto(updated)
}
