package grpc_test

import (
	"testing"

	aiv1 "github.com/webitel/webitel-ai-hub/api/ai/v1"
	"github.com/webitel/webitel-ai-hub/internal/model"
)

// The service rules use their own names for the contract enum values.
func TestModelConstantsMatchContract(t *testing.T) {
	tests := []struct {
		got  int16
		want interface{ String() string }
		num  int32
	}{
		{model.TierConsumer, aiv1.Tier_TIER_CONSUMER, int32(aiv1.Tier_TIER_CONSUMER)},
		{model.TierEnterprise, aiv1.Tier_TIER_ENTERPRISE, int32(aiv1.Tier_TIER_ENTERPRISE)},
		{model.TypeLLM, llm, int32(llm)},
		{model.TypeTTS, tts, int32(tts)},
		{model.TypeEmbedding, embedding, int32(embedding)},
		{model.TypeRealtime, aiv1.CapabilityType_CAPABILITY_TYPE_REALTIME, int32(aiv1.CapabilityType_CAPABILITY_TYPE_REALTIME)},
		{model.StateActive, aiv1.ProfileState_PROFILE_STATE_ACTIVE, int32(aiv1.ProfileState_PROFILE_STATE_ACTIVE)},
		{model.StateDisabled, aiv1.ProfileState_PROFILE_STATE_DISABLED, int32(aiv1.ProfileState_PROFILE_STATE_DISABLED)},
		{model.StateArchived, aiv1.ProfileState_PROFILE_STATE_ARCHIVED, int32(aiv1.ProfileState_PROFILE_STATE_ARCHIVED)},
		{model.CaptureAll, aiv1.ContentCaptureMode_CONTENT_CAPTURE_MODE_ALL, int32(aiv1.ContentCaptureMode_CONTENT_CAPTURE_MODE_ALL)},
		{model.CaptureErrors, aiv1.ContentCaptureMode_CONTENT_CAPTURE_MODE_ERRORS, int32(aiv1.ContentCaptureMode_CONTENT_CAPTURE_MODE_ERRORS)},
	}

	for _, tt := range tests {
		if int32(tt.got) != tt.num {
			t.Errorf("model constant = %d, want %d of %s", tt.got, tt.num, tt.want)
		}
	}
}
