package service

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
	"github.com/webitel/webitel-ai-hub/internal/model"
	"github.com/webitel/webitel-ai-hub/internal/store"
)

// modelProbeTimeout keeps a slow provider from holding up the save of a profile.
const modelProbeTimeout = 10 * time.Second

// ModelProbe asks a provider whether a connection can use a model: the catalog
// does not know the regions and the access of each key.
type ModelProbe struct {
	connections store.ConnectionStore
	models      store.ModelStore
	connector   *Connector
	adapters    *registry.Registry
	log         *slog.Logger
}

func NewModelProbe(
	connections store.ConnectionStore, models store.ModelStore, connector *Connector,
	adapters *registry.Registry, log *slog.Logger,
) *ModelProbe {
	return &ModelProbe{
		connections: connections, models: models, connector: connector, adapters: adapters, log: log,
	}
}

// Check fails only when the provider answered and does not list the model. A
// provider that cannot be asked does not block the save. A wrong reference is
// left to the transaction that saves the profile.
func (p *ModelProbe) Check(ctx context.Context, domainID int64, connectionID, modelID uuid.UUID) error {
	conn, err := p.connections.GetSealed(ctx, domainID, connectionID)
	if err != nil {
		return ignoreNotFound(err)
	}

	m, err := p.models.Get(ctx, modelID)
	if err != nil {
		return ignoreNotFound(err)
	}

	// The enterprise surfaces have no list of what the account can use: Vertex
	// lists all models of Google and Azure needs another API.
	if !conn.Enabled || conn.Tier != model.TierConsumer || conn.Provider != m.Provider || conn.Tier != m.Tier {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, modelProbeTimeout)
	defer cancel()

	listed, err := p.list(ctx, conn)
	if errors.Is(err, registry.ErrUnsupported) {
		return nil
	}

	if err != nil {
		p.log.WarnContext(ctx, "the model of a profile was not checked with the provider",
			"connection_id", conn.ID, "provider", conn.Provider, "error", err)

		return nil
	}

	if slices.ContainsFunc(listed, func(l aiprovider.Model) bool { return l.Name == m.Name }) {
		return nil
	}

	return errors.FailedPrecondition("the provider does not offer this model to the connection",
		errors.WithID("ai_hub.profile.model_unavailable"), errors.WithValue("model", m.Name))
}

func (p *ModelProbe) list(ctx context.Context, conn *model.Connection) ([]aiprovider.Model, error) {
	target, err := p.connector.Target(ctx, conn)
	if err != nil {
		return nil, err
	}

	client, err := p.adapters.Models(target.Descriptor, target.Endpoint, target.Credential)
	if err != nil {
		return nil, err
	}

	return client.ListModels(ctx)
}

func ignoreNotFound(err error) error {
	if errors.Code(err) == codes.NotFound {
		return nil
	}

	return err
}
