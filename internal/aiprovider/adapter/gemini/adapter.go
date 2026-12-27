package gemini

import (
	"context"
	"errors"
	"net/http"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

// Consumer returns the adapter of the Gemini API. Every REST call goes through
// hc, so hc decides which addresses a base URL may reach: pass the client of
// go-kit infra/transport/httpclient with an egress policy. Its response header
// timeout must cover a whole Generate, because a unary answer sends no headers
// until the model is done. Live does not use hc, see openLive.
func Consumer(hc *http.Client) registry.Adapter {
	return newAdapter(aiprovider.TierConsumer, hc, connectSDK)
}

// Enterprise returns the adapter of Agent Platform (formerly Vertex AI; the SDK
// and the host keep the old names). See Consumer for hc.
func Enterprise(hc *http.Client) registry.Adapter {
	return newAdapter(aiprovider.TierEnterprise, hc, connectSDK)
}

// connector builds the SDK client of one call.
type connector func(ctx context.Context, cfg *genai.ClientConfig) (sdk, error)

// newAdapter offers LLM, embeddings, TTS, realtime and the model list. Gemini
// has no speech-to-text API outside Live, so STT and Transcribe stay nil; live
// transcripts come from the realtime session.
func newAdapter(tier aiprovider.Tier, hc *http.Client, connect connector) registry.Adapter {
	f := newFactory(hc)

	return registry.Adapter{
		Descriptor: aiprovider.Descriptor{Provider: providerName, Tier: tier},
		Models:     bind[aiprovider.ModelsClient](f, tier, connect, noSettings),
		LLM:        bind[aiprovider.LLMClient](f, tier, connect, (*client).generateConfig),
		Embed:      bind[aiprovider.EmbedClient](f, tier, connect, (*client).embedSettings),
		TTS:        bind[aiprovider.TTSClient](f, tier, connect, (*client).ttsConfig),
		Realtime:   openLive(bind[aiprovider.RealtimeClient](f, tier, connect, (*client).liveConfig)),
	}
}

// openLive refuses a base URL set by the connection. The SDK dials the Live
// WebSocket with its own global dialer, past the egress policy of the HTTP
// client, so Live may only go to the vendor host the adapter knows.
func openLive(next registry.Constructor[aiprovider.RealtimeClient]) registry.Constructor[aiprovider.RealtimeClient] {
	return func(ep aiprovider.Endpoint, cred aiprovider.Credential) (aiprovider.RealtimeClient, error) {
		if ep.BaseURL != "" {
			return nil, aiprovider.InvalidRequest(errors.New("gemini: live does not support a base url"))
		}

		return next(ep, cred)
	}
}

// bind returns the constructor of capability C for one tier. The constructor
// validates the connection and the settings and builds an SDK client without any
// network call. settings is what the capability itself reads the settings with, so
// both accept the same ones.
func bind[C, S any](
	f factory, tier aiprovider.Tier, connect connector, settings func(*client) (S, error),
) registry.Constructor[C] {
	return func(ep aiprovider.Endpoint, cred aiprovider.Credential) (C, error) {
		var zero C

		cfg, err := f.config(tier, ep, cred)
		if err != nil {
			return zero, err
		}

		// The SDK uses the context only to look up default credentials, which
		// config never leaves to it.
		s, err := connect(context.Background(), cfg)
		if err != nil {
			return zero, mapError(err)
		}

		bound := &client{tier: tier, ep: ep, sdk: s}
		if _, err := settings(bound); err != nil {
			return zero, err
		}

		c, ok := any(bound).(C)
		if !ok {
			return zero, aiprovider.Failed(errors.New("gemini: client does not implement the requested capability"))
		}

		return c, nil
	}
}

// noSettings is for the model list, which reads none.
func noSettings(*client) (struct{}, error) { return struct{}{}, nil }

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
