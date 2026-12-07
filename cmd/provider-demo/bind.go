package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/urfave/cli/v2"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/static"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// callConfig is one bound vendor call (CLI or HTTP).
type callConfig struct {
	// Key is an API key on the consumer tier and an access token on enterprise.
	Key     string
	Model   string
	BaseURL string
	Options json.RawMessage

	Tier    aiprovider.Tier
	Region  string
	Project string
}

func callConfigFromCLI(c *cli.Context) (callConfig, error) {
	cfg := callConfig{
		Key:     strings.TrimSpace(c.String("key")),
		Model:   strings.TrimSpace(c.String("model")),
		BaseURL: strings.TrimSpace(c.String("base-url")),
		Tier:    aiprovider.Tier(strings.TrimSpace(c.String("tier"))),
		Region:  strings.TrimSpace(c.String("region")),
		Project: strings.TrimSpace(c.String("project")),
	}
	if cfg.Key == "" {
		return callConfig{}, errors.New("key is required (flag or env)")
	}

	if cfg.Model == "" {
		return callConfig{}, errors.New("model is required")
	}

	raw := strings.TrimSpace(c.String("options"))
	if raw == "" {
		return cfg, nil
	}

	if !json.Valid([]byte(raw)) {
		return callConfig{}, errors.New("options must be valid JSON")
	}

	cfg.Options = json.RawMessage(raw)

	return cfg, nil
}

// override is what this request changes on the profile it names.
func (cfg callConfig) override() static.Override {
	return static.Override{
		Key:     cfg.Key,
		Model:   cfg.Model,
		BaseURL: cfg.BaseURL,
		Options: cfg.Options,
		Tier:    cfg.Tier,
		Region:  cfg.Region,
		Project: cfg.Project,
	}
}

func promptArg(c *cli.Context, fallback string) string {
	if c.NArg() > 0 {
		return strings.Join(c.Args().Slice(), " ")
	}

	return fallback
}

func textArgs(c *cli.Context, fallback []string) []string {
	if c.NArg() == 0 {
		return fallback
	}

	return c.Args().Slice()
}

func parseEmbedInputType(raw string) (aiprovider.EmbedInputType, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "unspecified":
		return aiprovider.EmbedInputTypeUnspecified, nil
	case "query", "search_query", "search-query":
		return aiprovider.EmbedInputTypeSearchQuery, nil
	case "document", "search_document", "search-document":
		return aiprovider.EmbedInputTypeSearchDocument, nil
	case "classification":
		return aiprovider.EmbedInputTypeClassification, nil
	case "clustering":
		return aiprovider.EmbedInputTypeClustering, nil
	default:
		return 0, fmt.Errorf("unknown input-type %q", raw)
	}
}

func mergeGeminiModality(existing json.RawMessage, modality string) (json.RawMessage, error) {
	mod := strings.ToUpper(strings.TrimSpace(modality))
	if mod == "" {
		mod = "AUDIO"
	}

	if mod != "AUDIO" && mod != "TEXT" {
		return nil, errors.New("modality must be AUDIO or TEXT")
	}

	root := make(map[string]any)
	if len(existing) > 0 {
		if err := json.Unmarshal(existing, &root); err != nil {
			return nil, fmt.Errorf("options: %w", err)
		}
	}

	section, ok := root["gemini"].(map[string]any)
	if !ok || section == nil {
		section = make(map[string]any)
	}

	section["responseModalities"] = []string{mod}
	root["gemini"] = section

	return json.Marshal(root)
}
