-- +goose Up
CREATE TABLE ai_hub.ai_profile (
    id                   uuid        PRIMARY KEY DEFAULT uuidv7(),
    domain_id            bigint      NOT NULL,
    connection_id        uuid        NOT NULL,
    name                 text        NOT NULL,
    kind                 text        NOT NULL,
    model_id             text        NOT NULL,
    model_class          text        NOT NULL,
    state                text        NOT NULL DEFAULT 'active',
    is_default           boolean     NOT NULL DEFAULT false,
    fallback_profile_id  uuid,
    config               jsonb       NOT NULL DEFAULT '{"schema_version":1,"params":{},"limits":{}}'::jsonb,
    embedding_dimensions integer,
    provider_options     jsonb       NOT NULL DEFAULT '{}'::jsonb,
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now(),
    created_by           bigint,
    updated_by           bigint,
    CONSTRAINT ai_profile_name_uniq UNIQUE (domain_id, name),
    -- Needed for composite FKs (connection + self-fallback) scoped by tenant.
    CONSTRAINT ai_profile_domain_id_uniq UNIQUE (domain_id, id),
    CONSTRAINT ai_profile_connection_fk
        FOREIGN KEY (domain_id, connection_id)
        REFERENCES ai_hub.ai_connection (domain_id, id)
        ON DELETE RESTRICT,
    CONSTRAINT ai_profile_fallback_fk
        FOREIGN KEY (domain_id, fallback_profile_id)
        REFERENCES ai_hub.ai_profile (domain_id, id)
        ON DELETE SET NULL,
    CONSTRAINT ai_profile_kind_chk
        CHECK (kind IN ('llm', 'tts', 'stt', 'embedding', 'realtime', 'reranker')),
    CONSTRAINT ai_profile_state_chk CHECK (state IN ('active', 'disabled', 'archived')),
    CONSTRAINT ai_profile_no_self_fallback_chk
        CHECK (fallback_profile_id IS DISTINCT FROM id),
    CONSTRAINT ai_profile_embedding_dims_chk
        CHECK (kind <> 'embedding' OR embedding_dimensions IS NOT NULL)
);

CREATE UNIQUE INDEX ai_profile_default_uniq
    ON ai_hub.ai_profile (domain_id, kind)
    WHERE is_default AND state = 'active';

-- +goose StatementBegin
CREATE FUNCTION ai_hub.ai_profile_fallback_depth_guard()
RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    target_kind text;
    target_fallback uuid;
BEGIN
    IF NEW.fallback_profile_id IS NULL THEN
        RETURN NEW;
    END IF;

    -- Lock both endpoints in id order so concurrent ra→rb / rb→ra cannot both pass.
    IF TG_OP = 'UPDATE' THEN
        IF NEW.id < NEW.fallback_profile_id THEN
            PERFORM 1 FROM ai_hub.ai_profile WHERE id = NEW.id FOR UPDATE;
            PERFORM 1 FROM ai_hub.ai_profile WHERE id = NEW.fallback_profile_id FOR UPDATE;
        ELSE
            PERFORM 1 FROM ai_hub.ai_profile WHERE id = NEW.fallback_profile_id FOR UPDATE;
            PERFORM 1 FROM ai_hub.ai_profile WHERE id = NEW.id FOR UPDATE;
        END IF;
    ELSE
        -- INSERT: source row is not visible yet; lock only the target.
        PERFORM 1 FROM ai_hub.ai_profile WHERE id = NEW.fallback_profile_id FOR UPDATE;
    END IF;

    SELECT kind, fallback_profile_id
      INTO target_kind, target_fallback
      FROM ai_hub.ai_profile
     WHERE id = NEW.fallback_profile_id;

    IF NOT FOUND THEN
        -- Missing target is rejected by ai_profile_fallback_fk.
        RETURN NEW;
    END IF;

    IF target_kind IS DISTINCT FROM NEW.kind THEN
        RAISE EXCEPTION 'fallback profile must have the same kind (profile %)', NEW.id
            USING ERRCODE = 'check_violation';
    END IF;

    IF target_fallback IS NOT NULL THEN
        RAISE EXCEPTION 'fallback chain deeper than one hop (profile %)', NEW.id
            USING ERRCODE = 'check_violation';
    END IF;

    IF EXISTS (
        SELECT 1 FROM ai_hub.ai_profile WHERE fallback_profile_id = NEW.id
    ) THEN
        RAISE EXCEPTION 'profile % is a fallback target and cannot have its own fallback', NEW.id
            USING ERRCODE = 'check_violation';
    END IF;

    RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER ai_profile_fallback_depth
    BEFORE INSERT OR UPDATE OF fallback_profile_id ON ai_hub.ai_profile
    FOR EACH ROW EXECUTE FUNCTION ai_hub.ai_profile_fallback_depth_guard();

-- +goose Down
DROP TRIGGER IF EXISTS ai_profile_fallback_depth ON ai_hub.ai_profile;
DROP FUNCTION IF EXISTS ai_hub.ai_profile_fallback_depth_guard();
DROP INDEX IF EXISTS ai_hub.ai_profile_default_uniq;
DROP TABLE IF EXISTS ai_hub.ai_profile;
