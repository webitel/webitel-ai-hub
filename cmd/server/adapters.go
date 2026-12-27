package server

import (
	"context"
	"time"

	"go.uber.org/fx"

	"github.com/webitel/webitel-go-kit/infra/transport/egress"
	"github.com/webitel/webitel-go-kit/infra/transport/httpclient"
	"github.com/webitel/webitel-go-kit/pkg/logging"

	"github.com/webitel/webitel-ai-hub/config"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/adapter/cohere"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/adapter/gemini"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/capture"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/credential/gcp"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
	"github.com/webitel/webitel-ai-hub/internal/service"
)

// googleTokenIdle is how long the token source keeps the key of a service
// account that nobody uses.
const googleTokenIdle = time.Hour

// ProvideProviderHTTP is the client of every call to a provider. A domain admin
// sets the address of a connection, so the egress policy checks where it leads.
// Retries stay off: they belong to the runtime, which also records them.
func ProvideProviderHTTP(cfg *config.Config, log *logging.Logger) (*httpclient.Client, error) {
	allow, err := egress.ParseAllow(cfg.Provider.EgressAllow)
	if err != nil {
		return nil, err
	}

	return httpclient.New(
		httpclient.Config{ResponseHeaderTimeout: cfg.Provider.ResponseTimeoutDuration()},
		httpclient.WithEgressPolicy(egress.Policy{Allow: allow}),
		httpclient.WithProxy(httpclient.FromEnvironment()),
		httpclient.WithLogger(log),
	)
}

// ProvideAdapters registers an adapter for every provider and tier the service
// can call.
func ProvideAdapters(client *httpclient.Client) (*registry.Registry, error) {
	provider := *client.Client
	provider.Transport = capture.NewTransport(client.Transport)

	return registry.New(
		gemini.Consumer(&provider),
		gemini.Enterprise(&provider),
		cohere.Consumer(&provider),
	)
}

// ProvideGoogleTokens issues the access tokens of Google service accounts and
// forgets the accounts that are no longer used.
func ProvideGoogleTokens(client *httpclient.Client, lc fx.Lifecycle) service.GoogleTokens {
	tokens := gcp.New(gcp.WithTransport(client.Transport))
	done := make(chan struct{})

	lc.Append(fx.StartStopHook(
		func() {
			go func() {
				ticker := time.NewTicker(googleTokenIdle)
				defer ticker.Stop()

				for {
					select {
					case <-ticker.C:
						tokens.EvictIdle(googleTokenIdle)
					case <-done:
						return
					}
				}
			}()
		},
		func(context.Context) { close(done) },
	))

	return tokens
}
