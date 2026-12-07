package hub_test

import (
	"context"
	"testing"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

type ctxKey struct{}

// byContext answers with the model the request context names, the way a store
// answers for the tenant the context carries.
type byContext struct{}

func (byContext) Get(ctx context.Context, _ string) (hub.Target, error) {
	model, _ := ctx.Value(ctxKey{}).(string)

	return target("vendor", model), nil
}

func TestProfiles_lookupSeesTheRequestContext(t *testing.T) {
	reg, err := registry.New(vendor{embed: scriptedEmbed{}})
	if err != nil {
		t.Fatalf("registry: %v", err)
	}

	l := &ledger{}
	h := hub.New(reg, byContext{}, l)

	ctx := context.WithValue(context.Background(), ctxKey{}, "tenant-model")
	if _, err := h.Embed(ctx, "embed", aiprovider.EmbedRequest{}); err != nil {
		t.Fatalf("Embed: %v", err)
	}

	if recs := l.all(); len(recs) != 1 || recs[0].Model != "tenant-model" {
		t.Fatalf("records = %+v", recs)
	}
}
