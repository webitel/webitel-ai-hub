package main

import (
	"encoding/json"
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestParseEmbedInputType(t *testing.T) {
	t.Parallel()

	got, err := parseEmbedInputType("query")
	if err != nil {
		t.Fatal(err)
	}

	if got != aiprovider.EmbedInputTypeSearchQuery {
		t.Fatalf("got %v", got)
	}

	if _, err := parseEmbedInputType("nope"); err == nil {
		t.Fatal("expected error")
	}
}

func TestMergeGeminiModality(t *testing.T) {
	t.Parallel()

	raw, err := mergeGeminiModality(nil, "TEXT")
	if err != nil {
		t.Fatal(err)
	}

	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}

	section, ok := root["gemini"].(map[string]any)
	if !ok {
		t.Fatalf("missing gemini section: %s", raw)
	}

	mods, ok := section["responseModalities"].([]any)
	if !ok || len(mods) != 1 || mods[0] != "TEXT" {
		t.Fatalf("modalities=%v", section["responseModalities"])
	}
}

func TestMergeOptionsJSON(t *testing.T) {
	t.Parallel()

	base, err := mergeGeminiModality(nil, "AUDIO")
	if err != nil {
		t.Fatal(err)
	}

	merged, err := mergeOptionsJSON(base, `{"gemini":{"temperature":0.2}}`)
	if err != nil {
		t.Fatal(err)
	}

	var root map[string]any
	if err := json.Unmarshal(merged, &root); err != nil {
		t.Fatal(err)
	}

	section := root["gemini"].(map[string]any)
	if section["temperature"] != 0.2 {
		t.Fatalf("temperature=%v", section["temperature"])
	}

	mods := section["responseModalities"].([]any)
	if len(mods) != 1 || mods[0] != "AUDIO" {
		t.Fatalf("modalities=%v", mods)
	}
}
