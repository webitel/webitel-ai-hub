package migrations

import "testing"

func TestSchemaVersionTable(t *testing.T) {
	if SchemaVersionTable != "webitel_ai_hub_schema_version" {
		t.Fatalf("SchemaVersionTable = %q", SchemaVersionTable)
	}
}
