package gemini

import (
	"slices"
	"testing"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestListModels_TrimsPrefixAndMapsActions(t *testing.T) {
	t.Parallel()

	fake := &fakeModels{listed: []*genai.Model{
		{Name: "models/gemini-x", InputTokenLimit: 100, SupportedActions: []string{"generateContent", "countTokens"}},
		{Name: "publishers/google/models/gemini-y"},
	}}
	c := newClient(aiprovider.TierEnterprise, fake)

	got, err := c.ListModels(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if fake.listCfg.PageSize > 300 {
		t.Errorf("page size = %d, Agent Platform takes at most 300", fake.listCfg.PageSize)
	}

	if len(got) != 2 || got[0].Name != "gemini-x" || got[0].InputTokenLimit != 100 ||
		!slices.Equal(got[0].Types, []aiprovider.CapabilityType{aiprovider.CapabilityTypeLLM}) ||
		got[1].Name != "gemini-y" || got[1].Types != nil {
		t.Fatalf("models = %+v", got)
	}
}
