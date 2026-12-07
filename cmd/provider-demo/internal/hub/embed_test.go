package hub_test

import (
	"context"
	"errors"
	"go.opentelemetry.io/otel/codes"
	"testing"

	"github.com/google/uuid"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

type scriptedEmbed struct {
	resp  aiprovider.EmbedResponse
	usage aiprovider.EmbedUsage
	err   error
}

func (s scriptedEmbed) Embed(context.Context, aiprovider.EmbedRequest) (aiprovider.EmbedResponse, aiprovider.EmbedUsage, error) {
	return s.resp, s.usage, s.err
}

func TestEmbed_returnsVectorsAndRecordsUsageOnce(t *testing.T) {
	want := aiprovider.EmbedResponse{Vectors: []aiprovider.Embedding{{Index: 0, Vector: []float32{1, 2}}}}
	h, l, rec := tracedHub(t, vendor{embed: scriptedEmbed{resp: want, usage: aiprovider.EmbedUsage{Tokens: 6, Chunks: 2}}})

	res, err := h.Embed(context.Background(), "embed", aiprovider.EmbedRequest{Inputs: []string{"a"}})
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}

	if len(res.Response.Vectors) != 1 || res.Response.Vectors[0].Vector[1] != 2 {
		t.Fatalf("vectors = %+v", res.Response.Vectors)
	}

	recs := l.all()
	if len(recs) != 1 {
		t.Fatalf("records = %d, want 1", len(recs))
	}

	r := recs[0]
	if r.ID == uuid.Nil {
		t.Fatal("record has no ID")
	}

	if r.Profile != "embed" || r.Provider != "vendor" || r.Model != "embed-1" ||
		r.Kind != hub.KindEmbed || r.Outcome != hub.OutcomeOK {
		t.Fatalf("record = %+v", r)
	}

	if r.Embed == nil || r.Embed.Tokens != 6 || r.Embed.Chunks != 2 {
		t.Fatalf("record usage = %+v", r.Embed)
	}

	if got := stepSpans(rec); len(got) != 4 || got[0] != "hub.profile" || got[1] != "hub.resolve" ||
		got[2] != "hub.call" || got[3] != "hub.usage" {
		t.Fatalf("steps = %v", got)
	}

	if got := attrsOf(spanNamed(t, rec, "hub.usage"))["ai.step.detail"]; got != r.ID.String() {
		t.Fatalf("usage step must name the record %s, got %q", r.ID, got)
	}
}

func TestEmbed_providerErrorIsReturnedAndRecordedOnce(t *testing.T) {
	boom := errors.New("vendor down")
	h, l, rec := tracedHub(t, vendor{embed: scriptedEmbed{err: boom}})

	_, err := h.Embed(context.Background(), "embed", aiprovider.EmbedRequest{Inputs: []string{"a"}})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the vendor error", err)
	}

	recs := l.all()
	if len(recs) != 1 || recs[0].Outcome != hub.OutcomeError || recs[0].Err == "" {
		t.Fatalf("records = %+v", recs)
	}

	if last := stepSpanAt(t, rec, -1); last.Name() != "hub.call" || last.Status().Code != codes.Error {
		t.Fatalf("steps must end at the failed call: %v", stepSpans(rec))
	}
}

func TestEmbed_unknownProfileIsNotRecorded(t *testing.T) {
	h, l, rec := tracedHub(t, vendor{embed: scriptedEmbed{}})

	_, err := h.Embed(context.Background(), "nope", aiprovider.EmbedRequest{})
	if err == nil {
		t.Fatal("want an error for an unknown profile")
	}

	if len(l.all()) != 0 {
		t.Fatalf("no provider was chosen, nothing to bill: %+v", l.all())
	}

	if got := stepSpans(rec); len(got) != 1 || got[0] != "hub.profile" || stepSpanAt(t, rec, 0).Status().Code != codes.Error {
		t.Fatalf("steps = %v, want the failed profile lookup only", got)
	}
}

func TestEmbed_profileWithoutEmbedIsUnsupportedAndRecorded(t *testing.T) {
	h, l, rec := tracedHub(t, vendor{embed: scriptedEmbed{}})

	_, err := h.Embed(context.Background(), "chatonly", aiprovider.EmbedRequest{})
	if !errors.Is(err, registry.ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}

	recs := l.all()
	if len(recs) != 1 || recs[0].Outcome != hub.OutcomeError || recs[0].Provider != "chatonly" {
		t.Fatalf("records = %+v", recs)
	}

	if last := stepSpanAt(t, rec, -1); last.Name() != "hub.resolve" || last.Status().Code != codes.Error {
		t.Fatalf("steps must end at the failed resolve: %v", stepSpans(rec))
	}
}
