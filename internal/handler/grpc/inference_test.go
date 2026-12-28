package grpc_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"

	general "buf.build/gen/go/webitel/general/protocolbuffers/go"

	aiv1 "github.com/webitel/webitel-ai-hub/api/ai/v1"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

const reranker = aiv1.CapabilityType_CAPABILITY_TYPE_RERANKER

var usageContext = &aiv1.UsageContext{Source: "flow_manager.llm_generate", ConversationId: "call-1"}

func reference(id string) *general.UUIDLookup { return &general.UUIDLookup{Id: id} }

// withKey moves the setup to a connection whose key makes the provider behave as named.
func (s profileSetup) withKey(t *testing.T, key string) profileSetup {
	t.Helper()

	conn := geminiConnection(key)
	conn.Credentials = &aiv1.Connection_ApiKey{ApiKey: &aiv1.ApiKey{Value: key}}
	s.connection = reference(createConnection(t, s.ctx, conn).GetId())

	return s
}

func (s profileSetup) generate(in *aiv1.TextGeneration) (*aiv1.TextResult, error) {
	in.UsageContext = usageContext
	resp, err := call(s.ctx, api.inference.GenerateText, &aiv1.GenerateTextRequest{Generation: in})

	return resp.GetResult(), err
}

// mustReceive runs the generation and returns what the provider received.
func (s profileSetup) mustReceive(t *testing.T, in *aiv1.TextGeneration) received {
	t.Helper()

	result, err := s.generate(in)
	if err != nil {
		t.Fatal(err)
	}

	var got received
	if err := json.Unmarshal([]byte(result.GetText()), &got); err != nil {
		t.Fatal(err)
	}

	return got
}

func TestGenerateText(t *testing.T) {
	t.Parallel()

	s := newProfileSetup(t)
	in := s.profile("chat", llm)
	in.Params = object(t, map[string]any{"temperature": 0.2, "max_output_tokens": 100})
	in.ProviderOptions = object(t, map[string]any{"gemini": map[string]any{"topK": 3}})
	in.DataPolicy = &aiv1.DataPolicy{ProviderStorageDisabled: true}
	profile := s.mustCreate(t, in)

	got := s.mustReceive(t, &aiv1.TextGeneration{
		Profile:        reference(profile.GetId()),
		Instructions:   &aiv1.TextGeneration_Text{Text: "be brief"},
		Input:          "hi",
		Tools:          []*aiv1.Tool{{Name: "find", Parameters: object(t, map[string]any{"type": "object"})}},
		ResponseSchema: object(t, map[string]any{"type": "string"}),
		Temperature:    proto.Float64(0),
	})

	params, err := got.Endpoint.DecodeParams()
	if err != nil {
		t.Fatal(err)
	}

	if *params.Temperature != 0 || *params.MaxOutputTokens != 100 {
		t.Errorf("params = %s, want the call to override only the temperature", got.Endpoint.Params)
	}

	if !got.Endpoint.ProviderStorageDisabled || got.Endpoint.ModelName == "" ||
		!strings.Contains(string(got.Endpoint.ProviderOptions), `"topK"`) {
		t.Errorf("endpoint = %+v", got.Endpoint)
	}

	if got.Request.Instructions != "be brief" || got.Request.Messages[0].Text() != "hi" ||
		got.Request.Tools[0].Name != "find" || len(got.Request.Tools[0].Parameters) == 0 || len(got.Request.ResponseSchema) == 0 {
		t.Errorf("request = %+v", got.Request)
	}
}

func TestGenerateTextWithInstructionsOnly(t *testing.T) {
	t.Parallel()

	s := newProfileSetup(t)
	profile := s.mustCreate(t, s.profile("chat", llm))

	got := s.mustReceive(t, &aiv1.TextGeneration{
		Profile: reference(profile.GetId()), Instructions: &aiv1.TextGeneration_Text{Text: "write a poem"},
	}).Request

	if got.Instructions != "" || got.Messages[0].Text() != "write a poem" {
		t.Errorf("request = %+v, want the instructions as the user turn", got)
	}
}

