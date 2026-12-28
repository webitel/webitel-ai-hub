package gemini

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

func TestProviderOptionsRefuseUnlistedKeys(t *testing.T) {
	t.Parallel()

	surfaces := map[string]func(json.RawMessage) error{
		"generate": func(raw json.RawMessage) error {
			_, err := configFromOptions(raw)

			return err
		},
		"tts": func(raw json.RawMessage) error {
			var o ttsOptions

			return decodeOptions(raw, &o)
		},
		"live": func(raw json.RawMessage) error {
			_, err := (&client{ep: aiprovider.Endpoint{ProviderOptions: raw}}).liveConfig()

			return err
		},
	}

	for _, raw := range []string{
		`{"gemini":{"httpOptions":{"baseUrl":"http://evil.example"}}}`,
		`{"gemini":{"tools":[]}}`,
		`{"gemini":{"systemInstruction":{}}}`,
		`{"gemini":{"cachedContent":"c"}}`,
		`{"gemini":{"temprature":1}}`,
	} {
		for name, parse := range surfaces {
			if err := parse(json.RawMessage(raw)); !errors.Is(err, aiprovider.ErrInvalidRequest) {
				t.Errorf("%s %s: err = %v, want ErrInvalidRequest", name, raw, err)
			}
		}
	}
}

func TestEmbedTakesNoOptions(t *testing.T) {
	t.Parallel()

	err := decodeOptions(json.RawMessage(`{"gemini":{"autoTruncate":false}}`), &embedOptions{})
	if !errors.Is(err, aiprovider.ErrInvalidRequest) {
		t.Errorf("err = %v, want ErrInvalidRequest", err)
	}
}

func TestLiveConfig_AllowedOptionsReachTheSetup(t *testing.T) {
	t.Parallel()

	lcfg, err := (&client{ep: aiprovider.Endpoint{ProviderOptions: json.RawMessage(
		`{"gemini":{"temperature":0.5,"responseModalities":["TEXT"],"thinkingConfig":{"thinkingBudget":0}},"openai":{"x":1}}`,
	)}}).liveConfig()
	if err != nil {
		t.Fatal(err)
	}

	if lcfg.Temperature == nil || *lcfg.Temperature != 0.5 || len(lcfg.ResponseModalities) != 1 ||
		lcfg.ResponseModalities[0] != "TEXT" || lcfg.ThinkingConfig == nil {
		t.Errorf("lcfg = %+v", lcfg)
	}
}

func TestLiveConfig_ParamsWinOverOptions(t *testing.T) {
	t.Parallel()

	lcfg, err := (&client{ep: aiprovider.Endpoint{
		Params: json.RawMessage(`{"temperature":0.2,"max_output_tokens":50,"voice":"Kore","language":"uk-UA"}`),
		ProviderOptions: json.RawMessage(`{"gemini":{"temperature":0.9,"speechConfig":{"languageCode":"en-US",
			"voiceConfig":{"prebuiltVoiceConfig":{"voiceName":"Puck"}}}}}`),
	}}).liveConfig()
	if err != nil {
		t.Fatal(err)
	}

	if *lcfg.Temperature != 0.2 || lcfg.MaxOutputTokens != 50 || lcfg.SpeechConfig.LanguageCode != "uk-UA" ||
		lcfg.SpeechConfig.VoiceConfig.PrebuiltVoiceConfig.VoiceName != "Kore" {
		t.Errorf("lcfg = %+v", lcfg)
	}
}

func TestLiveConfig_SpeechDetection(t *testing.T) {
	t.Parallel()

	tests := map[string]struct{ params, options, want string }{
		"nothing set": {`{}`, `{}`, `null`},
		"params win and keep the other options": {
			`{"silence_duration_ms":700,"allow_interruption":false}`,
			`{"gemini":{"realtimeInputConfig":{"automaticActivityDetection":{"prefixPaddingMs":20,"silenceDurationMs":100}}}}`,
			`{"automaticActivityDetection":{"prefixPaddingMs":20,"silenceDurationMs":700},"activityHandling":"NO_INTERRUPTION"}`,
		},
		"interruption allowed": {
			`{"prefix_padding_ms":0,"allow_interruption":true}`, `{}`,
			`{"automaticActivityDetection":{"prefixPaddingMs":0},"activityHandling":"START_OF_ACTIVITY_INTERRUPTS"}`,
		},
	}
	for name, tt := range tests {
		lcfg, err := (&client{ep: aiprovider.Endpoint{
			Params: json.RawMessage(tt.params), ProviderOptions: json.RawMessage(tt.options),
		}}).liveConfig()
		if err != nil {
			t.Fatal(err)
		}

		if got, err := json.Marshal(lcfg.RealtimeInputConfig); err != nil || string(got) != tt.want {
			t.Errorf("%s: input config = %s (%v), want %s", name, got, err, tt.want)
		}
	}
}

