package model

import (
	"github.com/google/uuid"

	aiv1 "github.com/webitel/webitel-ai-hub/api/ai/v1"
)

// UnitType values of ai/v1.
const (
	UnitTokens      = int16(aiv1.UnitType_UNIT_TYPE_TOKENS)
	UnitSearchUnits = int16(aiv1.UnitType_UNIT_TYPE_SEARCH_UNITS)
)

// Keys of Model.Capabilities that the service reads or the seed writes.
const (
	CapabilityInputTokens  = "input_token_limit"
	CapabilityOutputTokens = "output_token_limit"
	// CapabilityBatchInputs and CapabilityBatchTokens limit one embedding call.
	CapabilityBatchInputs = "max_batch_inputs"
	CapabilityBatchTokens = "max_batch_tokens"
)

// Model is a platform-wide model catalog row (table ai.model).
//
// Tier, Type, UnitType and Source hold the numbers of the enums in webitel/protos
// (ai/v1): Tier, CapabilityType, UnitType and ModelSource. The database does not
// check the values, the service does.
type Model struct {
	ID           uuid.UUID      `db:"id"`
	Provider     string         `db:"provider"`
	Tier         int16          `db:"tier"`
	Type         int16          `db:"type"`
	Name         string         `db:"name"`
	UnitType     int16          `db:"unit_type"`
	Capabilities map[string]any `db:"capabilities"`
	Source       int16          `db:"source"`
}
