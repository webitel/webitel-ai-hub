package postgres

import (
	"go.uber.org/fx"

	"github.com/webitel/webitel-ai-hub/internal/store"
)

// Module provides the PostgreSQL stores as the storage contracts.
var Module = fx.Module("store",
	fx.Provide(
		fx.Annotate(NewConnectionStore, fx.As(new(store.ConnectionStore))),
		fx.Annotate(NewModelStore, fx.As(new(store.ModelStore))),
	),
)
