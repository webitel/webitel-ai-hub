package grpc

import (
	"context"

	"github.com/google/uuid"

	aiv1 "github.com/webitel/webitel-ai-hub/api/ai/v1"
	"github.com/webitel/webitel-ai-hub/internal/model"
	"github.com/webitel/webitel-ai-hub/internal/service"
	"github.com/webitel/webitel-ai-hub/internal/store"
)

var (
	modelListFields = projection{"id", "provider", "tier", "type", "name", "unit_type"}
	modelGetFields  = projection{"id", "provider", "tier", "type", "name", "unit_type", "capabilities", "source"}
)

// ModelServer serves ai.v1.ModelService. The catalog is the same for every domain.
type ModelServer struct {
	aiv1.UnimplementedModelServiceServer

	service *service.ModelService
}

func NewModelServer(models *service.ModelService) *ModelServer {
	return &ModelServer{service: models}
}

func (s *ModelServer) ListModels(
	ctx context.Context, req *aiv1.ListModelsRequest,
) (*aiv1.ListModelsResponse, error) {
	fields, err := newProjection(&aiv1.Model{}, req.GetFields(), modelListFields)
	if err != nil {
		return nil, err
	}

	items, next, err := s.service.List(ctx, store.ModelFilter{
		Provider: req.GetProvider(),
		Tiers:    enumNumbers(req.GetTiers()),
		Types:    enumNumbers(req.GetTypes()),
	}, pageFromProto(req))
	if err != nil {
		return nil, err
	}

	resp := &aiv1.ListModelsResponse{Items: make([]*aiv1.Model, 0, len(items)), Next: next}

	for _, item := range items {
		m, err := modelToProto(item)
		if err != nil {
			return nil, err
		}

		fields.apply(m)
		resp.Items = append(resp.Items, m)
	}

	return resp, nil
}

func (s *ModelServer) GetModel(ctx context.Context, req *aiv1.GetModelRequest) (*aiv1.GetModelResponse, error) {
	fields, err := newProjection(&aiv1.Model{}, req.GetFields(), modelGetFields)
	if err != nil {
		return nil, err
	}

	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, err
	}

	item, err := s.service.Get(ctx, id)
	if err != nil {
		return nil, err
	}

	m, err := modelToProto(item)
	if err != nil {
		return nil, err
	}

	fields.apply(m)

	return &aiv1.GetModelResponse{Model: m}, nil
}

func modelToProto(m *model.Model) (*aiv1.Model, error) {
	capabilities, err := structToProto("capabilities", m.Capabilities)
	if err != nil {
		return nil, err
	}

	return &aiv1.Model{
		Id:           m.ID.String(),
		Provider:     m.Provider,
		Tier:         aiv1.Tier(m.Tier),
		Type:         aiv1.CapabilityType(m.Type),
		Name:         m.Name,
		UnitType:     aiv1.UnitType(m.UnitType),
		Capabilities: capabilities,
		Source:       aiv1.ModelSource(m.Source),
	}, nil
}
