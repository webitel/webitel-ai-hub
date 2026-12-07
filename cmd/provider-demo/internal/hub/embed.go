package hub

import (
	"context"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// EmbedResult is the answer of Hub.Embed.
type EmbedResult struct {
	Response aiprovider.EmbedResponse
	Usage    aiprovider.EmbedUsage
	TraceID  string
}

// Embed embeds req.Inputs with the profile's model. Once a target is chosen the
// call writes exactly one ledger record, also when it fails.
func (h *Hub) Embed(ctx context.Context, profile string, req aiprovider.EmbedRequest) (EmbedResult, error) {
	resp, usage, traceID, err := unary(ctx, h, profile, KindEmbed,
		func(ctx context.Context, c aiprovider.EmbedClient) (aiprovider.EmbedResponse, aiprovider.EmbedUsage, error) {
			return c.Embed(ctx, req)
		},
		func(rec *UsageRecord, u aiprovider.EmbedUsage) { rec.Embed = &u })

	return EmbedResult{Response: resp, Usage: usage, TraceID: traceID}, err
}
