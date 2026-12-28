package gemini

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// dialer returns the Live dialer of a tier for a server without TLS.
func dialer(t *testing.T, tier aiprovider.Tier, server *liveServer, pingEvery time.Duration) liveDialer {
	t.Helper()

	ep, cred := aiprovider.Endpoint{ModelName: "gemini-x"}, apiKey()
	if tier == aiprovider.TierEnterprise {
		ep, cred = vertexEndpoint(), bearer()
	}

	cfg, err := newFactory(http.DefaultClient).config(tier, ep, cred)
	if err != nil {
		t.Fatal(err)
	}

	cfg.HTTPClient = http.DefaultClient // the bearer transport insists on TLS
	cfg.HTTPOptions.BaseURL = server.URL

	return liveDialer{cfg: cfg, pingEvery: pingEvery}
}

// liveTestConfig is a setup with everything a profile and a call can set.
func liveTestConfig(t *testing.T) *genai.LiveConnectConfig {
	t.Helper()

	cfg, err := (&client{ep: aiprovider.Endpoint{
		Params: json.RawMessage(`{"temperature":0.5,"max_output_tokens":100,"voice":"Kore","language":"uk-UA"}`),
		ProviderOptions: json.RawMessage(`{"gemini":{"topP":0.9,"topK":40,"seed":7,
			"thinkingConfig":{"thinkingBudget":0},
			"realtimeInputConfig":{"automaticActivityDetection":{"silenceDurationMs":300}},
			"contextWindowCompression":{"triggerTokens":"1000","slidingWindow":{"targetTokens":"500"}}}}`),
	}}).liveConfig()
	if err != nil {
		t.Fatal(err)
	}

	err = addDialog("gemini-x", cfg, aiprovider.RealtimeConfig{
		Instructions: "be kind",
		Tools: []aiprovider.Tool{
			{Name: "lookup", Description: "d", Parameters: []byte(`{"type":"object","properties":{"q":{"type":"string"}}}`)},
			{Name: "report", Background: true},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	return cfg
}

// TestLiveMatchesTheSDK sends the same session through the Live client of the
// SDK and through ours and compares what reaches the server, so an update of
// google.golang.org/genai that changes the protocol fails here.
func TestLiveMatchesTheSDK(t *testing.T) {
	t.Parallel()

	audio := genai.LiveRealtimeInput{Audio: &genai.Blob{Data: []byte{0xfb, 0xff}, MIMEType: "audio/pcm;rate=16000"}}
	text := genai.LiveRealtimeInput{Text: "hi"}
	result := genai.LiveToolResponseInput{FunctionResponses: []*genai.FunctionResponse{
		{ID: "c1", Name: "lookup", Response: map[string]any{"ok": true}, Scheduling: "INTERRUPT"},
	}}

	for _, model := range []string{"gemini-x", "tunedModels/a", "publishers/google/models/b", "acme/c", "projects/p/locations/l/d"} {
		for _, tier := range []aiprovider.Tier{aiprovider.TierConsumer, aiprovider.TierEnterprise} {
			ours, sdks := recordingServer(t), recordingServer(t)

			conn, err := dialer(t, tier, ours.liveServer, time.Minute).Connect(t.Context(), model, liveTestConfig(t))
			if err != nil {
				t.Fatal(err)
			}

			for _, err := range []error{
				conn.SendRealtimeInput(t.Context(), audio), conn.SendRealtimeInput(t.Context(), text),
				conn.SendToolResponse(t.Context(), result), conn.Close(),
			} {
				if err != nil {
					t.Fatal(err)
				}
			}

			cfg := dialer(t, tier, sdks.liveServer, 0).cfg
			cfg.HTTPOptions.BaseURL = strings.Replace(sdks.URL, "http", "ws", 1)

			client, err := genai.NewClient(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}

			session, err := client.Live.Connect(t.Context(), model, liveTestConfig(t))
			if err != nil {
				t.Fatal(err)
			}

			for _, err := range []error{
				session.SendRealtimeInput(audio), session.SendRealtimeInput(text), session.SendToolResponse(result),
			} {
				if err != nil {
					t.Fatal(err)
				}
			}

			<-sdks.finished
			<-ours.finished

			_ = session.Close()

			ourPath, _, ourMessages := ours.seen()
			sdkPath, _, sdkMessages := sdks.seen()

			if ourPath != sdkPath {
				t.Errorf("%s %s: path = %s, the SDK has %s", tier, model, ourPath, sdkPath)
			}

			for i := range sdkMessages {
				if !reflect.DeepEqual(ourMessages[i], sdkMessages[i]) {
					t.Errorf("%s %s: message %d\nours: %v\nSDK:  %v", tier, model, i, ourMessages[i], sdkMessages[i])
				}
			}
		}
	}
}

type recording struct {
	*liveServer

	finished chan struct{} // the setup and three messages have arrived
}

func recordingServer(t *testing.T) recording {
	t.Helper()

	r := recording{finished: make(chan struct{})}
	r.liveServer = newLiveServer(t, false, func(ctx context.Context, ws *websocket.Conn) {
		for range 3 {
			_ = r.read(ctx, ws)
		}

		close(r.finished)
		r.readAll(ctx, ws)
	})

	return r
}
