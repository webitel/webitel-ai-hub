package server

import (
	"go.uber.org/fx"

	discoveryfx "github.com/webitel/webitel-go-kit/infra/discovery/fx"
	"github.com/webitel/webitel-go-kit/infra/health"
	healthfx "github.com/webitel/webitel-go-kit/infra/health/fx"
	otelhealth "github.com/webitel/webitel-go-kit/infra/otel/instrumentation/health"
	pgwfx "github.com/webitel/webitel-go-kit/infra/pgw/fx"
	transportfx "github.com/webitel/webitel-go-kit/infra/transport/fx"
	authfx "github.com/webitel/webitel-go-kit/infra/webitel/auth/fx"

	"github.com/webitel/webitel-ai-hub/config"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
	handler "github.com/webitel/webitel-ai-hub/internal/handler/grpc"
	"github.com/webitel/webitel-ai-hub/internal/model"
	"github.com/webitel/webitel-ai-hub/internal/service"
	"github.com/webitel/webitel-ai-hub/internal/store/postgres"
)

// NewApp builds the server graph. Migrations are not part of it.
func NewApp(cfg *config.Config) *fx.App {
	return fx.New(
		fx.StartTimeout(cfg.Health.StartTimeoutDuration()),
		fx.StopTimeout(cfg.Health.StopTimeoutDuration()),
		fx.Provide(
			func() *config.Config { return cfg },
			ProvideLogger,
			ProvideKitLogger,
			ProvideAuth,
			ProvideCipher,
			ProvideProviderHTTP,
			ProvideAdapters,
			ProvideGoogleTokens,
		),
		// Build the adapters at startup: a wrong egress list must stop the
		// start, not the first call.
		fx.Invoke(func(*registry.Registry) {}),
		healthfx.Module(healthfx.Config{
			HTTPAddr:     cfg.Health.Address,
			StartTimeout: cfg.Health.StartTimeoutDuration(),
		}, health.WithTransport(otelhealth.NewTransport())),
		pgwfx.Module(pgwfx.Config{
			ApplicationName: model.ServiceName,
			DSN:             cfg.Postgres.DSN,
			MaxConns:        cfg.Postgres.MaxOpenConns,
			StandbyDSN:      cfg.Postgres.StandbyDSN,
			RegisterHealth:  true,
		}),
		discoveryfx.Module(discoveryfx.Config{
			Addr:    cfg.Consul.Addr,
			Name:    model.ServiceName,
			Version: model.Version,
			Metadata: map[string]string{
				"commit":         model.Commit,
				"commitDate":     model.CommitDate,
				"branch":         model.Branch,
				"buildTimestamp": model.BuildTimestamp,
			},
		}),
		authfx.Module(authConfig(cfg.Service.Connection), nil),
		transportfx.Server(serverConfig(cfg.Service)),
		postgres.Module,
		service.Module,
		handler.Module,
	)
}
