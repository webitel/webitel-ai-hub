package hub_test

import (
	"context"
	"errors"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"sync"
	"testing"
	"time"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/fake"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

// vendor is a registry.Adapter offering whichever capabilities the test sets.
type vendor struct {
	embed      aiprovider.EmbedClient
	llm        aiprovider.LLMClient
	rerank     aiprovider.RerankClient
	transcribe aiprovider.TranscribeClient
	realtime   aiprovider.RealtimeClient
}

func offer[C any](r *registry.Registrar, c C, present bool) {
	if !present {
		return
	}

	registry.Register[C](r, aiprovider.Descriptor{Provider: "vendor", Tier: aiprovider.TierConsumer},
		func(aiprovider.Endpoint, aiprovider.Credential) (C, error) { return c, nil })
}

func (v vendor) Register(r *registry.Registrar) {
	offer(r, v.embed, v.embed != nil)
	offer(r, v.llm, v.llm != nil)
	offer(r, v.rerank, v.rerank != nil)
	offer(r, v.transcribe, v.transcribe != nil)
	offer(r, v.realtime, v.realtime != nil)
}

type profiles map[string]hub.Target

func (p profiles) Get(_ context.Context, name string) (hub.Target, error) {
	t, ok := p[name]
	if !ok {
		return hub.Target{}, errors.New("no such profile " + name)
	}

	return t, nil
}

type ledger struct {
	mu   sync.Mutex
	recs []hub.UsageRecord
}

func (l *ledger) Record(r hub.UsageRecord) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.recs = append(l.recs, r)
}

func (l *ledger) all() []hub.UsageRecord {
	l.mu.Lock()
	defer l.mu.Unlock()

	return append([]hub.UsageRecord(nil), l.recs...)
}

func target(provider, model string) hub.Target {
	return hub.Target{
		Descriptor: aiprovider.Descriptor{Provider: provider, Tier: aiprovider.TierConsumer},
		Endpoint:   aiprovider.Endpoint{EffectiveModel: model},
		Credential: aiprovider.Credential{Kind: aiprovider.CredentialAPIKey, Secret: "k"},
	}
}

func newHub(t *testing.T, v vendor, opts ...hub.Option) (*hub.Hub, *ledger) {
	t.Helper()

	reg, err := registry.New(v, &fake.LLM{Provider: "chatonly"})
	if err != nil {
		t.Fatalf("registry: %v", err)
	}

	l := &ledger{}
	h := hub.New(reg, profiles{
		"embed":      target("vendor", "embed-1"),
		"chat":       target("vendor", "chat-1"),
		"rerank":     target("vendor", "rerank-1"),
		"transcribe": target("vendor", "stt-1"),
		"voice":      target("vendor", "live-1"),
		"chatonly":   target("chatonly", "chat-1"),
	}, l, opts...)

	return h, l
}

// stepSpans names the step spans of the calls so far, in the order they ended:
// every ended span but the calls' own roots.
func stepSpans(rec *tracetest.SpanRecorder) []string {
	var names []string

	for _, s := range rec.Ended() {
		switch s.Name() {
		case "hub.profile", "hub.resolve", "hub.call", "hub.usage":
			names = append(names, s.Name())
		}
	}

	return names
}

// stepSpanAt is the i-th ended step span; a negative i counts from the last.
func stepSpanAt(t *testing.T, rec *tracetest.SpanRecorder, i int) sdktrace.ReadOnlySpan {
	t.Helper()

	var steps []sdktrace.ReadOnlySpan

	for _, s := range rec.Ended() {
		switch s.Name() {
		case "hub.profile", "hub.resolve", "hub.call", "hub.usage":
			steps = append(steps, s)
		}
	}

	if i < 0 {
		i += len(steps)
	}

	if i < 0 || i >= len(steps) {
		t.Fatalf("no step span %d among %d", i, len(steps))
	}

	return steps[i]
}

// eventually polls cond until it holds or a second has passed.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()

	deadline := time.Now().Add(time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}

		time.Sleep(5 * time.Millisecond)
	}
}
