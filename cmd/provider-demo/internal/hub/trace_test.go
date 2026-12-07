package hub_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

// tracedHub is newHub with a recorder behind the hub's tracer.
func tracedHub(t *testing.T, v vendor, opts ...hub.Option) (*hub.Hub, *ledger, *tracetest.SpanRecorder) {
	t.Helper()

	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	h, l := newHub(t, v, append(opts, hub.WithTracerProvider(tp))...)

	return h, l, rec
}

// hubOver is a traced hub over explicit profiles, for tests that need a
// particular target.
func hubOver(t *testing.T, v vendor, p profiles) (*hub.Hub, *ledger, *tracetest.SpanRecorder) {
	t.Helper()

	reg, err := registry.New(v)
	if err != nil {
		t.Fatal(err)
	}

	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	l := &ledger{}

	return hub.New(reg, p, l, hub.WithTracerProvider(tp)), l, rec
}

func spanNamed(t *testing.T, rec *tracetest.SpanRecorder, name string) sdktrace.ReadOnlySpan {
	t.Helper()

	var found sdktrace.ReadOnlySpan

	for _, s := range rec.Ended() {
		if s.Name() != name {
			continue
		}

		if found != nil {
			t.Fatalf("more than one span named %q", name)
		}

		found = s
	}

	if found == nil {
		t.Fatalf("no span named %q; have %v", name, spanNames(rec))
	}

	return found
}

func spanNames(rec *tracetest.SpanRecorder) []string {
	var names []string
	for _, s := range rec.Ended() {
		names = append(names, s.Name())
	}

	return names
}

func attrsOf(s sdktrace.ReadOnlySpan) map[string]string {
	m := map[string]string{}
	for _, kv := range s.Attributes() {
		m[string(kv.Key)] = kv.Value.Emit()
	}

	return m
}

func TestTrace_oneCallIsOneRootSpanWithTheStepsAsChildren(t *testing.T) {
	h, l, rec := tracedHub(t, vendor{llm: scriptedLLM{resp: answer("hi"), usage: tokens(7, 3)}})

	if _, err := h.Chat(context.Background(), "chat", aiprovider.LLMRequest{}); err != nil {
		t.Fatal(err)
	}

	root := spanNamed(t, rec, "hub.chat")

	for _, name := range []string{"hub.profile", "hub.resolve", "hub.call", "hub.usage"} {
		if got := spanNamed(t, rec, name).Parent().SpanID(); got != root.SpanContext().SpanID() {
			t.Errorf("%s must be a child of hub.chat", name)
		}
	}

	if got := len(rec.Ended()); got != 5 {
		t.Fatalf("spans = %v, want the root and its four steps", spanNames(rec))
	}

	if root.Parent().IsValid() {
		t.Error("the call span is a root: nothing started it")
	}

	if last := rec.Ended()[4]; last.Name() != "hub.chat" {
		t.Errorf("the root ends last, ended last: %q", last.Name())
	}

	want := map[string]string{
		"ai.profile":                 "chat",
		"gen_ai.provider.name":       "vendor",
		"gen_ai.request.model":       "chat-1",
		"ai.kind":                    "chat",
		"gen_ai.operation.name":      "chat",
		"gen_ai.usage.input_tokens":  "7",
		"gen_ai.usage.output_tokens": "3",
		"ai.outcome":                 "ok",
		"ai.usage_record.id":         l.all()[0].ID.String(),
	}

	got := attrsOf(root)
	for k, v := range want {
		if got[k] != v {
			t.Errorf("root attribute %s = %q, want %q", k, got[k], v)
		}
	}
}

// ctxLLM remembers the span the provider call ran under.
type ctxLLM struct {
	scriptedLLM
	seen *trace.SpanContext
}

func (c ctxLLM) Generate(ctx context.Context, r aiprovider.LLMRequest) (aiprovider.LLMResponse, aiprovider.TokenUsage, error) {
	*c.seen = trace.SpanFromContext(ctx).SpanContext()

	return c.scriptedLLM.Generate(ctx, r)
}

func TestTrace_theProviderCallRunsUnderTheCallSpan(t *testing.T) {
	var seen trace.SpanContext

	h, _, rec := tracedHub(t, vendor{llm: ctxLLM{scriptedLLM{resp: answer("hi")}, &seen}})

	if _, err := h.Chat(context.Background(), "chat", aiprovider.LLMRequest{}); err != nil {
		t.Fatal(err)
	}

	call := spanNamed(t, rec, "hub.call")
	if !seen.IsValid() || seen.SpanID() != call.SpanContext().SpanID() {
		t.Fatalf("the provider must run under hub.call, so its HTTP spans nest there; saw %v", seen)
	}
}

