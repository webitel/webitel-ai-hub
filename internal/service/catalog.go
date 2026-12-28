package service

import (
	"context"

	"github.com/google/uuid"

	"github.com/webitel/webitel-ai-hub/internal/model"
	"github.com/webitel/webitel-ai-hub/internal/store"
)

// ModelService reads the global model catalog.
type ModelService struct {
	store store.ModelStore
}

func NewModelService(models store.ModelStore) *ModelService {
	return &ModelService{store: models}
}

func (s *ModelService) List(
	ctx context.Context, filter store.ModelFilter, page store.Page,
) ([]*model.Model, bool, error) {
	return s.store.List(ctx, filter, page)
}

func (s *ModelService) Get(ctx context.Context, id uuid.UUID) (*model.Model, error) {
	return s.store.Get(ctx, id)
}
