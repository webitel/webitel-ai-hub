package model

import "github.com/google/uuid"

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