func TestTrace_aFailedCallSaysOnlyTheClassOfTheFailure(t *testing.T) {
	llm := scriptedLLM{err: aiprovider.Failed(errors.New("upstream said BODY-MARKER"))}
	h, l, rec := tracedHub(t, vendor{llm: llm})

	if _, err := h.Chat(context.Background(), "chat", aiprovider.LLMRequest{}); err == nil {
		t.Fatal("want the failure")
	}

	call := spanNamed(t, rec, "hub.call")
	if call.Status().Code != codes.Error || call.Status().Description != "failed" {
		t.Fatalf("hub.call status = %+v, want Error with the class", call.Status())
	}

	root := spanNamed(t, rec, "hub.chat")
	if root.Status().Code != codes.Error || attrsOf(root)["ai.outcome"] != "error" {
		t.Fatalf("root = %+v %v", root.Status(), attrsOf(root))
	}

	for _, s := range rec.Ended() {
		if s.Name() == "hub.usage" {
			t.Error("a failed call writes no usage step")
		}
	}

	if len(l.all()) != 1 {
		t.Fatal("the failed call still owes its record")
	}

	assertNoMarkers(t, rec, "BODY-MARKER")
}

func TestTrace_anUnknownProfileStopsAtTheProfileStepAndBillsNothing(t *testing.T) {
	h, l, rec := tracedHub(t, vendor{llm: scriptedLLM{resp: answer("hi")}})

	if _, err := h.Chat(context.Background(), "nope", aiprovider.LLMRequest{}); err == nil {
		t.Fatal("want the failure")
	}

	if got := spanNames(rec); len(got) != 2 {
		t.Fatalf("spans = %v, want hub.profile and the root", got)
	}

	if spanNamed(t, rec, "hub.profile").Status().Code != codes.Error || spanNamed(t, rec, "hub.chat").Status().Code != codes.Error {
		t.Fatal("both the step and the call must say it failed")
	}

	if len(l.all()) != 0 {
		t.Fatal("an unknown profile owes no record")
	}
}

func TestTrace_theConnectionIsNamedOnTheSpanAndTheRecord(t *testing.T) {
	id := uuid.New()
	tgt := target("vendor", "chat-1")
	tgt.ConnectionID = id

	h, l, rec := hubOver(t, vendor{llm: scriptedLLM{resp: answer("hi")}}, profiles{"chat": tgt})

	if _, err := h.Chat(context.Background(), "chat", aiprovider.LLMRequest{}); err != nil {
		t.Fatal(err)
	}

	if got := attrsOf(spanNamed(t, rec, "hub.chat"))["ai.connection.id"]; got != id.String() {
		t.Errorf("root ai.connection.id = %q, want %q", got, id)
	}

	if got := l.all()[0].ConnectionID; got != id {
		t.Errorf("record connection = %v, want %v", got, id)
	}
}

// assertNoMarkers fails when any key, value or status of any span carries one
// of the markers.
func assertNoMarkers(t *testing.T, rec *tracetest.SpanRecorder, markers ...string) {
	t.Helper()

	for _, s := range rec.Ended() {
		texts := []string{s.Name(), s.Status().Description}
		for _, kv := range s.Attributes() {
			texts = append(texts, string(kv.Key), kv.Value.Emit())
		}

		for _, text := range texts {
			for _, m := range markers {
				if strings.Contains(text, m) {
					t.Errorf("span %q leaks %q in %q", s.Name(), m, text)
				}
			}
		}
	}
}

func TestTrace_noSecretOrContentReachesASpan(t *testing.T) {
	tgt := target("vendor", "chat-1")
	tgt.Credential = aiprovider.Credential{Kind: aiprovider.CredentialAPIKey, Secret: "KEY-MARKER"}
	tgt.Endpoint.BaseURL = "https://HOST-MARKER.example/path?token=QUERY-MARKER"

	for name, llm := range map[string]scriptedLLM{
		"ok":     {resp: answer("ANSWER-MARKER"), usage: tokens(1, 1)},
		"failed": {err: aiprovider.Failed(errors.New("BODY-MARKER"))},
	} {
		h, _, rec := hubOver(t, vendor{llm: llm}, profiles{"chat": tgt})

		req := aiprovider.LLMRequest{
			Instructions: "INSTRUCTIONS-MARKER",
			Messages:     []aiprovider.Message{{Role: aiprovider.RoleUser, Parts: []aiprovider.Part{{Type: aiprovider.PartText, Text: "PROMPT-MARKER"}}}},
		}

		_, _ = h.Chat(context.Background(), "chat", req)

		t.Run(name, func(t *testing.T) {
			assertNoMarkers(t, rec, "KEY-MARKER", "QUERY-MARKER", "HOST-MARKER", "ANSWER-MARKER", "BODY-MARKER", "INSTRUCTIONS-MARKER", "PROMPT-MARKER")
		})
	}
}

func TestTrace_embedIsTheStandardEmbeddingsOperation(t *testing.T) {
	h, _, rec := tracedHub(t, vendor{embed: scriptedEmbed{usage: aiprovider.EmbedUsage{Tokens: 6, Chunks: 2}}})

	if _, err := h.Embed(context.Background(), "embed", aiprovider.EmbedRequest{Inputs: []string{"a"}}); err != nil {
		t.Fatal(err)
	}

	got := attrsOf(spanNamed(t, rec, "hub.embed"))
	if got["gen_ai.operation.name"] != "embeddings" || got["ai.kind"] != "embed" {
		t.Fatalf("attributes = %v", got)
	}
}