// An answer with a function call comes back unchanged in the next request.
func TestGenerateTextToolRound(t *testing.T) {
	t.Parallel()

	s := newProfileSetup(t).withKey(t, keyTool)
	profile := reference(s.mustCreate(t, s.profile("chat", llm)).GetId())

	answer, err := s.generate(&aiv1.TextGeneration{Profile: profile, Input: "hi"})
	if err != nil {
		t.Fatal(err)
	}

	if answer.GetFinishReason() != aiv1.FinishReason_FINISH_REASON_TOOL_CALLS || answer.GetToolCalls()[0].GetId() != "c1" {
		t.Fatalf("answer = %v", answer)
	}

	got := s.mustReceive(t, &aiv1.TextGeneration{
		Profile: profile, Input: "hi",
		ToolRounds: []*aiv1.ToolRound{{
			Answer:  answer,
			Results: []*aiv1.ToolResult{{Id: "c1", Name: "find", Output: object(t, map[string]any{"found": true})}},
		}},
	}).Request.Messages

	if len(got) != 3 || got[1].Role != aiprovider.RoleAssistant || got[2].Role != aiprovider.RoleTool {
		t.Fatalf("messages = %+v", got)
	}

	if got[1].ToolCalls[0].ID != "c1" || got[1].State == nil || got[1].State.Provider != "gemini" ||
		!strings.Contains(string(got[1].State.Data), "c2ln") || !strings.Contains(string(got[2].ToolResults[0].Output), "found") {
		t.Errorf("tool round = %+v", got[1:])
	}

	answer.State = []byte("changed")
	_, err = s.generate(&aiv1.TextGeneration{
		Profile: profile, Input: "hi",
		ToolRounds: []*aiv1.ToolRound{{Answer: answer, Results: []*aiv1.ToolResult{{Id: "c1", Name: "find"}}}},
	})
	wantError(t, err, codes.InvalidArgument, "ai_hub.inference.state_invalid")
}

func TestInferenceRefusals(t *testing.T) {
	t.Parallel()

	s := newProfileSetup(t)
	active := s.mustCreate(t, s.profile("active", llm)).GetId()
	speaker := s.mustCreate(t, s.profile("speaker", tts)).GetId()
	disabled := s.mustCreate(t, s.profile("disabled", llm)).GetId()

	if err := s.disable(disabled); err != nil {
		t.Fatal(err)
	}

	off := s.withKey(t, "off")
	offline := off.mustCreate(t, off.profile("offline", llm)).GetId()
	mustCall(t, s.ctx, api.connections.DisableConnection, &aiv1.DisableConnectionRequest{Id: off.connection.GetId()})

	down := s.withKey(t, keyDown)
	failing := down.mustCreate(t, down.profile("failing", llm)).GetId()

	foreign := newProfileSetup(t)
	other := foreign.mustCreate(t, foreign.profile("other", llm)).GetId()

	tests := map[string]struct {
		profile string
		code    codes.Code
		id      string
	}{
		"no profile id":       {"", codes.InvalidArgument, "ai_hub.inference.profile_required"},
		"not a uuid":          {"x", codes.InvalidArgument, ""},
		"foreign profile":     {other, codes.NotFound, "ai_hub.profile.not_found"},
		"disabled profile":    {disabled, codes.FailedPrecondition, "ai_hub.profile.not_active"},
		"another type":        {speaker, codes.FailedPrecondition, "ai_hub.profile.type_mismatch"},
		"disabled connection": {offline, codes.FailedPrecondition, "ai_hub.connection.disabled"},
		"provider error":      {failing, codes.Unavailable, "ai_hub.provider.failed"},
	}
	for name, tt := range tests {
		_, err := s.generate(&aiv1.TextGeneration{Profile: reference(tt.profile), Input: "hi"})

		t.Run(name, func(t *testing.T) { wantError(t, err, tt.code, tt.id) })
	}

	_, err := s.generate(&aiv1.TextGeneration{
		Profile:      reference(active),
		Instructions: &aiv1.TextGeneration_Prompt{Prompt: &aiv1.PromptInput{Prompt: reference(active)}},
	})
	wantError(t, err, codes.Unimplemented, "ai_hub.inference.prompt_unsupported")
}

