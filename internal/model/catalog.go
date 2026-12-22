package model

import (
	"encoding/json"

	"github.com/google/uuid"
)

// Model is a platform-wide model catalog row (table ai.model).
//
// Tier, Type, UnitType and Source hold the numbers of the enums in webitel/protos
// (ai/v1): Tier, CapabilityType, UnitType and ModelSource. The database does not
// check the values, the service does.
type Model struct {
	ID           uuid.UUID       `json:"id" db:"id"`
	Provider     string          `json:"provider" db:"provider"`
	Tier         int16           `json:"tier" db:"tier"`
	Type         int16           `json:"type" db:"type"`
	Name         string          `json:"name" db:"name"`
	UnitType     int16           `json:"unit_type" db:"unit_type"`
	Capabilities json.RawMessage `json:"capabilities" db:"capabilities"`
	Source       int16           `json:"source" db:"source"`
}
