package service

import "go.uber.org/fx"

// Module provides the services.
var Module = fx.Module("service",
	fx.Provide(
		NewConnectionService,
		NewProfileService,
		NewModelService,
		NewConnector,
		NewModelProbe,
		NewInferenceService,
	),
)