func TestEmbedTexts(t *testing.T) {
	t.Parallel()

	s := newProfileSetup(t)
	if _, err := api.db.Exec(`UPDATE ai.model SET capabilities = '{"max_batch_inputs": 2}' WHERE id = $1`,
		s.models[embedding]); err != nil {
		t.Fatal(err)
	}

	in := s.profile("embed", embedding)
	in.EmbeddingDimensions = 4
	profile := s.mustCreate(t, in)

	req := &aiv1.EmbedTextsRequest{
		Profile: reference(profile.GetId()), UsageContext: usageContext,
		Texts:     []string{"a", "bb", "ccc", "dddd", "eeeee"},
		InputType: aiv1.EmbedInputType_EMBED_INPUT_TYPE_SEARCH_DOCUMENT,
	}

	resp := mustCall(t, s.ctx, api.inference.EmbedTexts, req)
	if len(resp.GetEmbeddings()) != len(req.GetTexts()) {
		t.Fatalf("got %d vectors", len(resp.GetEmbeddings()))
	}

	for i, e := range resp.GetEmbeddings() {
		if v := e.GetValues(); len(v) != 4 || v[0] != float32(i+1) || v[1] != 2 {
			t.Errorf("vector %d = %v", i, v)
		}
	}

	if _, err := s.update(profile.GetId(), &aiv1.Profile{EmbeddingDimensions: 16}, "embedding_dimensions"); err != nil {
		t.Fatal(err)
	}

	_, err := call(s.ctx, api.inference.EmbedTexts, req)
	wantError(t, err, codes.FailedPrecondition, "ai_hub.inference.dimensions_mismatch")
}

func TestRerankDocuments(t *testing.T) {
	t.Parallel()

	s := newProfileSetup(t)
	s.models[reranker] = createModel(t, "gemini", aiv1.Tier_TIER_CONSUMER, reranker)
	profile := s.mustCreate(t, s.profile("rerank", reranker))

	resp := mustCall(t, s.ctx, api.inference.RerankDocuments, &aiv1.RerankDocumentsRequest{
		Profile: reference(profile.GetId()), UsageContext: usageContext, Query: "q",
		Documents: []*aiv1.Document{{Id: "a", Text: "1"}, {Id: "b", Text: "2"}},
	})

	if items := resp.GetItems(); len(items) != 2 || items[0].GetId() != "b" || items[0].GetIndex() != 1 || items[0].GetScore() != 1 {
		t.Errorf("items = %v", items)
	}
}

func TestTranscribeAudioIsNotOfferedYet(t *testing.T) {
	t.Parallel()

	const stt = aiv1.CapabilityType_CAPABILITY_TYPE_STT

	s := newProfileSetup(t)
	s.models[stt] = createModel(t, "gemini", aiv1.Tier_TIER_CONSUMER, stt)
	profile := s.mustCreate(t, s.profile("stt", stt))

	_, err := call(s.ctx, api.inference.TranscribeAudio, &aiv1.TranscribeAudioRequest{
		Profile: reference(profile.GetId()), UsageContext: usageContext, Audio: []byte("riff"), MimeType: "audio/wav",
	})
	wantError(t, err, codes.FailedPrecondition, "ai_hub.inference.unsupported")
}

// speechStream collects the messages of SynthesizeSpeech.
type speechStream struct {
	grpc.ServerStream

	ctx      context.Context //nolint:containedctx // the stream carries its context
	messages []*aiv1.SynthesizeSpeechResponse
}

func (s *speechStream) Context() context.Context { return s.ctx }

func (s *speechStream) Send(m *aiv1.SynthesizeSpeechResponse) error {
	s.messages = append(s.messages, m)

	return nil
}

func (s *speechStream) audio() string {
	var b strings.Builder
	for _, m := range s.messages {
		b.Write(m.GetAudio())
	}

	return b.String()
}

func TestSynthesizeSpeech(t *testing.T) {
	t.Parallel()

	s := newProfileSetup(t)
	in := s.profile("voice", tts)
	in.Params = object(t, map[string]any{"voice": "Kore", "language": "uk-UA"})
	profile := s.mustCreate(t, in)

	text := strings.Repeat("a", 10000)
	stream := &speechStream{ctx: s.ctx}

	err := api.inference.SynthesizeSpeech(&aiv1.SynthesizeSpeechRequest{
		Profile: reference(profile.GetId()), UsageContext: usageContext, Text: text, Voice: proto.String("Puck"),
	}, stream)
	if err != nil {
		t.Fatal(err)
	}

	if format := stream.messages[0].GetAudioFormat(); format.GetMimeType() != "audio/pcm" || format.GetSampleRateHz() != vendorRate {
		t.Errorf("first message = %v, want the format", stream.messages[0])
	}

	if got := stream.audio(); got != "Puck|uk-UA|"+text {
		t.Errorf("audio of %d bytes = %.40q…", len(got), got)
	}
}

