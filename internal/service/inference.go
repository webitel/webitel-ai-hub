package service

import (
	"context"
	"fmt"
	"io"

	"github.com/google/uuid"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
	"github.com/webitel/webitel-ai-hub/internal/model"
	"github.com/webitel/webitel-ai-hub/internal/store"
)

const (
	// embedParallel is how many batches of one request run at once.
	embedParallel = 4
	// speechBuffer holds the audio read before a speech is handed over.
	speechBuffer = 32 << 10
)

// Call says on whose behalf and with which profile a provider is called.
type Call struct {
	DomainID  int64
	ProfileID uuid.UUID
	// Source and ConversationID say where the call comes from. They do not
	// change how it is served.
	Source         string
	ConversationID string
	// Params override the params of the profile for this call.
	Params map[string]any
}

// InferenceService calls providers with the profiles of a domain.
type InferenceService struct {
	profiles    store.ProfileStore
	connections store.ConnectionStore
	models      store.ModelStore
	connector   *Connector
	adapters    *registry.Registry
	telemetry   *telemetry
}

func NewInferenceService(
	profiles store.ProfileStore, connections store.ConnectionStore, models store.ModelStore,
	connector *Connector, adapters *registry.Registry,
) (*InferenceService, error) {
	t, err := newTelemetry()
	if err != nil {
		return nil, err
	}

	return &InferenceService{
		profiles: profiles, connections: connections, models: models,
		connector: connector, adapters: adapters, telemetry: t,
	}, nil
}

// GenerateText returns one complete answer of a language model.
func (s *InferenceService) GenerateText(
	ctx context.Context, call Call, req aiprovider.LLMRequest,
) (aiprovider.LLMResponse, error) {
	return callProvider(ctx, s, call, capability[aiprovider.LLMClient]{model.TypeLLM, opChat, (*registry.Registry).LLM},
		func(ctx context.Context, _ *model.Profile, client aiprovider.LLMClient, a *attempt) (aiprovider.LLMResponse, error) {
			resp, usage, err := client.Generate(ctx, req)
			if err == nil {
				a.span.SetAttributes(attrFinishReasons.StringSlice([]string{finishReasonNames[resp.FinishReason]}))
			}

			a.finish(ctx, resp.Meta, usage, err)

			return resp, err
		})
}

// EmbedTexts returns one vector per text, in the order of texts.
func (s *InferenceService) EmbedTexts(
	ctx context.Context, call Call, texts []string, inputType aiprovider.EmbedInputType,
) ([]aiprovider.Embedding, error) {
	return callProvider(ctx, s, call,
		capability[aiprovider.EmbedClient]{model.TypeEmbedding, opEmbeddings, (*registry.Registry).Embed},
		func(ctx context.Context, p *model.Profile, client aiprovider.EmbedClient, a *attempt) ([]aiprovider.Embedding, error) {
			req := aiprovider.EmbedRequest{Inputs: texts, InputType: inputType}
			if p.EmbeddingDimensions != nil {
				req.Dimensions = int(*p.EmbeddingDimensions)
			}

			limits, err := s.batchLimits(ctx, p.ModelID)
			if err != nil {
				a.finish(ctx, aiprovider.Meta{}, nil, err)

				return nil, err
			}

			resp, usage, err := aiprovider.Batched(client, limits).Embed(ctx, req)
			if err == nil {
				err = checkDimensions(resp.Vectors, req.Dimensions)
			}

			a.finish(ctx, resp.Meta, usage, err)

			return resp.Vectors, err
		})
}

// RerankDocuments orders the documents by relevance to the query.
func (s *InferenceService) RerankDocuments(
	ctx context.Context, call Call, req aiprovider.RerankRequest,
) ([]aiprovider.RankHit, error) {
	return callProvider(ctx, s, call,
		capability[aiprovider.RerankClient]{model.TypeReranker, opRerank, (*registry.Registry).Rerank},
		func(ctx context.Context, _ *model.Profile, client aiprovider.RerankClient, a *attempt) ([]aiprovider.RankHit, error) {
			resp, usage, err := client.Rerank(ctx, req)
			a.finish(ctx, resp.Meta, usage, err)

			return resp.Hits, err
		})
}

// TranscribeAudio returns the transcript of a finished recording.
func (s *InferenceService) TranscribeAudio(
	ctx context.Context, call Call, req aiprovider.TranscribeRequest,
) (string, error) {
	return callProvider(ctx, s, call,
		capability[aiprovider.TranscribeClient]{model.TypeSTT, opSTT, (*registry.Registry).Transcribe},
		func(ctx context.Context, _ *model.Profile, client aiprovider.TranscribeClient, a *attempt) (string, error) {
			resp, usage, err := client.Transcribe(ctx, req)
			a.finish(ctx, resp.Meta, usage, err)

			return resp.Text, err
		})
}

// SynthesizeSpeech returns the audio of a text once its first part has arrived,
// so the format is known. The caller closes the speech.
func (s *InferenceService) SynthesizeSpeech(
	ctx context.Context, call Call, req aiprovider.TTSRequest,
) (aiprovider.Speech, error) {
	return callProvider(ctx, s, call, capability[aiprovider.TTSClient]{model.TypeTTS, opTTS, (*registry.Registry).TTS},
		func(ctx context.Context, _ *model.Profile, client aiprovider.TTSClient, a *attempt) (aiprovider.Speech, error) {
			vendor, err := client.Synthesize(ctx, req)
			if err != nil {
				a.finish(ctx, aiprovider.Meta{}, nil, err)

				return nil, err
			}

			sp := &speech{Speech: vendor, ctx: ctx, attempt: a}
			if err := sp.fill(); err != nil {
				_ = sp.Close()

				return nil, err
			}

			a.first(ctx)

			return sp, nil
		})
}

