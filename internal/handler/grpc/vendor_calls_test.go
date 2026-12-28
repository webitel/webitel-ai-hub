package grpc_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

const (
	keyDenied   = "denied"   // the key is rejected
	keyFiltered = "filtered" // the content is refused
	keyTool     = "tool"     // the model asks for a function call
	keyCutOff   = "cut-off"  // a speech breaks after its first part
	vendorRate  = 24000
)

// vendorCall is one bound call to the test provider. It answers with what it received.
type vendorCall struct {
	key string
	ep  aiprovider.Endpoint
}

func bindVendor[C any](ep aiprovider.Endpoint, cred aiprovider.Credential) (C, error) {
	return any(vendorCall{key: cred.Secret(), ep: ep}).(C), nil
}

func (v vendorCall) fail() error {
	switch v.key {
	case keyDown:
		return aiprovider.Failed(errors.New("vendor is down at https://secret-host"))
	case keyDenied:
		return aiprovider.AuthFailed(nil)
	case keyFiltered:
		return aiprovider.ContentFiltered(nil)
	default:
		return nil
	}
}

// received is the answer text of the test model.
type received struct {
	Endpoint aiprovider.Endpoint
	Request  aiprovider.LLMRequest
}

func (v vendorCall) Generate(
	_ context.Context, req aiprovider.LLMRequest,
) (aiprovider.LLMResponse, aiprovider.TokenUsage, error) {
	if err := v.fail(); err != nil {
		return aiprovider.LLMResponse{}, aiprovider.TokenUsage{}, err
	}

	text, err := json.Marshal(received{Endpoint: v.ep, Request: req})
	if err != nil {
		return aiprovider.LLMResponse{}, aiprovider.TokenUsage{}, err
	}

	resp := aiprovider.LLMResponse{
		Message: aiprovider.Message{
			Role:  aiprovider.RoleAssistant,
			Parts: []aiprovider.Part{{Type: aiprovider.PartText, Text: string(text)}},
		},
		FinishReason: aiprovider.FinishStop,
		Meta:         aiprovider.Meta{ResponseModel: v.ep.ModelName + "-001", ResponseID: "r1"},
	}

	if v.key == keyTool {
		resp.FinishReason = aiprovider.FinishToolCalls
		resp.Message.ToolCalls = []aiprovider.ToolCall{{ID: "c1", Name: "find", Args: []byte(`{"q":"x"}`)}}
		resp.Message.State = &aiprovider.ProviderState{Provider: "gemini", Data: []byte(`{"signatures":["c2ln"]}`)}
	}

	return resp, aiprovider.TokenUsage{PromptTokens: 7, ResponseTokens: 3}, nil
}

func (vendorCall) Stream(context.Context, aiprovider.LLMRequest) (aiprovider.LLMStream, error) {
	return nil, errors.New("not used")
}

// Embed takes one text a call when the catalog says so. The first value of a
// vector is the length of its text.
func (v vendorCall) Embed(
	_ context.Context, req aiprovider.EmbedRequest,
) (aiprovider.EmbedResponse, aiprovider.EmbedUsage, error) {
	if err := v.fail(); err != nil {
		return aiprovider.EmbedResponse{}, aiprovider.EmbedUsage{}, err
	}

	if len(req.Inputs) > 2 {
		err := aiprovider.InvalidRequest(errors.New("more than 2 texts"))

		return aiprovider.EmbedResponse{}, aiprovider.EmbedUsage{}, err
	}

	var resp aiprovider.EmbedResponse

	for i, text := range req.Inputs {
		vector := make([]float32, min(req.Dimensions, 8)) // the model knows no more than 8
		vector[0] = float32(len(text))
		vector[1] = float32(req.InputType)
		resp.Vectors = append(resp.Vectors, aiprovider.Embedding{Index: i, Vector: vector})
	}

	return resp, aiprovider.EmbedUsage{Tokens: 5, Chunks: int64(len(req.Inputs))}, nil
}

// Rerank returns the documents in the reverse order.
func (v vendorCall) Rerank(
	_ context.Context, req aiprovider.RerankRequest,
) (aiprovider.RerankResponse, aiprovider.RerankUsage, error) {
	if err := v.fail(); err != nil {
		return aiprovider.RerankResponse{}, aiprovider.RerankUsage{}, err
	}

	var resp aiprovider.RerankResponse
	for i := len(req.Documents) - 1; i >= 0; i-- {
		resp.Hits = append(resp.Hits, aiprovider.RankHit{Index: i, ID: req.Documents[i].ID, Score: float64(i)})
	}

	return resp, aiprovider.RerankUsage{SearchUnits: 1}, nil
}

func (v vendorCall) Synthesize(_ context.Context, req aiprovider.TTSRequest) (aiprovider.Speech, error) {
	params, err := v.ep.DecodeParams()
	if err != nil {
		return nil, err
	}

	audio := strings.NewReader(params.Voice + "|" + params.Language + "|" + req.Text)

	return &vendorSpeech{v: v, audio: audio}, nil
}

type vendorSpeech struct {
	v     vendorCall
	audio io.Reader
}

func (s *vendorSpeech) Read(p []byte) (int, error) {
	if err := s.v.fail(); err != nil {
		return 0, err
	}

	n, err := s.audio.Read(p)
	if errors.Is(err, io.EOF) && s.v.key == keyCutOff {
		err = aiprovider.Failed(errors.New("cut off"))
	}

	return n, err
}

func (*vendorSpeech) Close() error { return nil }

func (*vendorSpeech) Format() aiprovider.AudioFormat {
	return aiprovider.AudioFormat{MIME: "audio/pcm", SampleRateHz: vendorRate}
}

func (*vendorSpeech) Usage() aiprovider.TTSUsage { return aiprovider.TTSUsage{Characters: 1} }
