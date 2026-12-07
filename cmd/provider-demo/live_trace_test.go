package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/static"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

// liveClient hands out one prepared live session.
type liveClient struct{ session *fakeLiveSession }

func (c liveClient) Open(context.Context, aiprovider.RealtimeConfig) (aiprovider.RealtimeSession, error) {
	return c.session, nil
}

type liveAdapter struct{ client liveClient }

func (a liveAdapter) Register(r *registry.Registrar) {
	registry.Register[aiprovider.RealtimeClient](r,
		aiprovider.Descriptor{Provider: "gemini", Tier: aiprovider.TierConsumer},
		func(aiprovider.Endpoint, aiprovider.Credential) (aiprovider.RealtimeClient, error) {
			return a.client, nil
		})
}

func TestAttachLive_aToolOfAVoiceSessionLandsUnderTheSessionAndItsHTTPUnderTheTool(t *testing.T) {
	t.Parallel()

	tp, rec := recorder()
	env := weatherAPI(t)
	env.HTTP = tracedClient(tp, nil)

	fake := newFakeLiveSession()

	reg, err := registry.New(liveAdapter{liveClient{fake}})
	if err != nil {
		t.Fatal(err)
	}

	d := newDemoHubOver(reg, []string{"gemini"}, tp)
	d.tools = newToolHost(tp, env)

	ctx := context.Background()

	voice, err := d.openGeminiLive(static.WithOverride(ctx, static.Override{Key: "k"}), callConfig{Key: "k"}, "", "", "TEXT", 16000, 24000, true)
	if err != nil {
		t.Fatal(err)
	}

	host := d.attachLive(ctx, voice, nil)

	fake.events <- aiprovider.Event{
		Type:     aiprovider.EventToolCall,
		ToolCall: &aiprovider.ToolCall{ID: "c1", Name: "get_weather", Args: json.RawMessage(`{"city":"Lviv"}`)},
	}

	deadline := time.After(2 * time.Second)

	for {
		fake.mu.Lock()
		n := len(fake.results)
		fake.mu.Unlock()

		if n > 0 {
			break
		}

		select {
		case <-deadline:
			t.Fatal("timed out waiting for the tool result")
		case <-time.After(10 * time.Millisecond):
		}
	}

	_ = host.Close()
	_ = voice.Close()

	tool := spanByName(t, rec, "execute_tool get_weather")
	sess := sessionSpan(t, rec)

	if tool.Parent().SpanID() != sess.SpanContext().SpanID() {
		t.Fatal("the tool span is not under the voice session's span")
	}

	if got := attrsOf2(tool)["gen_ai.conversation.id"]; got != voice.ID().String() {
		t.Fatalf("conversation id = %q, want the session's %q", got, voice.ID())
	}

	var calls int

	for _, s := range rec.Ended() {
		if s.Parent().SpanID() == tool.SpanContext().SpanID() {
			calls++
		}
	}

	if calls < 2 {
		t.Fatalf("http spans under the tool = %d, want geocode and forecast", calls)
	}
}
