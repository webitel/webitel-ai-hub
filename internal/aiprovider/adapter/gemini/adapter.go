package gemini

import (
	"context"
	"errors"
	"net/http"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

// Adapter registers Gemini for both tiers: the consumer API (consumer) and
// Vertex AI (enterprise). It offers LLM, embeddings, TTS and realtime. Gemini
// has no speech-to-text API outside Live, so STT and batch transcription are
// not registered; live transcripts come from the realtime session.
type Adapter struct {
	factory factory
	connect func(ctx context.Context, cfg *genai.ClientConfig) (sdk, error)
}

// Option configures New.
type Option func(*Adapter)

// WithTransport sets the HTTP transport shared by every call. Use it to set
// timeouts, proxies and connection limits once.
func WithTransport(rt http.RoundTripper) Option {
	return func(a *Adapter) { a.factory = newFactory(rt) }
}

// New returns the Gemini adapter.
func New(opts ...Option) *Adapter {
	a := &Adapter{factory: newFactory(nil), connect: connectSDK}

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
		registry.Register[aiprovider.TTSClient](r, d, bind[aiprovider.TTSClient](a, tier))
		registry.Register[aiprovider.RealtimeClient](r, d, bind[aiprovider.RealtimeClient](a, tier))
	}
}

// bind returns the constructor of capability C for one tier. The constructor
// validates the connection and builds an SDK client without any network call.
func bind[C any](a *Adapter, tier aiprovider.Tier) func(aiprovider.Endpoint, aiprovider.Credential) (C, error) {
	return func(ep aiprovider.Endpoint, cred aiprovider.Credential) (C, error) {
		var zero C

		cfg, err := a.factory.config(tier, ep, cred)
		if err != nil {
			return zero, err
		}

		// The SDK uses the context only to look up default credentials, which
		// config never leaves to it.
		s, err := a.connect(context.Background(), cfg)
		if err != nil {
			return zero, mapError(err)
		}

		c, ok := any(&client{tier: tier, ep: ep, sdk: s}).(C)
		if !ok {
			return zero, aiprovider.Failed(errors.New("gemini: client does not implement the requested capability"))
		}

		return c, nil
	}
}

func connectSDK(ctx context.Context, cfg *genai.ClientConfig) (sdk, error) {
	gc, err := genai.NewClient(ctx, cfg)
	if err != nil {
		return sdk{}, err
	}

	return sdk{models: gc.Models, live: sdkLive{live: gc.Live}}, nil
}

// sdkLive adapts the SDK's Live to liveConnector.
type sdkLive struct {
	live *genai.Live
}

func (l sdkLive) Connect(ctx context.Context, model string, cfg *genai.LiveConnectConfig) (liveConn, error) {
	session, err := l.live.Connect(ctx, model, cfg)
	if err != nil {
		return nil, err
	}

	return session, nil
}

var _ registry.Adapter = (*Adapter)(nil)
