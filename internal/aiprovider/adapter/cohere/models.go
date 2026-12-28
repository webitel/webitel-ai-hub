package cohere

import (
	"context"
	"errors"
	"net/url"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// maxModelPages stops a vendor that never ends its list.
const maxModelPages = 50

type modelsResponse struct {
	Models []struct {
		Name          string   `json:"name"`
		Endpoints     []string `json:"endpoints"`
		ContextLength float64  `json:"context_length"`
		IsDeprecated  bool     `json:"is_deprecated"`
	} `json:"models"`
	NextPageToken string `json:"next_page_token"`
}

// ListModels implements aiprovider.ModelsClient.
func (c *client) ListModels(ctx context.Context) ([]aiprovider.Model, error) {
	var out []aiprovider.Model

	query := url.Values{"page_size": {"1000"}}

	for range maxModelPages {
		var resp modelsResponse
		if err := c.api.get(ctx, "/v1/models?"+query.Encode(), &resp); err != nil {
			return nil, mapError(err)
		}

		for _, m := range resp.Models {
			model := aiprovider.Model{
				Name:            m.Name,
				Operations:      m.Endpoints,
				InputTokenLimit: int(m.ContextLength),
				Deprecated:      m.IsDeprecated,
			}

			for _, e := range m.Endpoints {
				switch e {
				case "chat":
					model.Types = append(model.Types, aiprovider.CapabilityTypeLLM)
				case "embed":
					model.Types = append(model.Types, aiprovider.CapabilityTypeEmbedding)
				case "rerank":
					model.Types = append(model.Types, aiprovider.CapabilityTypeReranker)
				}
			}

			out = append(out, model)
		}

		if resp.NextPageToken == "" {
			return out, nil
		}

		query.Set("page_token", resp.NextPageToken)
	}

	return nil, aiprovider.Failed(errors.New("cohere: model list has too many pages"))
}

var _ aiprovider.ModelsClient = (*client)(nil)
