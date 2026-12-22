package aiprovider_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// partEmbedder answers one vector per input, holding the input length, and
// fails the call number failAt or the call that starts with the input failOn.
type partEmbedder struct {
	mu     sync.Mutex
	calls  int
	parts  [][]string
	failAt int
	failOn string
	short  bool
	// meet, when set, holds every call until that many have started.
	meet *sync.WaitGroup
}

func (p *partEmbedder) Embed(_ context.Context, req aiprovider.EmbedRequest) (aiprovider.EmbedResponse, aiprovider.EmbedUsage, error) {
	p.mu.Lock()
	p.calls++
	call := p.calls
	p.parts = append(p.parts, req.Inputs)
	p.mu.Unlock()

	if p.meet != nil {
		p.meet.Done()
		p.meet.Wait()
	}

	if call == p.failAt || req.Inputs[0] == p.failOn {
		return aiprovider.EmbedResponse{}, aiprovider.EmbedUsage{}, aiprovider.ErrQuotaExceeded
	}

	var out aiprovider.EmbedResponse
	for i, in := range req.Inputs {
		out.Vectors = append(out.Vectors, aiprovider.Embedding{Index: i, Vector: []float32{float32(len(in))}})
	}

	if p.short {
		out.Vectors = out.Vectors[1:]
	}

	return out, aiprovider.EmbedUsage{Tokens: 10, Chunks: int64(len(out.Vectors))}, nil
}

var (
	fiveInputs = []string{"a", "bb", "ccc", "dddd", "eeeee"}
	two        = aiprovider.BatchLimits{Inputs: 2}
)

func TestBatched_SplitsKeepsOrderAndSumsUsage(t *testing.T) {
	t.Parallel()

	next := &partEmbedder{}

	got, usage, err := aiprovider.Batched(next, two).Embed(t.Context(), aiprovider.EmbedRequest{Inputs: fiveInputs})
	if err != nil {
		t.Fatal(err)
	}

	if next.calls != 3 || len(got.Vectors) != 5 {
		t.Fatalf("calls = %d, vectors = %d, want 3 and 5", next.calls, len(got.Vectors))
	}

	for i, v := range got.Vectors {
		if v.Index != i || v.Vector[0] != float32(i+1) {
			t.Errorf("vector %d = %+v", i, v)
		}
	}

	if usage.Tokens != 30 || usage.Chunks != 5 {
		t.Errorf("usage = %+v, want 30 tokens, 5 chunks", usage)
	}
}

func TestBatched_LaterFailureKeepsResultsAndUsage(t *testing.T) {
	t.Parallel()

	got, usage, err := aiprovider.Batched(&partEmbedder{failAt: 3}, two).Embed(t.Context(), aiprovider.EmbedRequest{Inputs: fiveInputs})

	var partial *aiprovider.PartialEmbedError
	if !errors.As(err, &partial) || !errors.Is(err, aiprovider.ErrQuotaExceeded) {
		t.Fatalf("err = %v, want PartialEmbedError wrapping ErrQuotaExceeded", err)
	}

	if partial.Total != 5 || len(partial.Vectors) != 4 || len(got.Vectors) != 0 {
		t.Errorf("partial = %d of %d, response vectors = %d", len(partial.Vectors), partial.Total, len(got.Vectors))
	}

	if usage.Tokens != 20 || usage.Chunks != 4 {
		t.Errorf("usage = %+v, want 20 tokens, 4 chunks", usage)
	}
}

func TestBatched_FirstFailureIsAPlainError(t *testing.T) {
	t.Parallel()

	_, _, err := aiprovider.Batched(&partEmbedder{failAt: 1}, two).Embed(t.Context(), aiprovider.EmbedRequest{Inputs: fiveInputs})

	var partial *aiprovider.PartialEmbedError
	if errors.As(err, &partial) || !errors.Is(err, aiprovider.ErrQuotaExceeded) {
		t.Errorf("err = %v, want a plain ErrQuotaExceeded", err)
	}
}

func TestBatched_ShortAnswerIsAFailure(t *testing.T) {
	t.Parallel()

	_, usage, err := aiprovider.Batched(&partEmbedder{short: true}, two).Embed(t.Context(), aiprovider.EmbedRequest{Inputs: fiveInputs})
	if !errors.Is(err, aiprovider.ErrFailed) {
		t.Errorf("err = %v, want ErrFailed", err)
	}

	if usage.Tokens != 10 {
		t.Errorf("usage = %+v, want the tokens of the answered call", usage)
	}
}

func TestBatched_ShortSingleCallIsAFailure(t *testing.T) {
	t.Parallel()

	got, usage, err := aiprovider.Batched(&partEmbedder{short: true}, aiprovider.BatchLimits{}).
		Embed(t.Context(), aiprovider.EmbedRequest{Inputs: fiveInputs})
	if !errors.Is(err, aiprovider.ErrFailed) || len(got.Vectors) != 0 {
		t.Errorf("err = %v, vectors = %d, want ErrFailed and none", err, len(got.Vectors))
	}

	if usage.Tokens != 10 {
		t.Errorf("usage = %+v, want the tokens of the call", usage)
	}
}

func TestBatched_TokenLimitCountsBytes(t *testing.T) {
	t.Parallel()

	next := &partEmbedder{}

	_, _, err := aiprovider.Batched(next, aiprovider.BatchLimits{Tokens: 5}).Embed(t.Context(),
		aiprovider.EmbedRequest{Inputs: []string{"aa", "bbb", "c", "ddddddd", "e"}})
	if err != nil {
		t.Fatal(err)
	}

	want := [][]string{{"aa", "bbb"}, {"c"}, {"ddddddd"}, {"e"}}
	if !slices.EqualFunc(next.parts, want, slices.Equal) {
		t.Errorf("parts = %v, want %v", next.parts, want)
	}
}

func TestBatched_ParallelKeepsOrder(t *testing.T) {
	t.Parallel()

	// The three calls meet, so the test hangs if they are not concurrent.
	next := &partEmbedder{meet: &sync.WaitGroup{}}
	next.meet.Add(3)

	got, usage, err := aiprovider.Batched(next, aiprovider.BatchLimits{Inputs: 2, Parallel: 3}).
		Embed(t.Context(), aiprovider.EmbedRequest{Inputs: fiveInputs})
	if err != nil {
		t.Fatal(err)
	}

	for i, v := range got.Vectors {
		if v.Index != i || v.Vector[0] != float32(i+1) {
			t.Errorf("vector %d = %+v", i, v)
		}
	}

	if len(got.Vectors) != 5 || usage.Tokens != 30 {
		t.Errorf("vectors = %d, usage = %+v", len(got.Vectors), usage)
	}
}

func TestBatched_ParallelFailureKeepsFinishedParts(t *testing.T) {
	t.Parallel()

	next := &partEmbedder{failOn: "ccc", meet: &sync.WaitGroup{}}
	next.meet.Add(3)

	_, usage, err := aiprovider.Batched(next, aiprovider.BatchLimits{Inputs: 2, Parallel: 3}).
		Embed(t.Context(), aiprovider.EmbedRequest{Inputs: fiveInputs})

	var partial *aiprovider.PartialEmbedError
	if !errors.As(err, &partial) {
		t.Fatalf("err = %v, want PartialEmbedError", err)
	}

	indexes := make([]int, 0, len(partial.Vectors))
	for _, v := range partial.Vectors {
		indexes = append(indexes, v.Index)
	}

	if !slices.Equal(indexes, []int{0, 1, 4}) || usage.Tokens != 20 {
		t.Errorf("indexes = %v, usage = %+v", indexes, usage)
	}
}
