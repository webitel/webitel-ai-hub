package hub

import (
	"context"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// RerankResult is the answer of Hub.Rerank.
type RerankResult struct {
	Response aiprovider.RerankResponse
	Usage    aiprovider.RerankUsage
	TraceID  string
}

// Rerank ranks req.Documents against req.Query with the profile's model.
func (h *Hub) Rerank(ctx context.Context, profile string, req aiprovider.RerankRequest) (RerankResult, error) {
	resp, usage, traceID, err := unary(ctx, h, profile, KindRerank,
		func(ctx context.Context, c aiprovider.RerankClient) (aiprovider.RerankResponse, aiprovider.RerankUsage, error) {
			return c.Rerank(ctx, req)
		},
		func(rec *UsageRecord, u aiprovider.RerankUsage) { rec.Rerank = &u })

	return RerankResult{Response: resp, Usage: usage, TraceID: traceID}, err
}