func TestBearerTransportKeepsTheTokenOnItsHost(t *testing.T) {
	t.Parallel()

	sent := 0
	transport := bearerTransport{host: "aiplatform.googleapis.com", token: "t", base: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		sent++

		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Request: r}, nil
	})}

	for _, target := range []string{"http://aiplatform.googleapis.com/x", "https://evil.example/x"} {
		r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
		if err != nil {
			t.Fatal(err)
		}

		if resp, err := transport.RoundTrip(r); err == nil {
			_ = resp.Body.Close()

			t.Errorf("%s: want an error", target)
		}
	}

	if sent != 0 {
		t.Errorf("sent = %d, want 0", sent)
	}
}

func TestRealtime_BackgroundReasoningIsRefused(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		model, thinking string
		ok              bool
	}{
		{"gemini-live-1", ``, true},
		{"gemini-live-1", `{"includeThoughts":true}`, true},
		{"gemini-4-live", `{"thinkingLevel":"MINIMAL"}`, true},
		{"gemini-4-live", `{"thinkingLevel":"LOW"}`, false},
		{"models/gemini-live-1", `{"thinkingLevel":"HIGH"}`, false},
		{"gemini-4-live", `{"thinkingLevel":"minimal"}`, false}, // Gemini closes the session with 1007
		{"gemini-3.8-live-extended-thinking", ``, false},
		{"gemini-3.1-flash-live-preview", `{"thinkingLevel":"HIGH"}`, true},
		{"gemini-2.5-flash-native-audio-preview-12-2025", `{"thinkingBudget":100}`, true},
	} {
		ep := aiprovider.Endpoint{ModelName: tt.model, ProviderOptions: []byte("null")}
		if tt.thinking != "" {
			ep.ProviderOptions = []byte(`{"gemini":{"thinkingConfig":` + tt.thinking + `}}`)
		}

		_, err := Consumer(&http.Client{}).Realtime(ep, aiprovider.NewCredential(aiprovider.CredentialAPIKey, "k"))
		if tt.ok != (err == nil) || !tt.ok && !errors.Is(err, aiprovider.ErrInvalidRequest) {
			t.Errorf("%s with thinking %s: %v", tt.model, tt.thinking, err)
		}
	}
}

// A profile is checked by building its client, so the constructor refuses what the
// call would refuse.
func TestConstructorsRefuseUnusableSettings(t *testing.T) {
	t.Parallel()

	adapter := Consumer(&http.Client{})
	constructors := map[string]func(aiprovider.Endpoint) error{
		"llm":      builds(adapter.LLM),
		"embed":    builds(adapter.Embed),
		"tts":      builds(adapter.TTS),
		"realtime": builds(adapter.Realtime),
	}

	for name, build := range constructors {
		if err := build(aiprovider.Endpoint{ModelName: "m"}); err != nil {
			t.Errorf("%s without settings: %v", name, err)
		}

		err := build(aiprovider.Endpoint{ModelName: "m", ProviderOptions: []byte(`{"gemini":{"temprature":1}}`)})
		if !errors.Is(err, aiprovider.ErrInvalidRequest) {
			t.Errorf("%s with an unknown option: %v", name, err)
		}

		err = build(aiprovider.Endpoint{ModelName: "m", Params: []byte(`{"voice":1}`)})
		if name != "embed" && !errors.Is(err, aiprovider.ErrInvalidRequest) { // embeddings have no params
			t.Errorf("%s with a wrong param: %v", name, err)
		}
	}
}

// builds reports why a constructor refuses an endpoint.
func builds[C any](constructor registry.Constructor[C]) func(aiprovider.Endpoint) error {
	return func(ep aiprovider.Endpoint) error {
		_, err := constructor(ep, aiprovider.NewCredential(aiprovider.CredentialAPIKey, "k"))

		return err
	}
}
