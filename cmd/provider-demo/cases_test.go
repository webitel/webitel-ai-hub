package main

import "testing"

func TestDemoCasesCoverProviders(t *testing.T) {
	t.Parallel()

	cases := demoCases()
	if len(cases) < 7 {
		t.Fatalf("want at least 7 cases, got %d", len(cases))
	}

	seen := make(map[string]bool)

	for _, c := range cases {
		if c.ID == "" || c.Provider == "" || c.Kind == "" || c.DefaultModel == "" {
			t.Fatalf("incomplete case: %+v", c)
		}

		seen[c.ID] = true
	}

	for _, id := range []string{
		"gemini.chat", "gemini.embed", "gemini.live",
		"cohere.chat", "cohere.embed", "cohere.rerank", "cohere.transcribe",
	} {
		if !seen[id] {
			t.Fatalf("missing case %s", id)
		}
	}
}

func TestIsLocalHost(t *testing.T) {
	t.Parallel()

	if !isLocalHost("127.0.0.1:8099") || !isLocalHost("localhost:8099") {
		t.Fatal("expected local")
	}

	if isLocalHost("0.0.0.0:8099") || isLocalHost("example.com:80") {
		t.Fatal("expected non-local")
	}
}
