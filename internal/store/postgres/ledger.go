package postgres

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"github.com/webitel/webitel-go-kit/infra/pgw"

	"github.com/webitel/webitel-ai-hub/internal/model"
)

const ledgerColumns = `id, domain_id, profile_id, connection_id, mode, type, provider, model_name,
	conversation_id, source, fallback_from_id, started_at, duration_ms, status,
	input_tokens, output_tokens, cached_input_tokens, cache_write_tokens, reasoning_tokens,
	audio_ms, characters, rerank_search_units, request_content, response_content, content_expire_at`

// LedgerStore keeps the calls to providers in ai.ledger.
type LedgerStore struct {
	db *pgw.PoolManager
}

func NewLedgerStore(db *pgw.PoolManager) *LedgerStore {
	return &LedgerStore{db: db}
}

func (s *LedgerStore) Insert(ctx context.Context, records []*model.LedgerRecord) error {
	pool, err := s.db.Primary()
	if err != nil {
		return err
	}

	batch, err := json.Marshal(records)
	if err != nil {
		return err
	}

	_, err = pool.Exec(ctx, `INSERT INTO ai.ledger (`+ledgerColumns+`)
		SELECT `+ledgerColumns+` FROM json_populate_recordset(NULL::ai.ledger, @batch::json)
		ON CONFLICT (id) DO NOTHING`, pgx.NamedArgs{"batch": string(batch)})

	return err
}

func (s *LedgerStore) EraseExpiredContent(ctx context.Context, limit int) (int64, error) {
	pool, err := s.db.Primary()
	if err != nil {
		return 0, err
	}

	tag, err := pool.Exec(ctx, `UPDATE ai.ledger t
		SET request_content = NULL, response_content = NULL, content_expire_at = NULL
		WHERE t.id = ANY (ARRAY(
			SELECT id FROM ai.ledger WHERE content_expire_at <= now()
			ORDER BY content_expire_at LIMIT @limit FOR UPDATE SKIP LOCKED
		))`, pgx.NamedArgs{"limit": limit})
	if err != nil {
		return 0, err
	}

	return tag.RowsAffected(), nil
}
