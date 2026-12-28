package server

import (
	"context"
	"log/slog"
	"strings"

	"go.uber.org/fx"

	"github.com/webitel/webitel-go-kit/infra/health"
	"github.com/webitel/webitel-go-kit/infra/transport/grpcserver"
	"github.com/webitel/webitel-go-kit/pkg/logging"

	"github.com/webitel/webitel-ai-hub/api/aibots"
	"github.com/webitel/webitel-ai-hub/config"
	handler "github.com/webitel/webitel-ai-hub/internal/handler/grpc"
	"github.com/webitel/webitel-ai-hub/internal/service"
	"github.com/webitel/webitel-ai-hub/internal/service/session"
)

// voiceModule runs the server of the audio streams. It must come before every
// module that needs the main gRPC server: fx stops in the reverse order, and the
// audio has to flow until the main server has finished its voice sessions.
var voiceModule = fx.Module("voice",
	fx.Provide(
		func(cfg *config.Config, calls *service.InferenceService, log *slog.Logger) (*session.Service, error) {
			return session.NewService(calls, log, cfg.Voice.MaxSessions)
		},
		handler.NewConverseServer,
		newAudioServer,
		func(s *audioServer) handler.AudioAddress { return s.address },
	),
	fx.Invoke(runAudioServer),
)

// audioServer takes the audio streams of FreeSWITCH. mod_grpc speaks plaintext
// and sends no token, so it cannot use the main server: the id of the session is
// what admits a stream.
type audioServer struct {
	*grpcserver.Server
}

func newAudioServer(cfg *config.Config, converse *handler.ConverseServer, log *logging.Logger) (*audioServer, error) {
	srv, err := grpcserver.New(
		grpcserver.Config{Addr: cfg.Voice.Addr, Advertise: cfg.Voice.Advertise},
		grpcserver.WithoutAuth(), grpcserver.WithLogger(log),
	)
	if err != nil {
		return nil, err
	}

	aibots.RegisterConverseServiceServer(srv, converse)

	return &audioServer{Server: srv}, nil
}

// address is the host:port FreeSWITCH opens the audio stream to.
func (s *audioServer) address() (string, error) {
	endpoint, err := s.Endpoint()

	return strings.TrimPrefix(endpoint, "grpc://"), err
}

func runAudioServer(srv *audioServer, probes *health.Registry, lc fx.Lifecycle) {
	probes.Critical("voice_audio", func(context.Context) error { return srv.Err() })
	lc.Append(fx.StartStopHook(srv.Start, srv.Stop))
}