// capability is what a call needs from a provider.
type capability[C any] struct {
	profileType int16
	operation   string
	bind        func(*registry.Registry, aiprovider.Descriptor, aiprovider.Endpoint, aiprovider.Credential) (C, error)
}

// callProvider loads the profile of a call and runs do with a client bound to it.
// do finishes the attempt.
func callProvider[C, R any](
	ctx context.Context, s *InferenceService, call Call, need capability[C],
	do func(ctx context.Context, p *model.Profile, client C, a *attempt) (R, error),
) (R, error) {
	var none R

	p, target, err := s.loadTarget(ctx, call, need.profileType)
	if err != nil {
		return none, err
	}

	client, err := need.bind(s.adapters, target.Descriptor, target.Endpoint, target.Credential)
	if err != nil {
		return none, unsupportedCall(err)
	}

	ctx, a := s.telemetry.start(ctx, need.operation, call, p, target)

	return do(ctx, p, client, a)
}

// loadTarget finds the profile and builds the provider target of a call.
func (s *InferenceService) loadTarget(ctx context.Context, call Call, profileType int16) (*model.Profile, Target, error) {
	p, err := s.profiles.Get(ctx, call.DomainID, call.ProfileID)
	if err != nil {
		return nil, Target{}, err
	}

	if p.State != model.StateActive {
		return nil, Target{}, errors.FailedPrecondition("the profile is not active",
			errors.WithID("ai_hub.profile.not_active"))
	}

	if p.Type != profileType {
		return nil, Target{}, errors.FailedPrecondition("the profile has another type",
			errors.WithID("ai_hub.profile.type_mismatch"))
	}

	conn, err := s.connections.GetSealed(ctx, p.DomainID, p.ConnectionID)
	if err != nil {
		return nil, Target{}, err
	}

	if !conn.Enabled {
		return nil, Target{}, errors.FailedPrecondition("the connection of the profile is disabled",
			errors.WithID("ai_hub.connection.disabled"))
	}

	target, err := s.connector.Target(ctx, conn)
	if err != nil {
		return nil, Target{}, err
	}

	if target.Endpoint, err = profileEndpoint(target.Endpoint, p, p.ModelName, call.Params); err != nil {
		return nil, Target{}, err
	}

	return p, target, nil
}

// batchLimits are the limits of one embedding call from the catalog.
func (s *InferenceService) batchLimits(ctx context.Context, modelID uuid.UUID) (aiprovider.BatchLimits, error) {
	m, err := s.models.Get(ctx, modelID)
	if err != nil {
		return aiprovider.BatchLimits{}, err
	}

	number := func(name string) int {
		if n, ok := m.Capabilities[name].(float64); ok {
			return int(n)
		}

		return 0
	}

	return aiprovider.BatchLimits{
		Inputs:   number(model.CapabilityBatchInputs),
		Tokens:   number(model.CapabilityBatchTokens),
		Parallel: embedParallel,
	}, nil
}

// checkDimensions refuses vectors of another size: some models ignore the
// requested one, and mixed sizes break a vector index.
func checkDimensions(vectors []aiprovider.Embedding, want int) error {
	for _, v := range vectors {
		if want > 0 && len(v.Vector) != want {
			return errors.FailedPrecondition(
				fmt.Sprintf("the model returned vectors of %d dimensions, the profile has %d", len(v.Vector), want),
				errors.WithID("ai_hub.inference.dimensions_mismatch"),
			)
		}
	}

	return nil
}

func unsupportedCall(err error) error {
	if !errors.Is(err, registry.ErrUnsupported) {
		return err
	}

	return errors.FailedPrecondition("the provider of the profile does not support this operation",
		errors.WithID("ai_hub.inference.unsupported"), errors.WithCause(err))
}

// speech is a provider speech that ends its attempt at Close. One goroutine
// reads and closes it.
type speech struct {
	aiprovider.Speech

	ctx     context.Context //nolint:containedctx // carries the span of the call to its end
	attempt *attempt
	head    []byte
	err     error
}

// fill reads the first part of the audio.
func (s *speech) fill() error {
	buf := make([]byte, speechBuffer)

	n, err := s.Speech.Read(buf)
	for n == 0 && err == nil {
		n, err = s.Speech.Read(buf)
	}

	s.head = buf[:n]
	if n > 0 {
		s.err = err

		return nil
	}

	if errors.Is(err, io.EOF) {
		err = aiprovider.Failed(errors.New("the speech has no audio"))
	}

	s.err = err

	return err
}

func (s *speech) Read(p []byte) (int, error) {
	if len(s.head) > 0 {
		n := copy(p, s.head)
		s.head = s.head[n:]

		return n, nil
	}

	if s.err != nil {
		return 0, s.err
	}

	n, err := s.Speech.Read(p)
	s.err = err

	return n, err
}

func (s *speech) Close() error {
	err := s.Speech.Close()

	if s.attempt == nil {
		return err
	}

	cause := s.err

	switch {
	case errors.Is(cause, io.EOF):
		cause = nil
	case cause == nil:
		cause = context.Canceled // closed before the end
	}

	s.attempt.finish(s.ctx, aiprovider.Meta{}, s.Usage(), cause)
	s.attempt = nil

	return err
}
