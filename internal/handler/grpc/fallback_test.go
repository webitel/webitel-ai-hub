package grpc_test

import (
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"

	aiv1 "github.com/webitel/webitel-ai-hub/api/ai/v1"
)

// failover is a profile on a connection with the key, whose fallback works on
// another provider.
func (s profileSetup) failover(
	t *testing.T, key string, typ aiv1.CapabilityType, fallback *aiv1.Profile,
) (mainID, fallbackID string) {
	t.Helper()

	fallbackID = s.mustCreate(t, fallback).GetId()

	broken := s.withKey(t, key)
	in := broken.profile("main", typ)
	in.EmbeddingDimensions = fallback.GetEmbeddingDimensions()
	in.FallbackProfile = reference(fallbackID)

	return broken.mustCreate(t, in).GetId(), fallbackID
}

// onCohere moves the setup to a second provider.
func (s profileSetup) onCohere(t *testing.T) profileSetup {
	t.Helper()

	conn := geminiConnection("second")
	conn.Provider = "cohere"
	s.connection = reference(createConnection(t, s.ctx, conn).GetId())
	s.models = map[aiv1.CapabilityType]string{
		llm: createModel(t, "cohere", aiv1.Tier_TIER_CONSUMER, llm),
		tts: createModel(t, "cohere", aiv1.Tier_TIER_CONSUMER, tts),
	}

	return s
}

func TestFallbackServesAFailedCall(t *testing.T) {
	t.Parallel()

	s := newProfileSetup(t)
	mainID, fallbackID := s.failover(t, keyDown, llm, s.onCohere(t).profile("spare", llm))

	got := s.mustReceive(t, &aiv1.TextGeneration{Profile: reference(mainID), Input: "hi", Temperature: proto.Float64(1)})
	if string(got.Endpoint.Params) != `{"temperature":1}` {
		t.Errorf("params = %s, want the overrides of the call", got.Endpoint.Params)
	}

	wantAttributes(t, spanOf(t, mainID), map[attribute.Key]string{"error.type": "failed", "gen_ai.provider.name": "gcp.gemini"})
	wantAttributes(t, spanOf(t, fallbackID), map[attribute.Key]string{"error.type": "", "gen_ai.provider.name": "cohere"})
}

func TestFallbackFailureReturnsTheMainError(t *testing.T) {
	t.Parallel()

	s := newProfileSetup(t)
	spare := s.withKey(t, keyDenied)
	mainID, fallbackID := s.failover(t, keyDown, llm, spare.profile("spare", llm))

	_, err := s.generate(&aiv1.TextGeneration{Profile: reference(mainID), Input: "hi"})
	wantError(t, err, codes.Unavailable, "ai_hub.provider.failed")
	wantAttributes(t, spanOf(t, fallbackID), map[attribute.Key]string{"error.type": "auth_failed"})

	// A fallback that cannot be used is skipped.
	mustCall(t, s.ctx, api.connections.DisableConnection, &aiv1.DisableConnectionRequest{Id: spare.connection.GetId()})

	_, err = s.generate(&aiv1.TextGeneration{Profile: reference(mainID), Input: "hi"})
	wantError(t, err, codes.Unavailable, "ai_hub.provider.failed")
	spanOf(t, fallbackID)
}

func TestFallbackIsNotUsedForABadRequest(t *testing.T) {
	t.Parallel()

	s := newProfileSetup(t)
	mainID, fallbackID := s.failover(t, keyFiltered, llm, s.profile("spare", llm))

	_, err := s.generate(&aiv1.TextGeneration{Profile: reference(mainID), Input: "hi"})
	wantError(t, err, codes.FailedPrecondition, "ai_hub.provider.content_filtered")

	if n := len(spansOf(fallbackID)); n != 0 {
		t.Errorf("the fallback was called %d times", n)
	}
}

func TestFallbackSpeechUsesItsOwnVoice(t *testing.T) {
	t.Parallel()

	s := newProfileSetup(t)
	spare := s.onCohere(t).profile("spare", tts)
	spare.Params = object(t, map[string]any{"voice": "Own"})
	mainID, _ := s.failover(t, keyDown, tts, spare)

	stream := &speechStream{ctx: s.ctx}

	err := api.inference.SynthesizeSpeech(&aiv1.SynthesizeSpeechRequest{
		Profile: reference(mainID), UsageContext: usageContext, Text: "hi",
		Voice: proto.String("Kore"), LanguageCode: proto.String("uk"),
	}, stream)
	if err != nil {
		t.Fatal(err)
	}

	if got := stream.audio(); got != "Own|uk|hi" {
		t.Errorf("audio = %q", got)
	}
}

func TestEmbeddingFallbackNeedsTheSameModel(t *testing.T) {
	t.Parallel()

	for name, sameModel := range map[string]bool{"same model": true, "another model": false} {
		s := newProfileSetup(t)
		spare := s.profile("spare", embedding)
		spare.EmbeddingDimensions = 4

		if !sameModel {
			spare.Model = reference(createModel(t, "gemini", aiv1.Tier_TIER_CONSUMER, embedding))
		}

		mainID, _ := s.failover(t, keyDown, embedding, spare)

		_, err := call(s.ctx, api.inference.EmbedTexts, &aiv1.EmbedTextsRequest{
			Profile: reference(mainID), UsageContext: usageContext, Texts: []string{"a"},
		})

		if sameModel && err != nil {
			t.Errorf("%s: %v", name, err)
		}

		if !sameModel {
			wantError(t, err, codes.Unavailable, "ai_hub.provider.failed")
		}
	}
}
