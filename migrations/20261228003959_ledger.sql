-- +goose Up
-- One row is one call to a provider; a fallback call has a row of its own.
-- There are no foreign keys: the rows outlive the profiles and connections.
CREATE TABLE ai.ledger (
    -- Made by the service at the start of the call, so a repeated insert is a duplicate.
    id                  uuid        PRIMARY KEY,
    domain_id           bigint      NOT NULL,
    profile_id          uuid        NOT NULL,
    connection_id       uuid        NOT NULL,
    mode                smallint    NOT NULL,
    type                smallint    NOT NULL,
    provider            text        NOT NULL,
    model_name          text        NOT NULL,
    conversation_id     text,
    source              text        NOT NULL,
    prompt_id           uuid,
    prompt_version      integer,
    fallback_from_id    uuid,
    started_at          timestamptz NOT NULL,
    duration_ms         integer     NOT NULL,
    status              text        NOT NULL,
    input_tokens        bigint      NOT NULL,
    output_tokens       bigint      NOT NULL,
    cached_input_tokens bigint      NOT NULL,
    cache_write_tokens  bigint      NOT NULL,
    reasoning_tokens    bigint      NOT NULL,
    audio_ms            bigint      NOT NULL,
    characters          bigint      NOT NULL,
    rerank_search_units bigint      NOT NULL,
    raw_cost_usd        numeric,
    request_content     text,
    response_content    text,
    content_expire_at   timestamptz,
    CONSTRAINT ledger_content_expire_chk
        CHECK (content_expire_at IS NOT NULL OR (request_content IS NULL AND response_content IS NULL))
);

COMMENT ON COLUMN ai.ledger.mode IS 'ai.v1.ConnectionMode at the time of the call';
COMMENT ON COLUMN ai.ledger.type IS
    'ai.v1.CapabilityType: 1 llm, 2 tts, 3 stt, 4 embedding, 5 realtime, 6 reranker';
COMMENT ON COLUMN ai.ledger.fallback_from_id IS 'The failed call this one replaced';
COMMENT ON COLUMN ai.ledger.status IS
    'ok or the class of the error: failed, timeout, quota_exceeded, content_filtered, auth_failed, canceled and so on';
COMMENT ON COLUMN ai.ledger.raw_cost_usd IS 'NULL when the price is not known';
COMMENT ON COLUMN ai.ledger.request_content IS
    'Body sent to the provider, only when data_policy of the profile allows it; erased after content_expire_at';

CREATE INDEX ledger_domain_started_idx ON ai.ledger (domain_id, started_at);
CREATE INDEX ledger_content_expire_idx ON ai.ledger (content_expire_at) WHERE content_expire_at IS NOT NULL;

-- Reports read the view: the content of calls can hold personal data.
CREATE VIEW ai.ledger_report AS
SELECT id, domain_id, profile_id, connection_id, mode, type, provider, model_name, conversation_id, source,
       prompt_id, prompt_version, fallback_from_id, started_at, duration_ms, status, input_tokens, output_tokens,
       cached_input_tokens, cache_write_tokens, reasoning_tokens, audio_ms, characters, rerank_search_units,
       raw_cost_usd
FROM ai.ledger;

-- +goose Down
DROP VIEW IF EXISTS ai.ledger_report;
DROP TABLE IF EXISTS ai.ledger;
