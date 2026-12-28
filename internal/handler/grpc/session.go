package grpc

import (
	"context"
	stderrors "errors"
	"io"
	"time"

	"google.golang.org/grpc"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	aiv1 "github.com/webitel/webitel-ai-hub/api/ai/v1"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/service"
	"github.com/webitel/webitel-ai-hub/internal/service/session"
)

// AudioAddress returns the address of this instance for the audio streams.
type AudioAddress func() (string, error)

// SessionServer serves ai.v1.SessionService.
type SessionServer struct {
	aiv1.UnimplementedSessionServiceServer

	service *session.Service
	address AudioAddress
}

func NewSessionServer(voice *session.Service, address AudioAddress) *SessionServer {
	return &SessionServer{service: voice, address: address}
}

type voiceStream = grpc.BidiStreamingServer[aiv1.RunVoiceSessionRequest, aiv1.RunVoiceSessionResponse]

func (s *SessionServer) RunVoiceSession(stream voiceStream) error {
	first, err := stream.Recv()
	if err != nil {
		return err
	}

	if first.GetSetup() == nil {
		return setupMisplaced("the first message must be the setup")
	}

	address, err := s.address()
	if err != nil {
		return err
	}

	call, setup, err := voiceSetupFromProto(stream.Context(), first.GetSetup())
	if err != nil {
		return err
	}

	conversation, err := s.service.Open(stream.Context(), call, setup)
	if err != nil {
		return err
	}
	defer conversation.Close()

	if err := stream.Send(&aiv1.RunVoiceSessionResponse{Payload: &aiv1.RunVoiceSessionResponse_Created{
		Created: &aiv1.VoiceSessionCreated{
			DialogId: conversation.ID.String(), Connection: address, InputRateHz: session.InputRateHz,
		},
	}}); err != nil {
		return err
	}

	commands := make(chan session.Command)

	go receiveCommands(stream, commands)

	return conversation.Serve(commands, func(event session.Event) error {
		resp, err := voiceEventToProto(event)
		if err != nil {
			return err
		}

		return stream.Send(resp)
	})
}

// receiveCommands closes commands when the caller closes its side, not when the
// stream breaks. It ends at the latest when RunVoiceSession returns.
func receiveCommands(stream voiceStream, commands chan<- session.Command) {
	for {
		req, err := stream.Recv()
		if stderrors.Is(err, io.EOF) {
			close(commands)

			return
		}

		command := session.Command{Err: err}
		if err == nil {
			command = voiceCommandFromProto(req)
		}

		select {
		case commands <- command:
		case <-stream.Context().Done():
			return
		}

		if command.Err != nil {
			return
		}
	}
}

func setupMisplaced(message string) error {
	return errors.InvalidArgument(message, errors.WithID("ai_hub.session.setup_misplaced"))
}

func voiceSetupFromProto(ctx context.Context, in *aiv1.VoiceSetup) (service.Call, session.Setup, error) {
	call, err := callFromProto(ctx, in)
	if err != nil {
		return service.Call{}, session.Setup{}, err
	}

	if in.GetPrompt() != nil {
		return service.Call{}, session.Setup{}, promptUnsupported()
	}

	if v := in.GetVoiceActivityDetection(); v != nil {
		if v.PrefixPaddingMs != nil {
			call.Params["prefix_padding_ms"] = v.GetPrefixPaddingMs()
		}

		if v.SilenceDurationMs != nil {
			call.Params["silence_duration_ms"] = v.GetSilenceDurationMs()
		}
	}

	if in.AllowInterruption != nil {
		call.Params["allow_interruption"] = in.GetAllowInterruption()
	}

	setup := session.Setup{
		Instructions: in.GetText(), StartMessage: in.GetStartMessage(), ReturnTranscript: in.GetReturnTranscript(),
	}

	if setup.Tools, err = toolsFromProto(in.GetTools()); err != nil {
		return service.Call{}, session.Setup{}, err
	}

	// TRIGGER_TURN_COMPLETE is the only trigger the contract has.
	for _, timer := range in.GetTimeoutEvents() {
		setup.Timers = append(setup.Timers, session.Timer{
			Name: timer.GetName(), After: time.Duration(timer.GetTimeoutSec()) * time.Second,
		})
	}

	return call, setup, nil
}

func voiceCommandFromProto(req *aiv1.RunVoiceSessionRequest) session.Command {
	switch payload := req.GetPayload().(type) {
	case *aiv1.RunVoiceSessionRequest_ToolReply:
		reply := payload.ToolReply

		output, err := structToJSON(reply.GetResult().GetOutput())
		if err != nil {
			return session.Command{Err: err}
		}

		return session.Command{Tool: &session.ToolReply{
			Result: aiprovider.ToolResult{
				ID: reply.GetResult().GetId(), Name: reply.GetResult().GetName(), Output: output,
				// The numbers of the port and of the contract are the same.
				Scheduling: aiprovider.ToolScheduling(reply.GetScheduling()),
			},
			WillContinue: reply.GetWillContinue(),
		}}
	case *aiv1.RunVoiceSessionRequest_TimeoutReply:
		return session.Command{Timeout: &session.TimeoutReply{
			ID: payload.TimeoutReply.GetId(), Output: payload.TimeoutReply.GetOutput(),
		}}
	default:
		return session.Command{Err: setupMisplaced("only the first message may be the setup")}
	}
}

func voiceEventToProto(event session.Event) (*aiv1.RunVoiceSessionResponse, error) {
	switch {
	case event.ToolCall != nil:
		call, err := toolCallToProto(*event.ToolCall)

		return &aiv1.RunVoiceSessionResponse{Payload: &aiv1.RunVoiceSessionResponse_ToolCall{ToolCall: call}}, err
	case event.Timeout != nil:
		return &aiv1.RunVoiceSessionResponse{Payload: &aiv1.RunVoiceSessionResponse_Timeout{
			Timeout: &aiv1.Timeout{Id: event.Timeout.ID, Name: event.Timeout.Name},
		}}, nil
	default:
		speaker := aiv1.Transcript_SPEAKER_MODEL
		if event.Transcript.Role == aiprovider.RoleUser {
			speaker = aiv1.Transcript_SPEAKER_PERSON
		}

		return &aiv1.RunVoiceSessionResponse{Payload: &aiv1.RunVoiceSessionResponse_Transcript{
			Transcript: &aiv1.Transcript{Speaker: speaker, Text: event.Transcript.Text},
		}}, nil
	}
}
