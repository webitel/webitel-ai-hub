package hub_test

import (
	"context"
	"testing"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

type scriptedRerank struct {
	resp  aiprovider.RerankResponse
	usage aiprovider.RerankUsage
}

func (s scriptedRerank) Rerank(context.Context, aiprovider.RerankRequest) (aiprovider.RerankResponse, aiprovider.RerankUsage, error) {
	return s.resp, s.usage, nil
}

func TestRerank_returnsHitsAndRecordsPairs(t *testing.T) {
	want := aiprovider.RerankResponse{Hits: []aiprovider.RankHit{{Index: 1, ID: "b", Score: 0.9}}}
	h, l := newHub(t, vendor{rerank: scriptedRerank{resp: want, usage: aiprovider.RerankUsage{Pairs: 3}}})

	res, err := h.Rerank(context.Background(), "rerank", aiprovider.RerankRequest{Query: "q"})
	if err != nil {
		t.Fatalf("Rerank: %v", err)
	}

	if len(res.Response.Hits) != 1 || res.Response.Hits[0].ID != "b" {
		t.Fatalf("hits = %+v", res.Response.Hits)
	}

	recs := l.all()
	if len(recs) != 1 || recs[0].Kind != hub.KindRerank || recs[0].Rerank == nil || recs[0].Rerank.Pairs != 3 {
		t.Fatalf("records = %+v", recs)
	}
}
