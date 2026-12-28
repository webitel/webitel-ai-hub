package grpc

import (
	"go.uber.org/fx"

	"github.com/webitel/webitel-go-kit/infra/transport/grpcserver"

	aiv1 "github.com/webitel/webitel-ai-hub/api/ai/v1"
)

// Module registers the ai/v1 services on the gRPC server.
var Module = fx.Module("handler",
	fx.Provide(
		NewConnectionServer,
		NewProfileServer,
		NewModelServer,
		NewInferenceServer,
	),
	fx.Invoke(register),
)

func register(
	srv *grpcserver.Server, connections *ConnectionServer, profiles *ProfileServer, models *ModelServer,
	inference *InferenceServer,
) {
	aiv1.RegisterConnectionServiceServer(srv, connections)
	aiv1.RegisterProfileServiceServer(srv, profiles)
	aiv1.RegisterModelServiceServer(srv, models)
	aiv1.RegisterInferenceServiceServer(srv, inference)
}
