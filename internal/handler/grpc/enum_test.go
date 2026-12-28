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
	}

	for _, tt := range tests {
		if int32(tt.got) != tt.num {
			t.Errorf("model constant = %d, want %d of %s", tt.got, tt.num, tt.want)
		}
	}
}
