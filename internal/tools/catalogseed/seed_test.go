package main

import (
	"strings"
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/model"
)

var (
	consumer   = aiprovider.Descriptor{Provider: "gemini", Tier: aiprovider.TierConsumer}
	enterprise = aiprovider.Descriptor{Provider: "gemini", Tier: aiprovider.TierEnterprise}
	cohere     = aiprovider.Descriptor{Provider: "cohere", Tier: aiprovider.TierConsumer}
)

func TestCatalogRow(t *testing.T) {
	text := []aiprovider.CapabilityType{aiprovider.CapabilityTypeLLM}

	tests := []struct {
		surface aiprovider.Descriptor
		name    string
		types   []aiprovider.CapabilityType
		want    int16 // 0: left out
	}{
		{consumer, "gemini-3.8-flash", text, model.TypeLLM},
		{consumer, "gemini-3-flash-preview", text, model.TypeLLM},
		{consumer, "gemini-3.8-flash-tts", text, model.TypeTTS},
		{consumer, "gemini-2.5-flash-preview-tts", text, model.TypeTTS},
		{consumer, "gemini-3.8-live", []aiprovider.CapabilityType{aiprovider.CapabilityTypeRealtime}, model.TypeRealtime},
		{consumer, "gemini-embedding-001", []aiprovider.CapabilityType{aiprovider.CapabilityTypeEmbedding}, model.TypeEmbedding},
		{consumer, "gemini-3.8-flash-live", text, 0}, // the key cannot open a session
		{consumer, "gemini-live-1", text, model.TypeRealtime},
		{consumer, "gemini-live-1", nil, model.TypeRealtime},
		{consumer, "gemini-live-duplex-1", text, 0},
		{consumer, "gemini-decision-2", text, 0},
		{consumer, "gemini-flash-latest", text, 0},
		{consumer, "gemini-3.1-flash-image", text, 0},
		{consumer, "gemini-3.5-transcribe-live", nil, 0},
		{consumer, "imagen-5", nil, 0},
		{enterprise, "gemini-3.8-flash", nil, model.TypeLLM}, // Vertex reports no types
		{cohere, "command-a-03-2025", text, model.TypeLLM},
		{cohere, "rerank-v5.0-pro", []aiprovider.CapabilityType{aiprovider.CapabilityTypeReranker}, model.TypeReranker},
		{cohere, "command-a-translate-08-2025", text, 0},
	}

	for _, tt := range tests {
		row, reason := catalogRow(tt.surface, aiprovider.Model{Name: tt.name, Types: tt.types})
		if row.Type != tt.want || (reason == "") != (tt.want != 0) {
			t.Errorf("%s %s: type = %d (%s), want %d", tt.surface.Tier, tt.name, row.Type, reason, tt.want)
		}
	}

	if _, reason := catalogRow(cohere, aiprovider.Model{Name: "command-r", Types: text, Deprecated: true}); reason == "" {
		t.Error("a deprecated model got into the catalog")
	}
}

func TestMigration(t *testing.T) {
	row, _ := catalogRow(cohere, aiprovider.Model{Name: "embed-v5.0-pro", InputTokenLimit: 128000})

	got, err := migration("cohere", model.TierConsumer, []model.Model{row, {Name: "it's", Type: 1, UnitType: 1}})
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{
		"-- +goose Up\n", "-- +goose Down\n",
		// Profiles refer to these ids: they must never change.
		"('daae903c-84a5-5546-a9cb-3b7f9d738fb6', 'cohere', 1, 1, 'it''s', 1, 'null'),\n    ('0ae2bb4b-2e11-5d61-b24b-194043b4732b', 'cohere', 1, 4, 'embed-v5.0-pro', 1, " +
			`'{"input_token_limit":128000,"max_batch_inputs":96}')`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the migration has no %q:\n%s", want, got)
		}
	}
}
