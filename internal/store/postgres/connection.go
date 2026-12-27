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

const connectionColumns = `t.id, t.domain_id, t.name, t.provider, t.tier, t.mode, t.credentials,
	t.secret IS NOT NULL AS secret_set, t.base_url, t.region, t.enabled,
	t.created_at, t.updated_at, t.created_by, t.updated_by`

var (
	errConnectionNotFound = errors.NotFound(
		"connection not found",
		errors.WithID("ai_hub.connection.not_found"),
	)

	connectionSorter = order.New(order.Columns(map[string]string{
		"name":       "t.name",
		"created_at": "t.created_at",
		"provider":   "t.provider",
		"enabled":    "t.enabled",
	}), order.WithDefaults(order.Field{Name: "name", Dir: order.Asc}), order.WithMaxFields(4))
)

// ConnectionStore keeps connections in ai.connection.
type ConnectionStore struct {
	db *pgw.PoolManager
}

// NewConnectionStore registers the messages of the table constraints, so it
// must be called before the pool manager starts.
func NewConnectionStore(db *pgw.PoolManager) (*ConnectionStore, error) {
	err := db.RegisterUniqueViolation("connection_name_uniq", func(cause *pgconn.PgError) error {
		return errors.AlreadyExists(
			"a connection with this name already exists",
			errors.WithID("ai_hub.connection.name_taken"),
			errors.WithCause(cause),
		)
	})
	if err != nil {
		return nil, err
	}

	return &ConnectionStore{db: db}, nil
}

func (s *ConnectionStore) List(
	ctx context.Context, domainID int64, filter store.ConnectionFilter, page store.Page,
) ([]*model.Connection, bool, error) {
	pool, err := s.db.StandbyPreferred()
	if err != nil {
		return nil, false, err
	}

	return getPage[model.Connection](ctx, pool, connectionSorter, page, `SELECT `+connectionColumns+`
		FROM ai.connection t
		WHERE t.domain_id = @domain_id
			AND (@name::text IS NULL OR t.name ILIKE @name)
			AND (@provider::text IS NULL OR t.provider = @provider)
			AND (COALESCE(cardinality(@modes::smallint[]), 0) = 0 OR t.mode = ANY (@modes))
			AND (COALESCE(cardinality(@tiers::smallint[]), 0) = 0 OR t.tier = ANY (@tiers))
			AND (@enabled::boolean IS NULL OR t.enabled = @enabled)`,
		pgx.NamedArgs{
			"domain_id": domainID,
			"name":      namePattern(filter.Name),
			"provider":  nullable(filter.Provider),
			"modes":     filter.Modes,
			"tiers":     filter.Tiers,
			"enabled":   filter.Enabled,
		})
}

func (s *ConnectionStore) Get(ctx context.Context, domainID int64, id uuid.UUID) (*model.Connection, error) {
	pool, err := s.db.StandbyPreferred()
	if err != nil {
		return nil, err
	}

	return getConnection(ctx, pool, domainID, id, "")
}

func (s *ConnectionStore) GetSealed(ctx context.Context, domainID int64, id uuid.UUID) (*model.Connection, error) {
	pool, err := s.db.StandbyPreferred()
	if err != nil {
		return nil, err
	}

	type sealed struct {
		model.Connection

		Secret []byte `db:"secret"`
	}

	row, err := getOne[sealed](ctx, pool, errConnectionNotFound, `SELECT `+connectionColumns+`, t.secret
		FROM ai.connection t
		WHERE t.domain_id = @domain_id AND t.id = @id`,
		pgx.NamedArgs{"domain_id": domainID, "id": id})
	if err != nil {
		return nil, err
	}

	row.EncryptedSecret = row.Secret

	return &row.Connection, nil
}

func (s *ConnectionStore) Create(ctx context.Context, conn *model.Connection) (*model.Connection, error) {
	pool, err := s.db.Primary()
	if err != nil {
		return nil, err
	}

	return getOne[model.Connection](ctx, pool, errConnectionNotFound, `INSERT INTO ai.connection AS t
			(domain_id, name, provider, tier, mode, credentials, secret, base_url, region, enabled, created_by, updated_by)
		VALUES (@domain_id, @name, @provider, @tier, @mode, @credentials, @secret, @base_url, @region, @enabled,
			@created_by, @updated_by)
		RETURNING `+connectionColumns, connectionArgs(conn))
}

func (s *ConnectionStore) Update(
	ctx context.Context, domainID int64, id uuid.UUID, change func(*model.Connection) error,
) (*model.Connection, error) {
	pool, err := s.db.Primary()
	if err != nil {
		return nil, err
	}

	var updated *model.Connection

	err = withinTx(ctx, pool, func(tx pgx.Tx) error {
		conn, err := getConnection(ctx, tx, domainID, id, "FOR UPDATE")
		if err != nil {
			return err
		}

		if err := change(conn); err != nil {
			return err
		}

		updated, err = getOne[model.Connection](ctx, tx, errConnectionNotFound, `UPDATE ai.connection t
			SET name = @name, credentials = @credentials, secret = COALESCE(@secret, t.secret),
				base_url = @base_url, region = @region, enabled = @enabled,
				updated_by = @updated_by, updated_at = now()
			WHERE t.domain_id = @domain_id AND t.id = @id
			RETURNING `+connectionColumns, connectionArgs(conn))

		return err
	})

	return updated, err
}

// getConnection reads one connection; lock is the row lock clause, if any.
func getConnection(
	ctx context.Context, db querier, domainID int64, id uuid.UUID, lock string,
) (*model.Connection, error) {
	return getOne[model.Connection](ctx, db, errConnectionNotFound, `SELECT `+connectionColumns+`
		FROM ai.connection t
		WHERE t.domain_id = @domain_id AND t.id = @id `+lock,
		pgx.NamedArgs{"domain_id": domainID, "id": id})
}

func connectionArgs(conn *model.Connection) pgx.NamedArgs {
	return pgx.NamedArgs{
		"id":          conn.ID,
		"domain_id":   conn.DomainID,
		"name":        conn.Name,
		"provider":    conn.Provider,
		"tier":        conn.Tier,
		"mode":        conn.Mode,
		"credentials": conn.Credentials,
		"secret":      conn.EncryptedSecret,
		"base_url":    conn.BaseURL,
		"region":      conn.Region,
		"enabled":     conn.Enabled,
		"created_by":  conn.CreatedBy,
		"updated_by":  conn.UpdatedBy,
	}
}
