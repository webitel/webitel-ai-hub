package cohere

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

func jsonReply(status int, body string) func(http.ResponseWriter, string, map[string]any) {
	return func(w http.ResponseWriter, _ string, _ map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

var rerankDocs = []aiprovider.Document{{ID: "a", Text: "alpha"}, {ID: "b", Text: "beta"}, {ID: "c", Text: "gamma"}}

func TestRerank_MapsHitsToDocumentIDsAndBilledUnits(t *testing.T) {
	t.Parallel()

	v := newVendor(t, jsonReply(200, `{"id":"r1","results":[{"index":2,"relevance_score":0.9},{"index":0,"relevance_score":0.25}],"meta":{"billed_units":{"search_units":1}}}`))
	rr := resolve(t, v, (*registry.Registry).Rerank, aiprovider.TierConsumer, aiprovider.Endpoint{ModelName: "rerank-v3.5"})

	got, usage, err := rr.Rerank(context.Background(), aiprovider.RerankRequest{Query: "greek letters", Documents: rerankDocs})
	if err != nil {
		t.Fatal(err)
	}

	wantHits := []aiprovider.RankHit{{Index: 2, ID: "c", Score: 0.9}, {Index: 0, ID: "a", Score: 0.25}}
	if !reflect.DeepEqual(got.Hits, wantHits) {
		t.Errorf("hits = %+v, want %+v", got.Hits, wantHits)
	}

	if got.Meta.ResponseID != "r1" || got.Meta.ResponseModel != "rerank-v3.5" {
		t.Errorf("meta = %+v", got.Meta)
	}

	if usage.SearchUnits != 1 {
		t.Errorf("search units = %d, want the 1 billed search unit", usage.SearchUnits)
	}

	body := v.body(0)
	if body["model"] != "rerank-v3.5" || body["query"] != "greek letters" ||
		!reflect.DeepEqual(body["documents"], []any{"alpha", "beta", "gamma"}) {
		t.Errorf("request body = %v", body)
	}

	if v.authHdrs[0] != "Bearer secret-key" || v.paths[0] != "/v2/rerank" {
		t.Errorf("auth %q path %q", v.authHdrs[0], v.paths[0])
	}
}

func TestRerank_SearchUnitsFallBackToEstimateWhenNotBilled(t *testing.T) {
	t.Parallel()

	v := newVendor(t, jsonReply(200, `{"results":[{"index":0,"relevance_score":0.5}]}`))
	rr := resolve(t, v, (*registry.Registry).Rerank, aiprovider.TierConsumer, aiprovider.Endpoint{ModelName: "m"})

	_, usage, err := rr.Rerank(context.Background(), aiprovider.RerankRequest{Query: "q", Documents: rerankDocs})
	if err != nil {
		t.Fatal(err)
	}

	if usage.SearchUnits != 1 {
		t.Errorf("search units = %d, want 1 for 3 documents", usage.SearchUnits)
	}

	many := make([]aiprovider.Document, 101)
	for i := range many {
		many[i] = aiprovider.Document{ID: "d", Text: "t"}
	}

	_, usage, err = rr.Rerank(context.Background(), aiprovider.RerankRequest{Query: "q", Documents: many})
	if err != nil {
		t.Fatal(err)
	}

	if usage.SearchUnits != 2 {
		t.Errorf("search units = %d, want 2 for 101 documents", usage.SearchUnits)
	}
}

func TestRerank_RejectsBadInputBeforeTheNetwork(t *testing.T) {
	t.Parallel()

	v := newVendor(t, jsonReply(200, `{}`))
	rr := resolve(t, v, (*registry.Registry).Rerank, aiprovider.TierConsumer, aiprovider.Endpoint{ModelName: "m"})

	for name, req := range map[string]aiprovider.RerankRequest{
		"no query":     {Documents: rerankDocs},
		"no documents": {Query: "q"},
	} {
		if _, _, err := rr.Rerank(context.Background(), req); !errors.Is(err, aiprovider.ErrInvalidRequest) {
			t.Errorf("%s: err = %v, want ErrInvalidRequest", name, err)
		}
	}

	if v.calls() != 0 {
		t.Errorf("vendor calls = %d, want 0", v.calls())
	}
}

func TestRerank_AnswerOutsideTheRequestIsAFailure(t *testing.T) {
	t.Parallel()

	v := newVendor(t, jsonReply(200, `{"results":[{"index":7,"relevance_score":0.5}]}`))
	rr := resolve(t, v, (*registry.Registry).Rerank, aiprovider.TierConsumer, aiprovider.Endpoint{ModelName: "m"})

	if _, _, err := rr.Rerank(context.Background(), aiprovider.RerankRequest{Query: "q", Documents: rerankDocs}); !errors.Is(err, aiprovider.ErrFailed) {
		t.Errorf("err = %v, want ErrFailed", err)
	}
}

func TestRerank_VendorErrorKeepsItsClass(t *testing.T) {
	t.Parallel()

	v := newVendor(t, jsonReply(429, `{"message":"limit"}`))
	rr := resolve(t, v, (*registry.Registry).Rerank, aiprovider.TierConsumer, aiprovider.Endpoint{ModelName: "m"})

	_, _, err := rr.Rerank(context.Background(), aiprovider.RerankRequest{Query: "q", Documents: rerankDocs})
	if !errors.Is(err, aiprovider.ErrQuotaExceeded) {
		t.Errorf("err = %v, want ErrQuotaExceeded", err)
	}
}
