package aiprovider_test

import (
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestUnaryResponsesExposeMeta(t *testing.T) {
	t.Parallel()

	meta := aiprovider.Meta{ResponseModel: "m", ResponseID: "r", RequestID: "q"}

	responses := []aiprovider.MetaProvider{
		aiprovider.LLMResponse{Meta: meta},
		aiprovider.EmbedResponse{Meta: meta},
		aiprovider.RerankResponse{Meta: meta},
		aiprovider.TranscribeResponse{Meta: meta},
	}

	for _, r := range responses {
		if got := r.ResponseMeta(); got != meta {
			t.Fatalf("ResponseMeta = %+v", got)
		}
	}
}
