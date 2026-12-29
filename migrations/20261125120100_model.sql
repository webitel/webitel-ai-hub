-- +goose Up
-- Global catalog of provider models; it has no domain_id. Enum columns hold
-- numbers of the enums in webitel/protos (ai/v1), without CHECK, as in ai.connection.
CREATE TABLE ai.model (
    id           uuid     PRIMARY KEY DEFAULT uuidv7(),
    provider     text     NOT NULL,
    tier         smallint NOT NULL,
    type         smallint NOT NULL,
    name         text     NOT NULL,
    unit_type    smallint NOT NULL,
    capabilities jsonb    NOT NULL DEFAULT '{}'::jsonb,
    source       smallint NOT NULL DEFAULT 1,
    CONSTRAINT model_natural_key_uniq UNIQUE (provider, tier, type, name)
);

COMMENT ON COLUMN ai.model.tier IS 'ai.v1.Tier: 1 consumer, 2 enterprise';
COMMENT ON COLUMN ai.model.type IS
    'ai.v1.CapabilityType: 1 llm, 2 tts, 3 stt, 4 embedding, 5 realtime, 6 reranker';
COMMENT ON COLUMN ai.model.unit_type IS
    'ai.v1.UnitType: 1 tokens, 2 characters, 3 audio_ms, 4 search_units';
COMMENT ON COLUMN ai.model.source IS 'ai.v1.ModelSource: 1 seed, 2 hub_sync, 3 manual';

-- +goose Down
DROP TABLE IF EXISTS ai.model;
