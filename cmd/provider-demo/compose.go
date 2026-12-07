package main

import (
	"net/http"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/trace"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/static"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

// ledgerSize is how many usage records the demo keeps in memory.
const ledgerSize = 500

// demoMaxSessions is how many sessions the demo hub keeps open at once.
const demoMaxSessions = 8

// demoHub is the demo's composition of the future service: the registry of every
// adapter, the profiles the demo cases define and an in-memory ledger. A service
// builds the same thing with a store behind Profiles and Ledger.
type demoHub struct {
	hub       *hub.Hub
	ledger    *static.MemLedger
	reg       *registry.Registry
	providers []string // names, for the registry listing: the registry cannot list itself
	tools     toolHost // what runs the tools the model asks for, traced with the hub
}

// newDemoHub builds the demo hub over the real providers. tp is where its spans
// go; nil traces nothing.
func newDemoHub(tp trace.TracerProvider, opts ...hub.Option) (*demoHub, error) {
	reg, providers, err := newDemoRegistry(tp)
	if err != nil {
		return nil, err
	}

	return newDemoHubOver(reg, providers, tp, opts...), nil
}

// newDemoHubOver assembles the demo hub over a registry: the same wiring for
// the real providers and for the fakes the tests use.
func newDemoHubOver(reg *registry.Registry, providers []string, tp trace.TracerProvider, opts ...hub.Option) *demoHub {
	led := static.NewMemLedger(ledgerSize)

	// The demo cap is small so "too many connections" can be seen; the options
	// the caller passes come last and win.
	opts = append([]hub.Option{hub.WithMaxSessions(demoMaxSessions)}, opts...)

	var env toolEnv

	if tp != nil {
		opts = append([]hub.Option{hub.WithTracerProvider(tp)}, opts...)
		env.HTTP = tracedClient(tp, http.DefaultTransport)
	}

	return &demoHub{
		hub:       hub.New(reg, static.NewProfiles(demoProfiles()), led, opts...),
		ledger:    led,
		reg:       reg,
		providers: providers,
		tools:     newToolHost(tp, env),
	}
}

// sharedTransport is the one transport of every provider client: a clone of the
// default transport, so the adapters have their own pool, with a client span per
// request. The span is a child of the hub's call span, which the adapters pass on
// in the request's context. nil tp traces nothing.
//
// Only what otelhttp records by itself ends up in the span; the adapters add no
// credentials of their own to it. A secret in a header or in a body is not an
// attribute, and TestSecretsStayOutOfSpans is what holds that.
func sharedTransport(tp trace.TracerProvider) http.RoundTripper {
	var rt http.RoundTripper = http.DefaultTransport
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		rt = t.Clone()
	}

	if tp == nil {
		return rt
	}

	return otelhttp.NewTransport(rt, otelhttp.WithTracerProvider(tp))
}

// newDemoRegistry builds the registry of every demo provider and returns their
// names. All adapters share one transport, so they share its connection pool,
// and a service puts its tracing and metrics on it once.
func newDemoRegistry(tp trace.TracerProvider) (*registry.Registry, []string, error) {
	var (
		adapters []registry.Adapter
		names    []string
	)

	rt := sharedTransport(tp)

	for _, p := range demoProviderTable() {
		adapters = append(adapters, p.adapter(rt))
		names = append(names, p.name)
	}

	reg, err := registry.New(adapters...)

	return reg, names, err
}

// demoProfiles defines one profile per demo case, named by the case ID, with
// the case's default model. Keys come with each request.
func demoProfiles() map[string]hub.Target {
	profiles := make(map[string]hub.Target)

	for _, c := range demoCases() {
		profiles[c.ID] = hub.Target{
			Descriptor: aiprovider.Descriptor{Provider: c.Provider, Tier: aiprovider.TierConsumer},
			Endpoint:   aiprovider.Endpoint{EffectiveModel: c.DefaultModel},
		}
	}

	return profiles
}

// Profile names of the demo cases.
func chatProfile(provider string) string  { return provider + ".chat" }
func embedProfile(provider string) string { return provider + ".embed" }

const (
	rerankProfile     = "cohere.rerank"
	transcribeProfile = "cohere.transcribe"
	liveProfile       = "gemini.live"
)
