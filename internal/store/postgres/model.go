package postgres

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/webitel/webitel-go-kit/infra/pgw"
	"github.com/webitel/webitel-go-kit/pkg/errors"
	"github.com/webitel/webitel-go-kit/pkg/sqlkit/order"

	"github.com/webitel/webitel-ai-hub/internal/model"
	"github.com/webitel/webitel-ai-hub/internal/store"
)

const modelColumns = `t.id, t.provider, t.tier, t.type, t.name, t.unit_type, t.capabilities, t.source`

var (
	errModelNotFound = errors.NotFound(
		"model not found",
		errors.WithID("ai_hub.model.not_found"),
	)

	modelSorter = order.New(order.Columns(map[string]string{
		"provider": "t.provider",
		"name":     "t.name",
		"type":     "t.type",
	}), order.WithDefaults(
		order.Field{Name: "provider", Dir: order.Asc},
		order.Field{Name: "name", Dir: order.Asc},
	))
)

// ModelStore reads the model catalog from ai.model.
type ModelStore struct {
	db *pgw.PoolManager
}

func NewModelStore(db *pgw.PoolManager) *ModelStore {
	return &ModelStore{db: db}
}

func (s *ModelStore) List(
	ctx context.Context, filter store.ModelFilter, page store.Page,
) ([]*model.Model, bool, error) {
	pool, err := s.db.StandbyPreferred()
	if err != nil {
		return nil, false, err
	}

	return getPage[model.Model](ctx, pool, modelSorter, page, `SELECT `+modelColumns+`
		FROM ai.model t
		WHERE (@provider::text IS NULL OR t.provider = @provider)
			AND (COALESCE(cardinality(@tiers::smallint[]), 0) = 0 OR t.tier = ANY (@tiers))
			AND (COALESCE(cardinality(@types::smallint[]), 0) = 0 OR t.type = ANY (@types))`,
		pgx.NamedArgs{
			"provider": nullable(filter.Provider),
			"tiers":    filter.Tiers,
			"types":    filter.Types,
		})
}

func (s *ModelStore) Get(ctx context.Context, id uuid.UUID) (*model.Model, error) {
	pool, err := s.db.StandbyPreferred()
	if err != nil {
		return nil, err
	}

	return getModel(ctx, pool, id)
}

func getModel(ctx context.Context, db querier, id uuid.UUID) (*model.Model, error) {
	return getOne[model.Model](ctx, db, errModelNotFound,
		`SELECT `+modelColumns+` FROM ai.model t WHERE t.id = @id`, pgx.NamedArgs{"id": id})
}
