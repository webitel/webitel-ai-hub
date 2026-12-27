package gemini

import (
	"context"
	"errors"
	"strings"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

const (
	// modelsPageSize is the maximum Agent Platform accepts; it rejects a larger
	// page. The consumer API takes it too.
	modelsPageSize = 300
	// maxModelPages stops a vendor that never ends its list.
	maxModelPages = 50
)

// ListModels implements aiprovider.ModelsClient. On the consumer API it lists
// the models of the key; on Agent Platform the Google publisher models, which come
// without supported actions and so without types.
func (c *client) ListModels(ctx context.Context) ([]aiprovider.Model, error) {
	page, err := c.sdk.models.List(ctx, &genai.ListModelsConfig{PageSize: modelsPageSize})
	if err != nil {
		return nil, mapError(err)
	}

	var out []aiprovider.Model

	for range maxModelPages {
		for _, m := range page.Items {
			if m != nil {
				out = append(out, modelOf(m))
			}
		}

		if page.NextPageToken == "" {
			return out, nil
		}

		if page, err = page.Next(ctx); err != nil {
			return nil, mapError(err)
		}
	}

	return nil, aiprovider.Failed(errors.New("gemini: model list has too many pages"))
}

func modelOf(m *genai.Model) aiprovider.Model {
	name := strings.TrimPrefix(m.Name, "publishers/google/")

	out := aiprovider.Model{
		Name:             strings.TrimPrefix(name, "models/"),
		DisplayName:      m.DisplayName,
		Operations:       m.SupportedActions,
		InputTokenLimit:  int(m.InputTokenLimit),
		OutputTokenLimit: int(m.OutputTokenLimit),
	}

	for _, action := range m.SupportedActions {
		switch action {
		case "generateContent":
			out.Types = append(out.Types, aiprovider.CapabilityTypeLLM)
		case "embedContent":
			out.Types = append(out.Types, aiprovider.CapabilityTypeEmbedding)
		case "bidiGenerateContent":
			out.Types = append(out.Types, aiprovider.CapabilityTypeRealtime)
		}
	}

	return out
}

var _ aiprovider.ModelsClient = (*client)(nil)
