package postgres

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/webitel/webitel-go-kit/infra/pgw"
	"github.com/webitel/webitel-go-kit/pkg/errors"
	"github.com/webitel/webitel-go-kit/pkg/sqlkit/order"

	"github.com/webitel/webitel-ai-hub/internal/model"
	"github.com/webitel/webitel-ai-hub/internal/store"
)

const (
	profileColumns = `t.id, t.domain_id, t.connection_id, t.name, t.type, t.model_id, t.state, t.is_default,
		t.fallback_profile_id, t.config, t.provider_options, t.embedding_dimensions,
		t.provider_storage_disabled, t.content_capture_mode, t.content_capture_ttl_days,
		t.created_at, t.updated_at, t.created_by, t.updated_by`

	// profileSelect reads profiles with the names of the rows they reference.
	profileSelect = `SELECT ` + profileColumns + `,
			c.name AS connection_name, m.name AS model_name, f.name AS fallback_profile_name
		FROM ai.profile t
		JOIN ai.connection c ON c.domain_id = t.domain_id AND c.id = t.connection_id
		JOIN ai.model m ON m.id = t.model_id
		LEFT JOIN ai.profile f ON f.domain_id = t.domain_id AND f.id = t.fallback_profile_id `
)

var (
	errProfileNotFound = errors.NotFound(
		"profile not found",
		errors.WithID("ai_hub.profile.not_found"),
	)

	profileSorter = order.New(order.Columns(map[string]string{
		"name":       "t.name",
		"created_at": "t.created_at",
		"type":       "t.type",
		"state":      "t.state",
	}), order.WithDefaults(order.Field{Name: "name", Dir: order.Asc}), order.WithMaxFields(4))
)

// ProfileStore keeps profiles in ai.profile.
type ProfileStore struct {
	db *pgw.PoolManager
}

// NewProfileStore registers the messages of the table constraints, so it must
// be called before the pool manager starts.
func NewProfileStore(db *pgw.PoolManager) (*ProfileStore, error) {
	err := db.RegisterUniqueViolation("profile_name_uniq", func(cause *pgconn.PgError) error {
		return errors.AlreadyExists(
			"a profile with this name already exists",
			errors.WithID("ai_hub.profile.name_taken"),
			errors.WithCause(cause),
		)
	})
	if err != nil {
		return nil, err
	}

	// ClearDefault runs before every write that sets the flag, so only a
	// concurrent request can still hold it.
	err = db.RegisterUniqueViolation("profile_default_uniq", func(cause *pgconn.PgError) error {
		return errors.Aborted(
			"the default profile was changed by another request; retry the operation",
			errors.WithID("ai_hub.profile.default_conflict"),
			errors.WithCause(cause),
		)
	})
	if err != nil {
		return nil, err
	}

	return &ProfileStore{db: db}, nil
}

func (s *ProfileStore) List(
	ctx context.Context, domainID int64, filter store.ProfileFilter, page store.Page,
) ([]*model.Profile, bool, error) {
	pool, err := s.db.StandbyPreferred()
	if err != nil {
		return nil, false, err
	}

	return getPage[model.Profile](ctx, pool, profileSorter, page, profileSelect+`
		WHERE t.domain_id = @domain_id
			AND (@name::text IS NULL OR t.name ILIKE @name)
			AND (COALESCE(cardinality(@connection_ids::uuid[]), 0) = 0 OR t.connection_id = ANY (@connection_ids))
			AND (COALESCE(cardinality(@types::smallint[]), 0) = 0 OR t.type = ANY (@types))
			AND CASE WHEN COALESCE(cardinality(@states::smallint[]), 0) = 0
				THEN t.state <> @archived ELSE t.state = ANY (@states) END
			AND (@is_default::boolean IS NULL OR t.is_default = @is_default)`,
		pgx.NamedArgs{
			"domain_id":      domainID,
			"name":           namePattern(filter.Name),
			"connection_ids": filter.ConnectionIDs,
			"types":          filter.Types,
			"states":         filter.States,
			"archived":       model.StateArchived,
			"is_default":     filter.Default,
		})
}

func (s *ProfileStore) Get(ctx context.Context, domainID int64, id uuid.UUID) (*model.Profile, error) {
	pool, err := s.db.StandbyPreferred()
	if err != nil {
		return nil, err
	}

	return getProfile(ctx, pool, domainID, id)
}

func (s *ProfileStore) WithinTx(
	ctx context.Context, fn func(ctx context.Context, tx store.ProfileTx) error,
) error {
	pool, err := s.db.Primary()
	if err != nil {
		return err
	}

	return withinTx(ctx, pool, func(tx pgx.Tx) error { return fn(ctx, profileTx{tx: tx}) })
}

func getProfile(ctx context.Context, db querier, domainID int64, id uuid.UUID) (*model.Profile, error) {
	return getOne[model.Profile](ctx, db, errProfileNotFound,
		profileSelect+`WHERE t.domain_id = @domain_id AND t.id = @id`,
		pgx.NamedArgs{"domain_id": domainID, "id": id})
}
