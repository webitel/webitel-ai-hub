package cohere

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

func TestListModels_ReadsEveryPageWithoutAModel(t *testing.T) {
	t.Parallel()

	var queries []string

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer k" {
			w.WriteHeader(http.StatusTeapot)

			return
		}

		queries = append(queries, r.URL.RawQuery)

		if r.URL.Query().Get("page_token") == "" {
			_, _ = io.WriteString(w, `{"models":[{"name":"command-x","endpoints":["chat","summarize"],"context_length":256000}],"next_page_token":"p2"}`)

			return
		}

		_, _ = io.WriteString(w, `{"models":[{"name":"rerank-x","endpoints":["rerank"],"is_deprecated":true}]}`)
	}))
	defer srv.Close()

	reg, err := registry.New(Consumer(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}

	lister, err := reg.Models(aiprovider.Descriptor{Provider: "cohere", Tier: aiprovider.TierConsumer},
		aiprovider.Endpoint{BaseURL: srv.URL},
		aiprovider.NewCredential(aiprovider.CredentialAPIKey, "k"))
	if err != nil {
		t.Fatal(err)
	}

	got, err := lister.ListModels(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 2 || got[0].Name != "command-x" || got[0].InputTokenLimit != 256000 ||
		!slices.Equal(got[0].Types, []aiprovider.CapabilityType{aiprovider.CapabilityTypeLLM}) ||
		got[1].Name != "rerank-x" || !got[1].Deprecated {
		t.Fatalf("models = %+v", got)
	}

	if want := []string{"page_size=1000", "page_size=1000&page_token=p2"}; !slices.Equal(queries, want) {
		t.Fatalf("queries = %v, want %v", queries, want)
	}
}
