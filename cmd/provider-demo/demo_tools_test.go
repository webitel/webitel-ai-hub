package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestWeatherPhrase(t *testing.T) {
	t.Parallel()

	tests := []struct {
		code int
		want string
	}{
		{code: 0, want: "clear"},
		{code: 2, want: "partly cloudy"},
		{code: 61, want: "rain"},
		{code: 95, want: "thunderstorm"},
		{code: 123, want: "unknown"},
	}

	for _, tt := range tests {
		if got := weatherPhrase(tt.code); got != tt.want {
			t.Errorf("weatherPhrase(%d) = %q, want %q", tt.code, got, tt.want)
		}
	}
}

func TestLookupWeather_rejectsEmptyCity(t *testing.T) {
	t.Parallel()

	_, err := lookupWeather(t.Context(), toolEnv{}, "  ")
	if err == nil {
		t.Fatal("lookupWeather(empty) err = nil, want error")
	}
}

func TestGeocodeCityLang_cyrillicNeedsMatchingLanguage(t *testing.T) {
	t.Parallel()

	// Regression: Live Ukrainian prompts pass "Київ"/"Львів". language=en alone
	// returns zero hits and the model reports "cannot find weather".
	_, err := geocodeCityLang(t.Context(), toolEnv{}, "Львів", "en")
	if !errors.Is(err, errGeocodeNotFound) {
		t.Fatalf("language=en Cyrillic err = %v, want errGeocodeNotFound", err)
	}

	place, err := geocodeCity(t.Context(), toolEnv{}, "Львів")
	if err != nil {
		t.Fatalf("geocodeCity(Львів): %v", err)
	}

	if place.Latitude == 0 || place.Longitude == 0 {
		t.Fatalf("geocodeCity(Львів) = %+v", place)
	}
}

func TestExecuteEndCall_unary(t *testing.T) {
	t.Parallel()

	out, err := executeEndCall(context.Background(), demoCall{})
	if err != nil || string(out) != `{"ok":true}` {
		t.Fatalf("end_call(nil live) = %s, %v", out, err)
	}
}

func TestExecuteEndCall_marksHangup(t *testing.T) {
	t.Parallel()

	host := &liveToolHost{silent: make(map[string]struct{})}
	hooks := &liveToolHooks{
		EndAfterTurn: func() error {
			return host.EndAfterTurn("c1")
		},
		TakeSilent: host.takeSilent,
	}

	res := executeDemoTool(context.Background(), aiprovider.ToolCall{
		ID:   "c1",
		Name: "end_call",
		Args: json.RawMessage(`{}`),
	}, hooks)

	if string(res.Output) != `{"ok":true}` {
		t.Fatalf("output = %s", res.Output)
	}

	if res.Scheduling != scheduleSilent {
		t.Fatalf("scheduling = %q, want %q", res.Scheduling, scheduleSilent)
	}

	host.mu.Lock()
	hangup := host.hangup
	host.mu.Unlock()

	if !hangup {
		t.Fatal("end_call did not mark hangup")
	}
}

func TestResolveInstructions(t *testing.T) {
	t.Parallel()

	if got := resolveInstructions("custom", true); got != "custom" {
		t.Fatalf("custom = %q", got)
	}

	if got := resolveInstructions("", true); got != weatherInstructions {
		t.Fatalf("tools default = %q", got)
	}

	if got := resolveInstructions("", false); got != "be brief" {
		t.Fatalf("no-tools default = %q", got)
	}
}

func TestDemoToolSchemas(t *testing.T) {
	t.Parallel()

	schemas := demoToolSchemas()
	if len(schemas) != 2 {
		t.Fatalf("len = %d, want 2", len(schemas))
	}

	names := demoToolNames()
	if names[0] != "get_weather" || names[1] != "end_call" {
		t.Fatalf("names = %v", names)
	}
}
