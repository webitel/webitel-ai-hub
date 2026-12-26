package cohere

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

// embedReply answers each request with one vector per text: [len(text)].
func embedReply(tokensPerCall int) func(http.ResponseWriter, string, map[string]any) {
	return func(w http.ResponseWriter, _ string, body map[string]any) {
		texts, _ := body["texts"].([]any)

		vectors := make([]string, 0, len(texts))
		for _, x := range texts {
			vectors = append(vectors, fmt.Sprintf("[%d]", len(x.(string))))
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"id":"e1","embeddings":{"float":[%s]},"meta":{"billed_units":{"input_tokens":%d}}}`,
			strings.Join(vectors, ","), tokensPerCall)
	}
}

func TestEmbed_SendsRoleDimensionsAndFloatVectors(t *testing.T) {
	t.Parallel()

	v := newVendor(t, embedReply(5))
	ec := resolve(t, v, (*registry.Registry).Embed, aiprovider.TierConsumer, aiprovider.Endpoint{ModelName: "embed-v4.0"})

	got, usage, err := ec.Embed(context.Background(), aiprovider.EmbedRequest{
		Inputs:     []string{"a", "bbb"},
		InputType:  aiprovider.EmbedInputTypeSearchQuery,
		Dimensions: 256,
	})
	if err != nil {
		t.Fatal(err)
	}

	want := []aiprovider.Embedding{{Index: 0, Vector: []float32{1}}, {Index: 1, Vector: []float32{3}}}
	if !reflect.DeepEqual(got.Vectors, want) {
		t.Errorf("vectors = %+v, want %+v", got.Vectors, want)
	}

	if usage.Tokens != 5 || usage.Chunks != 2 {
		t.Errorf("usage = %+v, want 5 tokens, 2 chunks", usage)
	}

	if got.Meta.ResponseID != "e1" || got.Meta.ResponseModel != "embed-v4.0" {
		t.Errorf("meta = %+v", got.Meta)
	}

	body := v.body(0)
	if body["model"] != "embed-v4.0" || body["input_type"] != "search_query" || body["output_dimension"] != float64(256) ||
		!reflect.DeepEqual(body["embedding_types"], []any{"float"}) || !reflect.DeepEqual(body["texts"], []any{"a", "bbb"}) {
		t.Errorf("request body = %v", body)
	}

	if v.paths[0] != "/v2/embed" || v.authHdrs[0] != "Bearer secret-key" {
		t.Errorf("path %q auth %q", v.paths[0], v.authHdrs[0])
	}
}

func TestEmbed_MapsEveryInputType(t *testing.T) {
	t.Parallel()

	want := map[aiprovider.EmbedInputType]string{
		aiprovider.EmbedInputTypeSearchQuery:    "search_query",
		aiprovider.EmbedInputTypeSearchDocument: "search_document",
		aiprovider.EmbedInputTypeClassification: "classification",
		aiprovider.EmbedInputTypeClustering:     "clustering",
	}

	for in, wire := range want {
		v := newVendor(t, embedReply(1))
		ec := resolve(t, v, (*registry.Registry).Embed, aiprovider.TierConsumer, aiprovider.Endpoint{ModelName: "m"})

		if _, _, err := ec.Embed(context.Background(), aiprovider.EmbedRequest{Inputs: []string{"x"}, InputType: in}); err != nil {
			t.Fatal(err)
		}

		if got := v.body(0)["input_type"]; got != wire {
			t.Errorf("input type %d: wire = %v, want %s", in, got, wire)
		}
	}
}

func TestEmbed_SplitsLargeRequestsAndKeepsOrder(t *testing.T) {
	t.Parallel()

	v := newVendor(t, embedReply(10))
	ec := aiprovider.Batched(resolve(t, v, (*registry.Registry).Embed, aiprovider.TierConsumer, aiprovider.Endpoint{ModelName: "m"}), aiprovider.BatchLimits{Inputs: 96})

	inputs := make([]string, 0, 200)
	for i := range 200 {
		inputs = append(inputs, strings.Repeat("x", i+1))
	}

	got, usage, err := ec.Embed(context.Background(), aiprovider.EmbedRequest{Inputs: inputs, InputType: aiprovider.EmbedInputTypeSearchDocument})
	if err != nil {
		t.Fatal(err)
	}

	if v.calls() != 3 {
		t.Fatalf("vendor calls = %d, want 3 (96+96+8)", v.calls())
	}

	for i, e := range got.Vectors {
		if e.Index != i || e.Vector[0] != float32(i+1) {
			t.Fatalf("vector %d = %+v, want index %d and value %d", i, e, i, i+1)
		}
	}

	if usage.Tokens != 30 || usage.Chunks != 200 {
		t.Errorf("usage = %+v, want 30 tokens, 200 chunks", usage)
	}
}

func TestEmbed_RejectsBadInputBeforeTheNetwork(t *testing.T) {
	t.Parallel()

	v := newVendor(t, embedReply(1))
	ec := resolve(t, v, (*registry.Registry).Embed, aiprovider.TierConsumer, aiprovider.Endpoint{ModelName: "m"})

	for name, req := range map[string]aiprovider.EmbedRequest{
		"no inputs":     {InputType: aiprovider.EmbedInputTypeSearchQuery},
		"no input type": {Inputs: []string{"x"}},
		"unknown type":  {Inputs: []string{"x"}, InputType: aiprovider.EmbedInputType(99)},
	} {
		if _, _, err := ec.Embed(context.Background(), req); !errors.Is(err, aiprovider.ErrInvalidRequest) {
			t.Errorf("%s: err = %v, want ErrInvalidRequest", name, err)
		}
	}

	if v.calls() != 0 {
		t.Errorf("vendor calls = %d, want 0", v.calls())
	}
}

func TestEmbed_MissingVectorsAreAFailure(t *testing.T) {
	t.Parallel()

	v := newVendor(t, jsonReply(200, `{"id":"e","embeddings":{"float":[[1]]}}`))
	ec := resolve(t, v, (*registry.Registry).Embed, aiprovider.TierConsumer, aiprovider.Endpoint{ModelName: "m"})

	_, _, err := ec.Embed(context.Background(), aiprovider.EmbedRequest{Inputs: []string{"a", "b"}, InputType: aiprovider.EmbedInputTypeSearchQuery})
	if !errors.Is(err, aiprovider.ErrFailed) {
		t.Errorf("err = %v, want ErrFailed", err)
	}
}

func TestEmbed_LaterBatchErrorFailsTheWholeRequest(t *testing.T) {
	t.Parallel()

	n := 0
	v := newVendor(t, func(w http.ResponseWriter, p string, b map[string]any) {
		n++
		if n == 2 {
			jsonReply(429, `{"message":"limit"}`)(w, p, b)

			return
		}

		embedReply(1)(w, p, b)
	})
	ec := aiprovider.Batched(resolve(t, v, (*registry.Registry).Embed, aiprovider.TierConsumer, aiprovider.Endpoint{ModelName: "m"}), aiprovider.BatchLimits{Inputs: 96})

	inputs := make([]string, 100)
	for i := range inputs {
		inputs[i] = "x"
	}

	got, _, err := ec.Embed(context.Background(), aiprovider.EmbedRequest{Inputs: inputs, InputType: aiprovider.EmbedInputTypeSearchQuery})
	if !errors.Is(err, aiprovider.ErrQuotaExceeded) || len(got.Vectors) != 0 {
		t.Errorf("err = %v, vectors = %d, want ErrQuotaExceeded and no partial result", err, len(got.Vectors))
	}
}
