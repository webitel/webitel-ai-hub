-- +goose Up
-- Enum columns hold numbers of the enums in webitel/protos (ai/v1), without CHECK.
-- Rules between rows (fallback type, depth, data policy, immutable type and
-- connection) are checked by the service in a transaction, see ADR-022.
CREATE TABLE ai.profile (
    id                        uuid        PRIMARY KEY DEFAULT uuidv7(),
    domain_id                 bigint      NOT NULL,
    connection_id             uuid        NOT NULL,
    name                      text        NOT NULL,
    type                      smallint    NOT NULL,
    model_id                  uuid        NOT NULL REFERENCES ai.model (id),
    state                     smallint    NOT NULL DEFAULT 1,
    is_default                boolean     NOT NULL DEFAULT false,
    fallback_profile_id       uuid,
    -- NULL when the client sent none: defaults are applied where the value is read.
    config                    jsonb,
    provider_options          jsonb,
    embedding_dimensions      integer,
    provider_storage_disabled boolean     NOT NULL DEFAULT false,
    content_capture_mode      smallint,
    content_capture_ttl_days  integer,
    created_at                timestamptz NOT NULL DEFAULT now(),
    updated_at                timestamptz NOT NULL DEFAULT now(),
    created_by                bigint,
    updated_by                bigint,
    CONSTRAINT profile_name_uniq UNIQUE (domain_id, name),
    -- Lets the fallback reference (domain_id, id) and stay inside one domain.
    CONSTRAINT profile_domain_id_uniq UNIQUE (domain_id, id),
    CONSTRAINT profile_connection_fk
        FOREIGN KEY (domain_id, connection_id)
        REFERENCES ai.connection (domain_id, id)
        ON DELETE RESTRICT,
    -- The column list matters: a plain SET NULL would also clear domain_id.
    CONSTRAINT profile_fallback_fk
        FOREIGN KEY (domain_id, fallback_profile_id)
        REFERENCES ai.profile (domain_id, id)
        ON DELETE SET NULL (fallback_profile_id),
    CONSTRAINT profile_no_self_fallback_chk
        CHECK (fallback_profile_id IS DISTINCT FROM id),
    CONSTRAINT profile_embedding_dims_chk
        CHECK (type <> 4 OR embedding_dimensions IS NOT NULL),
    CONSTRAINT profile_content_capture_chk
        CHECK (
            (content_capture_mode IS NULL) = (content_capture_ttl_days IS NULL)
            AND (content_capture_ttl_days IS NULL OR content_capture_ttl_days >= 1)
        )
);

COMMENT ON COLUMN ai.profile.type IS
    'ai.v1.CapabilityType: 1 llm, 2 tts, 3 stt, 4 embedding, 5 realtime, 6 reranker';
COMMENT ON COLUMN ai.profile.state IS 'ai.v1.ProfileState: 1 active, 2 disabled, 3 archived';
COMMENT ON COLUMN ai.profile.content_capture_mode IS
    'ai.v1.ContentCaptureMode: 1 all, 2 errors; NULL when Hub does not store content';

-- Under the foreign keys: deleting a connection or a profile must not scan every domain.
CREATE INDEX profile_connection_idx ON ai.profile (domain_id, connection_id);
CREATE INDEX profile_fallback_idx ON ai.profile (domain_id, fallback_profile_id)
    WHERE fallback_profile_id IS NOT NULL;

CREATE UNIQUE INDEX profile_default_uniq
    ON ai.profile (domain_id, type)
    WHERE is_default AND state = 1;

-- +goose Down
DROP TABLE IF EXISTS ai.profile;
