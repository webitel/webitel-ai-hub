-- +goose Up
-- Enum columns are smallint holding the numbers of the enums in webitel/protos
-- (ai/v1). The set of values is not checked here: the service knows it, and a new
-- value must not need a migration. Provider, tier and mode are immutable, and
-- rules such as which credentials a provider accepts, are checked by the service.
CREATE TABLE ai.connection (
    id          uuid        PRIMARY KEY DEFAULT uuidv7(),
    domain_id   bigint      NOT NULL,
    name        text        NOT NULL,
    provider    text        NOT NULL,
    tier        smallint    NOT NULL,
    mode        smallint    NOT NULL,
    credentials jsonb,
    secret      bytea,
    base_url    text,
    region      text,
    enabled     boolean     NOT NULL DEFAULT true,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    created_by  bigint,
    updated_by  bigint,
    CONSTRAINT connection_name_uniq UNIQUE (domain_id, name),
    -- Lets ai.profile reference (domain_id, id) and stay inside one domain.
    CONSTRAINT connection_domain_id_uniq UNIQUE (domain_id, id)
);

COMMENT ON COLUMN ai.connection.tier IS 'ai.v1.Tier: 1 consumer, 2 enterprise';
COMMENT ON COLUMN ai.connection.mode IS 'ai.v1.ConnectionMode: 1 resold, 2 byok, 3 byom';
COMMENT ON COLUMN ai.connection.credentials IS
    'Non-secret part of the credentials: {"type": "api_key" | "gcp_service_account" | "azure_ad", ...}. NULL when the connection has no authentication.';
COMMENT ON COLUMN ai.connection.secret IS
    'The single encrypted secret: api_key value, GCP private_key or Azure client_secret. NULL when there is none.';
COMMENT ON COLUMN ai.connection.region IS 'Provider-specific region understood by the adapter; NULL when the provider has none.';

-- +goose Down
DROP TABLE IF EXISTS ai.connection;
