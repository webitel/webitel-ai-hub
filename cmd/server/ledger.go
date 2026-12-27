package server

import (
	"go.uber.org/fx"

	"github.com/webitel/webitel-go-kit/infra/health"

	"github.com/webitel/webitel-ai-hub/internal/service"
)

// ledgerModule runs the ledger. It must come before every module that needs the
// gRPC server: fx stops in the reverse order, and the last records appear only
// when the server has finished its calls.
var ledgerModule = fx.Module("ledger",
	fx.Provide(service.NewLedger),
	fx.Invoke(runLedger),
)

func runLedger(ledger *service.Ledger, probes *health.Registry, lc fx.Lifecycle) {
	probes.Critical("ledger", ledger.Check)
	lc.Append(fx.StartStopHook(ledger.Start, ledger.Stop))
}
