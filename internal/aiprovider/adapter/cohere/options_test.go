package cohere

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

func TestOptionsArePerCall(t *testing.T) {
	t.Parallel()

	chatKey := json.RawMessage(`{"cohere":{"temperature":0.2,"k":1}}`)

	var (
		embed  embedOptions
		rerank rerankOptions
	)

	for name, opts := range map[string]any{"embed": &embed, "rerank": &rerank} {
		if err := parseOptions(chatKey, opts); !errors.Is(err, aiprovider.ErrInvalidRequest) {
			t.Errorf("%s: err = %v, want ErrInvalidRequest", name, err)
		}
	}
}

func TestEmbedAndRerankOptionsReachTheWire(t *testing.T) {
	t.Parallel()

	v := newVendor(t, jsonReply(200, `{"id":"e","embeddings":{"float":[[0.1]]}}`))
	embedder := resolve(t, v, (*registry.Registry).Embed, aiprovider.TierConsumer, aiprovider.Endpoint{
		ModelName:       "embed-v4.0",
		ProviderOptions: json.RawMessage(`{"cohere":{"truncate":"NONE","max_tokens":256,"priority":3}}`),
	})

	_, _, err := embedder.Embed(context.Background(), aiprovider.EmbedRequest{
		Inputs: []string{"a"}, InputType: aiprovider.EmbedInputTypeSearchQuery,
	})
	if err != nil {
		t.Fatal(err)
	}

	body := v.body(0)
	if body["truncate"] != "NONE" || body["max_tokens"] != float64(256) || body["priority"] != float64(3) {
		t.Errorf("embed body = %v", body)
	}

	v = newVendor(t, jsonReply(200, `{"id":"r","results":[{"index":0,"relevance_score":0.5}]}`))
	reranker := resolve(t, v, (*registry.Registry).Rerank, aiprovider.TierConsumer, aiprovider.Endpoint{
		ModelName:       "rerank-v3.5",
		ProviderOptions: json.RawMessage(`{"cohere":{"max_tokens_per_doc":512,"priority":4}}`),
	})

	if _, _, err := reranker.Rerank(context.Background(), aiprovider.RerankRequest{
		Query: "q", Documents: []aiprovider.Document{{ID: "d", Text: "t"}},
	}); err != nil {
		t.Fatal(err)
	}

	body = v.body(0)
	if body["max_tokens_per_doc"] != float64(512) || body["priority"] != float64(4) {
		t.Errorf("rerank body = %v", body)
	}
}

func TestGenerate_ThinkingAndPriorityReachTheWire(t *testing.T) {
	t.Parallel()

	v := newVendor(t, jsonReply(200, textReply))
	llm := llmFor(t, v, aiprovider.Endpoint{ProviderOptions: json.RawMessage(
		`{"cohere":{"thinking":{"type":"disabled"},"priority":5}}`,
	)})

	if _, _, err := llm.Generate(context.Background(), aiprovider.LLMRequest{Messages: []aiprovider.Message{userText("hi")}}); err != nil {
		t.Fatal(err)
	}

	body := v.body(0)
	if got, ok := body["thinking"].(map[string]any); !ok || got["type"] != "disabled" || body["priority"] != float64(5) {
		t.Errorf("body = %v", body)
	}
}

// A profile is checked by building its client, so the constructor refuses what the
// call would refuse.
func TestConstructorsRefuseUnusableSettings(t *testing.T) {
	t.Parallel()

	adapter := Consumer(&http.Client{})
	llm := builds(adapter.LLM)
	embed := builds(adapter.Embed)
	rerank := builds(adapter.Rerank)

	for _, tt := range []struct {
		name            string
		build           func(aiprovider.Endpoint) error
		options, params string
		ok              bool
	}{
		{"llm", llm, ``, ``, true},
		{"llm", llm, `{"safety_mode":"OFF","thinking":{"type":"enabled"}}`, `{"temperature":0.5}`, true},
		{"llm", llm, `{"safety_mode":"off"}`, ``, false},
		{"llm", llm, `{"thinking":{"type":"on"}}`, ``, false},
		{"llm", llm, ``, `{"temperature":"hot"}`, false},
		{"embed", embed, `{"truncate":"END"}`, ``, true},
		{"embed", embed, `{"truncate":"MIDDLE"}`, ``, false},
		{"rerank", rerank, `{"priority":1}`, ``, true},
		{"rerank", rerank, `{"temperature":1}`, ``, false},
	} {
		ep := aiprovider.Endpoint{ModelName: "m", Params: []byte(tt.params)}
		if tt.options != "" {
			ep.ProviderOptions = []byte(`{"cohere":` + tt.options + `}`)
		}

		if err := tt.build(ep); tt.ok != (err == nil) || !tt.ok && !errors.Is(err, aiprovider.ErrInvalidRequest) {
			t.Errorf("%s with options %s and params %s: %v", tt.name, tt.options, tt.params, err)
		}
	}
}

// builds reports why a constructor refuses an endpoint.
func builds[C any](constructor registry.Constructor[C]) func(aiprovider.Endpoint) error {
	return func(ep aiprovider.Endpoint) error {
		_, err := constructor(ep, aiprovider.NewCredential(aiprovider.CredentialAPIKey, "k"))

		return err
	}
}
