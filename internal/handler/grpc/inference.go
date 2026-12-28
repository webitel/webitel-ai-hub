package grpc

import (
	"bytes"
	"context"
	stderrors "errors"
	"io"

	"google.golang.org/grpc"

	aiv1 "github.com/webitel/webitel-ai-hub/api/ai/v1"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/service"
)

// audioChunk is the most audio of one SynthesizeSpeech message.
const audioChunk = 32 << 10

// InferenceServer serves ai.v1.InferenceService.
type InferenceServer struct {
	aiv1.UnimplementedInferenceServiceServer

	service *service.InferenceService
}

func NewInferenceServer(inference *service.InferenceService) *InferenceServer {
	return &InferenceServer{service: inference}
}

func (s *InferenceServer) GenerateText(
	ctx context.Context, req *aiv1.GenerateTextRequest,
) (*aiv1.GenerateTextResponse, error) {
	generation := req.GetGeneration()

	call, err := callFromProto(ctx, generation)
	if err != nil {
		return nil, err
	}

	if generation.Temperature != nil {
		call.Params["temperature"] = generation.GetTemperature()
	}

	if generation.MaxOutputTokens != nil {
		call.Params["max_output_tokens"] = generation.GetMaxOutputTokens()
	}

	in, err := llmRequestFromProto(generation)
	if err != nil {
		return nil, err
	}

	resp, err := s.service.GenerateText(ctx, call, in)
	if err != nil {
		return nil, err
	}

	result, err := textResultToProto(resp)
	if err != nil {
		return nil, err
	}

	return &aiv1.GenerateTextResponse{Result: result}, nil
}

func (s *InferenceServer) EmbedTexts(
	ctx context.Context, req *aiv1.EmbedTextsRequest,
) (*aiv1.EmbedTextsResponse, error) {
	call, err := callFromProto(ctx, req)
	if err != nil {
		return nil, err
	}

	// The numbers of the port and of the contract are the same.
	vectors, err := s.service.EmbedTexts(ctx, call, req.GetTexts(), aiprovider.EmbedInputType(req.GetInputType()))
	if err != nil {
		return nil, err
	}

	resp := &aiv1.EmbedTextsResponse{Embeddings: make([]*aiv1.Embedding, 0, len(vectors))}
	for _, v := range vectors {
		resp.Embeddings = append(resp.Embeddings, &aiv1.Embedding{Values: v.Vector})
	}

	return resp, nil
}

func (s *InferenceServer) RerankDocuments(
	ctx context.Context, req *aiv1.RerankDocumentsRequest,
) (*aiv1.RerankDocumentsResponse, error) {
	call, err := callFromProto(ctx, req)
	if err != nil {
		return nil, err
	}

	in := aiprovider.RerankRequest{
		Query: req.GetQuery(), Documents: make([]aiprovider.Document, 0, len(req.GetDocuments())),
	}
	for _, d := range req.GetDocuments() {
		in.Documents = append(in.Documents, aiprovider.Document{ID: d.GetId(), Text: d.GetText()})
	}

	hits, err := s.service.RerankDocuments(ctx, call, in)
	if err != nil {
		return nil, err
	}

	resp := &aiv1.RerankDocumentsResponse{Items: make([]*aiv1.RankedDocument, 0, len(hits))}
	for _, h := range hits {
		resp.Items = append(resp.Items, &aiv1.RankedDocument{
			Index: int32(h.Index), //nolint:gosec // a position among at most 1000 documents
			Id:    h.ID, Score: h.Score,
		})
	}

	return resp, nil
}

func (s *InferenceServer) SynthesizeSpeech(
	req *aiv1.SynthesizeSpeechRequest, stream grpc.ServerStreamingServer[aiv1.SynthesizeSpeechResponse],
) error {
	call, err := callFromProto(stream.Context(), req)
	if err != nil {
		return err
	}

	if req.GetVoice() != "" {
		call.Params["voice"] = req.GetVoice()
	}

	if req.GetLanguageCode() != "" {
		call.Params["language"] = req.GetLanguageCode()
	}

	speech, err := s.service.SynthesizeSpeech(stream.Context(), call, aiprovider.TTSRequest{
		Text: req.GetText(),
		Format: aiprovider.AudioFormat{
			MIME:         req.GetAudioFormat().GetMimeType(),
			SampleRateHz: uint32(req.GetAudioFormat().GetSampleRateHz()), //nolint:gosec // the contract allows no negative rate
		},
	})
	if err != nil {
		return err
	}
	defer speech.Close()

	format := speech.Format()
	if err := stream.Send(&aiv1.SynthesizeSpeechResponse{
		Payload: &aiv1.SynthesizeSpeechResponse_AudioFormat{AudioFormat: &aiv1.AudioFormat{
			MimeType: format.MIME, SampleRateHz: int32(format.SampleRateHz), //nolint:gosec // an audio sample rate fits
		}},
	}); err != nil {
		return err
	}

	return sendAudio(speech, stream)
}

func sendAudio(speech io.Reader, stream grpc.ServerStreamingServer[aiv1.SynthesizeSpeechResponse]) error {
	for {
		// Send may keep the message, so every chunk has a buffer of its own.
		buf := make([]byte, audioChunk)

		n, err := speech.Read(buf)
		if n > 0 {
			sendErr := stream.Send(&aiv1.SynthesizeSpeechResponse{
				Payload: &aiv1.SynthesizeSpeechResponse_Audio{Audio: buf[:n]},
			})
			if sendErr != nil {
				return sendErr
			}
		}

		if stderrors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return err
		}
	}
}

func (s *InferenceServer) TranscribeAudio(
	ctx context.Context, req *aiv1.TranscribeAudioRequest,
) (*aiv1.TranscribeAudioResponse, error) {
	call, err := callFromProto(ctx, req)
	if err != nil {
		return nil, err
	}

	text, err := s.service.TranscribeAudio(ctx, call, aiprovider.TranscribeRequest{
		Audio: bytes.NewReader(req.GetAudio()), MIME: req.GetMimeType(), Language: req.GetLanguageCode(),
	})
	if err != nil {
		return nil, err
	}

	return &aiv1.TranscribeAudioResponse{Text: text}, nil
}
