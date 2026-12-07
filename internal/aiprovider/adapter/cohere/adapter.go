package cohere

import (
	"errors"
	"net/http"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

const providerName = "cohere"

// Adapter registers Cohere for both tiers. It offers LLM, embeddings, rerank
// and transcription of finished recordings. Cohere has no text-to-speech and no
// realtime API, and its transcription endpoint takes a whole file, so the
// streaming STT port is not registered.
type Adapter struct {
	factory factory
}

// Option configures New.
type Option func(*Adapter)

// WithTransport sets the HTTP transport shared by every call. Use it to set
// timeouts, proxies and connection limits once.
func WithTransport(rt http.RoundTripper) Option {
	return func(a *Adapter) { a.factory = newFactory(rt) }
}

// New returns the Cohere adapter.
func New(opts ...Option) *Adapter {
	a := &Adapter{factory: newFactory(nil)}

	for _, o := range opts {
		o(a)
	}

	return a
}

// Register implements registry.Adapter.
func (a *Adapter) Register(r *registry.Registrar) {
	for _, tier := range []aiprovider.Tier{aiprovider.TierConsumer, aiprovider.TierEnterprise} {
		d := aiprovider.Descriptor{Provider: providerName, Tier: tier}

		registry.Register[aiprovider.LLMClient](r, d, bind[aiprovider.LLMClient](a, tier))
		registry.Register[aiprovider.EmbedClient](r, d, bind[aiprovider.EmbedClient](a, tier))
		registry.Register[aiprovider.RerankClient](r, d, bind[aiprovider.RerankClient](a, tier))
		registry.Register[aiprovider.TranscribeClient](r, d, bind[aiprovider.TranscribeClient](a, tier))
	}
}

// bind returns the constructor of capability C for one tier. The constructor
// validates the connection and builds an SDK client without any network call.
func bind[C any](a *Adapter, tier aiprovider.Tier) func(aiprovider.Endpoint, aiprovider.Credential) (C, error) {
	return func(ep aiprovider.Endpoint, cred aiprovider.Credential) (C, error) {
		var zero C

		api, err := a.factory.api(tier, ep, cred)
		if err != nil {
			return zero, err
		}

		c, ok := any(&client{model: ep.EffectiveModel, ep: ep, api: api}).(C)
		if !ok {
			return zero, aiprovider.Failed(errors.New("cohere: client does not implement the requested capability"))
		}

		return c, nil
	}
}

var _ registry.Adapter = (*Adapter)(nil)
