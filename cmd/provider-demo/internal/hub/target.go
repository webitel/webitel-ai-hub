package hub

import (
	"context"

	"github.com/google/uuid"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// Target is everything the registry needs to bind one provider call.
type Target struct {
	// ConnectionID names the stored connection the target came from, so a trace
	// and a ledger record say whose spend it was. The zero value means the target
	// is not a stored connection (the demo's in-memory profiles).
	ConnectionID uuid.UUID

	Descriptor aiprovider.Descriptor
	Endpoint   aiprovider.Endpoint
	Credential aiprovider.Credential
}

// Profiles maps a profile name to its target. A service reads profile and
// connection from its store here, for the tenant the context carries; the demo
// keeps them in memory.
type Profiles interface {
	Get(ctx context.Context, name string) (Target, error)
}
