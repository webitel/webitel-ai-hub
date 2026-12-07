package main

// demoCase is one local smoke case shown in the UI and CLI.
type demoCase struct {
	ID           string `json:"id"`
	Provider     string `json:"provider"`
	Kind         string `json:"kind"`
	Title        string `json:"title"`
	Description  string `json:"description"`
	DefaultModel string `json:"default_model"`
	Transport    string `json:"transport"` // http | ws
}

// demoCases are the cases of every provider, in the table's order.
func demoCases() []demoCase {
	var out []demoCase

	for _, p := range demoProviderTable() {
		out = append(out, p.cases()...)
	}

	return out
}
