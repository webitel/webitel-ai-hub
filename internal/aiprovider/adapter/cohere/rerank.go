package cohere

import (
	"context"
	"errors"
	"fmt"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// Rerank implements aiprovider.RerankClient.
func (c *client) Rerank(ctx context.Context, req aiprovider.RerankRequest) (aiprovider.RerankResponse, aiprovider.RerankUsage, error) {
	if req.Query == "" {
		return aiprovider.RerankResponse{}, aiprovider.RerankUsage{}, aiprovider.InvalidRequest(errors.New("cohere: rerank query is empty"))
	}

	if len(req.Documents) == 0 {
		return aiprovider.RerankResponse{}, aiprovider.RerankUsage{}, aiprovider.InvalidRequest(errors.New("cohere: rerank documents are empty"))
	}

	docs := make([]string, 0, len(req.Documents))
	for _, d := range req.Documents {
		docs = append(docs, d.Text)
	}

	var resp rerankResponse
	if err := c.api.call(ctx, "/v2/rerank", rerankRequest{Model: c.model, Query: req.Query, Documents: docs}, &resp); err != nil {
		return aiprovider.RerankResponse{}, aiprovider.RerankUsage{}, mapError(err)
	}

	hits := make([]aiprovider.RankHit, 0, len(resp.Results))

	for _, r := range resp.Results {
		if r.Index < 0 || r.Index >= len(req.Documents) {
			return aiprovider.RerankResponse{}, aiprovider.RerankUsage{},
				aiprovider.Failed(fmt.Errorf("cohere: rerank hit is outside the %d documents sent", len(req.Documents)))
		}

		hits = append(hits, aiprovider.RankHit{Index: r.Index, ID: req.Documents[r.Index].ID, Score: r.RelevanceScore})
	}

	out := aiprovider.RerankResponse{
		Hits: hits,
		Meta: aiprovider.Meta{ResponseModel: c.model, ResponseID: resp.ID},
	}

	return out, aiprovider.RerankUsage{Pairs: rerankPairs(&resp, len(req.Documents))}, nil
}

// rerankPairs is the billed search units. Cohere bills one unit per query with
// up to 100 documents; without a billed figure the document count stands in.
func rerankPairs(resp *rerankResponse, documents int) int64 {
	if resp.Meta != nil {
		if units := resp.Meta.BilledUnits.search(); units > 0 {
			return units
		}
	}

	return int64(documents)
}
