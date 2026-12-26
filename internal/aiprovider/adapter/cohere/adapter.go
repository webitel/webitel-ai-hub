package cohere

import (
	"errors"
	"net/http"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

const providerName = "cohere"

// Consumer returns the Cohere adapter of the consumer tier. Every call goes
// through hc, so hc decides which addresses a base URL may reach: pass the
// client of go-kit infra/transport/httpclient with an egress policy. Its
// response header timeout must cover a whole Generate, because a unary answer
// sends no headers until the model is done.
func Consumer(hc *http.Client) registry.Adapter {
	return newAdapter(aiprovider.TierConsumer, hc)
}

// Enterprise returns the Cohere adapter of the enterprise tier. See Consumer
// for hc.
func Enterprise(hc *http.Client) registry.Adapter {
	return newAdapter(aiprovider.TierEnterprise, hc)
}

// newAdapter offers LLM, embeddings, rerank and the model list. Cohere has no
// text-to-speech and no realtime API; its transcription of finished recordings
// is not wired up.
func newAdapter(tier aiprovider.Tier, hc *http.Client) registry.Adapter {
	f := newFactory(hc)

	return registry.Adapter{
		Descriptor: aiprovider.Descriptor{Provider: providerName, Tier: tier},
		Models: func(ep aiprovider.Endpoint, cred aiprovider.Credential) (aiprovider.ModelsClient, error) {
			// The list needs no model, unlike every other capability.
			return asClient[aiprovider.ModelsClient](f.client(tier, ep, cred))
		},
		LLM:    bind[aiprovider.LLMClient](f, tier),
		Embed:  bind[aiprovider.EmbedClient](f, tier),
		Rerank: bind[aiprovider.RerankClient](f, tier),
	}
}

// bind returns the constructor of a capability that calls one model. The
// constructor validates the connection without any network call.
func bind[C any](f factory, tier aiprovider.Tier) registry.Constructor[C] {
	return func(ep aiprovider.Endpoint, cred aiprovider.Credential) (C, error) {
		if ep.ModelName == "" {
			var zero C

			return zero, aiprovider.InvalidRequest(errors.New("cohere: model is empty"))
		}

		return asClient[C](f.client(tier, ep, cred))
	}
}

// asClient returns c as the capability C. A nil *client must not become a
// non-nil interface.
func asClient[C any](c *client, err error) (C, error) {
	var zero C

	if err != nil {
		return zero, err
	}

	out, ok := any(c).(C)
	if !ok {
		return zero, aiprovider.Failed(errors.New("cohere: client does not implement the requested capability"))
	}

	return out, nil
}
