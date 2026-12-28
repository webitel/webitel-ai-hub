package grpc

import (
	"github.com/google/uuid"
	"google.golang.org/grpc"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/webitel-ai-hub/api/aibots"
	"github.com/webitel/webitel-ai-hub/internal/service/session"
)

// ConverseServer serves ai_bots.ConverseService, the audio stream mod_grpc opens
// for a call.
type ConverseServer struct {
	aibots.UnimplementedConverseServiceServer

	service *session.Service
}

func NewConverseServer(voice *session.Service) *ConverseServer {
	return &ConverseServer{service: voice}
}

type converseStream = grpc.BidiStreamingServer[aibots.ConverseRequest, aibots.ConverseResponse]

// Converse carries the audio of one voice session. Its first message names the
// session. mod_grpc cancels the stream when the call ends.
func (s *ConverseServer) Converse(stream converseStream) error {
	first, err := stream.Recv()
	if err != nil {
		return err
	}

	id, err := uuid.Parse(first.GetConfig().GetDialogId())
	if err != nil {
		return errors.InvalidArgument("the stream must start with the id of a voice session",
			errors.WithID("ai_hub.session.dialog_id_invalid"))
	}

	audio, err := s.service.Attach(stream.Context(), id)
	if err != nil {
		return err
	}

	go receiveAudio(stream, audio)

	for {
		out, ok := audio.Next(stream.Context())
		if !ok {
			return nil
		}

		if err := stream.Send(&aibots.ConverseResponse{AudioData: out.Audio, StopTalk: out.StopTalk}); err != nil {
			return err
		}
	}
}

// receiveAudio ends with the stream, at the latest when Converse returns.
func receiveAudio(stream converseStream, audio *session.Audio) {
	defer audio.Hangup()

	for {
		req, err := stream.Recv()
		if err != nil {
			return
		}

		if err := audio.Send(stream.Context(), req.GetInput().GetAudioData()); err != nil {
			// The session learns about the provider by itself; wait for its end.
			<-stream.Context().Done()

			return
		}
	}
}