func TestSynthesizeSpeechFailures(t *testing.T) {
	t.Parallel()

	for key, wantAudio := range map[string]string{keyDown: "", keyCutOff: "||hi"} {
		s := newProfileSetup(t).withKey(t, key)
		profile := s.mustCreate(t, s.profile("voice", tts))
		stream := &speechStream{ctx: s.ctx}

		err := api.inference.SynthesizeSpeech(&aiv1.SynthesizeSpeechRequest{
			Profile: reference(profile.GetId()), UsageContext: usageContext, Text: "hi",
		}, stream)
		wantError(t, err, codes.Unavailable, "ai_hub.provider.failed")

		if got := stream.audio(); got != wantAudio {
			t.Errorf("%s: audio = %q, want %q", key, got, wantAudio)
		}

		if key == keyDown && len(stream.messages) != 0 {
			t.Errorf("messages = %v, want none before the first audio", stream.messages)
		}

		wantAttributes(t, spanOf(t, profile.GetId()), map[attribute.Key]string{
			"gen_ai.operation.name": "tts", "error.type": "failed",
		})
	}
}

// spansOf returns the spans of the provider calls of a profile.
func spansOf(profileID string) []sdktrace.ReadOnlySpan {
	var found []sdktrace.ReadOnlySpan

	for _, span := range api.spans.Ended() {
		if slices.Contains(span.Attributes(), attribute.String("webitel.ai_hub.profile_id", profileID)) {
			found = append(found, span)
		}
	}

	return found
}

// spanOf returns the only provider span of a profile.
func spanOf(t *testing.T, profileID string) sdktrace.ReadOnlySpan {
	t.Helper()

	found := spansOf(profileID)
	if len(found) != 1 {
		t.Fatalf("got %d spans, want 1", len(found))
	}

	return found[0]
}

func wantAttributes(t *testing.T, span sdktrace.ReadOnlySpan, want map[attribute.Key]string) {
	t.Helper()

	got := attribute.NewSet(slices.Clone(span.Attributes())...)
	for key, value := range want {
		if v, _ := got.Value(key); v.String() != value {
			t.Errorf("%s = %q, want %q", key, v.String(), value)
		}
	}
}

func TestProviderCallSpan(t *testing.T) {
	t.Parallel()

	s := newProfileSetup(t)
	ok := s.mustCreate(t, s.profile("chat", llm)).GetId()

	if _, err := s.generate(&aiv1.TextGeneration{Profile: reference(ok), Input: "private words"}); err != nil {
		t.Fatal(err)
	}

	span := spanOf(t, ok)
	wantAttributes(t, span, map[attribute.Key]string{
		"gen_ai.operation.name": "chat", "gen_ai.provider.name": "gcp.gemini", "gen_ai.response.id": "r1",
		"gen_ai.usage.input_tokens": "7", "gen_ai.usage.output_tokens": "3",
		"gen_ai.response.finish_reasons": `["stop"]`, "gen_ai.conversation.id": "call-1",
		"webitel.ai_hub.source": "flow_manager.llm_generate", "error.type": "",
	})

	down := s.withKey(t, keyDown)
	failing := down.mustCreate(t, down.profile("failing", llm)).GetId()
	_, _ = s.generate(&aiv1.TextGeneration{Profile: reference(failing), Input: "private words"})

	failed := spanOf(t, failing)
	wantAttributes(t, failed, map[attribute.Key]string{"error.type": "failed"})

	for _, span := range []sdktrace.ReadOnlySpan{span, failed} {
		set := attribute.NewSet(slices.Clone(span.Attributes())...)

		dump := span.Name() + span.Status().Description + set.Encoded(attribute.DefaultEncoder())
		if strings.Contains(dump, "private words") || strings.Contains(dump, "secret-host") {
			t.Errorf("the span leaks content: %s", dump)
		}
	}
}
