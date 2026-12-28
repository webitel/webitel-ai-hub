package grpc_test

import (
	"testing"

	"google.golang.org/grpc/codes"

	aiv1 "github.com/webitel/webitel-ai-hub/api/ai/v1"
)

func TestModels(t *testing.T) {
	ctx := newDomain(t)
	provider := t.Name()
	llm := createModel(t, provider, aiv1.Tier_TIER_CONSUMER, aiv1.CapabilityType_CAPABILITY_TYPE_LLM)
	tts := createModel(t, provider, aiv1.Tier_TIER_ENTERPRISE, aiv1.CapabilityType_CAPABILITY_TYPE_TTS)

	tests := []struct {
		name string
		req  *aiv1.ListModelsRequest
		want []string
	}{
		{"sorted by type", &aiv1.ListModelsRequest{Sort: "-type"}, []string{tts, llm}},
		{"types", &aiv1.ListModelsRequest{Types: []aiv1.CapabilityType{1, 3}}, []string{llm}},
		{"tiers", &aiv1.ListModelsRequest{Tiers: []aiv1.Tier{2}}, []string{tts}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.req.Provider = provider

			items := mustCall(t, ctx, api.models.ListModels, tt.req).GetItems()
			if len(items) != len(tt.want) {
				t.Fatalf("got %d models, want %d", len(items), len(tt.want))
			}

			for i, item := range items {
				if item.GetId() != tt.want[i] || item.GetCapabilities() != nil {
					t.Errorf("item %d = %v, want %s without capabilities", i, item, tt.want[i])
				}
			}
		})
	}

	got := mustCall(t, ctx, api.models.GetModel, &aiv1.GetModelRequest{Id: llm}).GetModel()
	if !got.GetCapabilities().GetFields()["tools"].GetBoolValue() || got.GetSource() != aiv1.ModelSource_MODEL_SOURCE_SEED {
		t.Errorf("model = %v", got)
	}

	_, err := call(ctx, api.models.GetModel, &aiv1.GetModelRequest{Id: "00000000-0000-0000-0000-000000000001"})
	wantError(t, err, codes.NotFound, "ai_hub.model.not_found")
}
