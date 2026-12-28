package grpc

import (
	"go.uber.org/fx"

	aiv1 "github.com/webitel/webitel-ai-hub/api/ai/v1"
	grpcsrv "github.com/webitel/webitel-ai-hub/infra/server/grpc"
)

// Module registers the ai/v1 services on the gRPC server.
var Module = fx.Module("handler",
	fx.Provide(
		NewConnectionServer,
		NewProfileServer,
		NewModelServer,
	),
	fx.Invoke(register),
)

func register(
	srv *grpcsrv.Server, connections *ConnectionServer, profiles *ProfileServer, models *ModelServer,
) {
	aiv1.RegisterConnectionServiceServer(srv, connections)
	aiv1.RegisterProfileServiceServer(srv, profiles)
	aiv1.RegisterModelServiceServer(srv, models)
}
