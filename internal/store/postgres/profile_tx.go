package postgres

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/webitel/webitel-ai-hub/internal/model"
)

// profileTx implements store.ProfileTx.
type profileTx struct {
	tx pgx.Tx
}

func (t profileTx) Lock(
	ctx context.Context, domainID int64, ids ...uuid.UUID,
) (map[uuid.UUID]*model.Profile, error) {
	profiles, err := getAll[model.Profile](ctx, t.tx, `SELECT `+profileColumns+`
		FROM ai.profile t
		WHERE t.domain_id = @domain_id AND (t.id = ANY (@ids) OR t.id IN (
			SELECT f.fallback_profile_id FROM ai.profile f WHERE f.domain_id = @domain_id AND f.id = ANY (@ids)))
		ORDER BY t.id
		FOR UPDATE OF t`,
		pgx.NamedArgs{"domain_id": domainID, "ids": ids})
	if err != nil {
		return nil, err
	}

	locked := make(map[uuid.UUID]*model.Profile, len(profiles))
	for _, p := range profiles {
		locked[p.ID] = p
	}

	return locked, nil
}

func (t profileTx) Dependents(ctx context.Context, domainID int64, id uuid.UUID) ([]*model.Profile, error) {
	return getAll[model.Profile](ctx, t.tx, `SELECT `+profileColumns+`
		FROM ai.profile t
		WHERE t.domain_id = @domain_id AND t.fallback_profile_id = @id AND t.state = @active
		ORDER BY t.name`,
		pgx.NamedArgs{"domain_id": domainID, "id": id, "active": model.StateActive})
}

func (t profileTx) Connection(ctx context.Context, domainID int64, id uuid.UUID) (*model.Connection, error) {
	return getConnection(ctx, t.tx, domainID, id, "FOR SHARE")
}

func (t profileTx) Model(ctx context.Context, id uuid.UUID) (*model.Model, error) {
	return getModel(ctx, t.tx, id)
}

func (t profileTx) ClearDefault(ctx context.Context, p *model.Profile) error {
	_, err := t.tx.Exec(ctx, `UPDATE ai.profile
		SET is_default = false, updated_by = @updated_by, updated_at = now()
		WHERE domain_id = @domain_id AND type = @type AND is_default AND state = @active AND id <> @id`,
		pgx.NamedArgs{
			"updated_by": p.UpdatedBy,
			"domain_id":  p.DomainID,
			"type":       p.Type,
			"active":     model.StateActive,
			"id":         p.ID,
		})

	return err
}

func (t profileTx) Create(ctx context.Context, p *model.Profile) (*model.Profile, error) {
	var id uuid.UUID

	err := t.tx.QueryRow(ctx, `INSERT INTO ai.profile
			(domain_id, connection_id, name, type, model_id, state, is_default, fallback_profile_id, config,
			provider_options, embedding_dimensions, provider_storage_disabled, content_capture_mode,
			content_capture_ttl_days, created_by, updated_by)
		VALUES (@domain_id, @connection_id, @name, @type, @model_id, @state, @is_default, @fallback_profile_id, @config,
			@provider_options, @embedding_dimensions, @provider_storage_disabled, @content_capture_mode,
			@content_capture_ttl_days, @created_by, @updated_by)
		RETURNING id`, profileArgs(p)).Scan(&id)
	if err != nil {
		return nil, err
	}

	return getProfile(ctx, t.tx, p.DomainID, id)
}

func (t profileTx) Update(ctx context.Context, p *model.Profile) (*model.Profile, error) {
	_, err := t.tx.Exec(ctx, `UPDATE ai.profile
		SET name = @name, model_id = @model_id, state = @state, is_default = @is_default,
			fallback_profile_id = @fallback_profile_id, config = @config, provider_options = @provider_options,
			embedding_dimensions = @embedding_dimensions, provider_storage_disabled = @provider_storage_disabled,
			content_capture_mode = @content_capture_mode, content_capture_ttl_days = @content_capture_ttl_days,
			updated_by = @updated_by, updated_at = now()
		WHERE domain_id = @domain_id AND id = @id`, profileArgs(p))
	if err != nil {
		return nil, err
	}

	return getProfile(ctx, t.tx, p.DomainID, p.ID)
}

func profileArgs(p *model.Profile) pgx.NamedArgs {
	return pgx.NamedArgs{
		"id":                        p.ID,
		"domain_id":                 p.DomainID,
		"connection_id":             p.ConnectionID,
		"name":                      p.Name,
		"type":                      p.Type,
		"model_id":                  p.ModelID,
		"state":                     p.State,
		"is_default":                p.IsDefault,
		"fallback_profile_id":       p.FallbackProfileID,
		"config":                    p.Config,
		"provider_options":          p.ProviderOptions,
		"embedding_dimensions":      p.EmbeddingDimensions,
		"provider_storage_disabled": p.ProviderStorageDisabled,
		"content_capture_mode":      p.ContentCaptureMode,
		"content_capture_ttl_days":  p.ContentCaptureTTLDays,
		"created_by":                p.CreatedBy,
		"updated_by":                p.UpdatedBy,
	}
}
