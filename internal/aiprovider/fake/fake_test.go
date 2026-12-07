package fake_test

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/fake"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

func resolve(t *testing.T, a *fake.LLM) aiprovider.LLMClient {
	t.Helper()

	r, err := registry.New(a)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	llm, err := registry.Resolve[aiprovider.LLMClient](r, a.Descriptor(), aiprovider.Endpoint{}, aiprovider.Credential{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	return llm
}

func TestGenerateDefaults(t *testing.T) {
	t.Parallel()

	llm := resolve(t, &fake.LLM{})

	resp, usage, err := llm.Generate(context.Background(), aiprovider.LLMRequest{})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}

	if got := resp.Message.Text(); got != "ok" {
		t.Fatalf("text = %q", got)
	}

	if resp.Message.Role != aiprovider.RoleAssistant || resp.FinishReason != aiprovider.FinishStop {
		t.Fatalf("response = %+v", resp)
	}

	if usage.UnitsIn() != 1 {
		t.Fatalf("UnitsIn = %d", usage.UnitsIn())
	}
}

func TestStreamEndsWithCompletedThenEOF(t *testing.T) {
	t.Parallel()

	llm := resolve(t, &fake.LLM{Text: "hi"})

	st, err := llm.Stream(context.Background(), aiprovider.LLMRequest{})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}

	defer func() { _ = st.Close() }()

	first, err := st.Recv(context.Background())
	if err != nil || first.Type != aiprovider.LLMEventTextDelta || first.Text != "hi" {
		t.Fatalf("first = %+v, err = %v", first, err)
	}

	last, err := st.Recv(context.Background())
	if err != nil || last.Type != aiprovider.LLMEventCompleted || last.Response == nil || last.Usage == nil {
		t.Fatalf("last = %+v, err = %v", last, err)
	}

	if _, err := st.Recv(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("err = %v, want io.EOF", err)
	}
}

func TestStreamHonorsCancelledContext(t *testing.T) {
	t.Parallel()

	llm := resolve(t, &fake.LLM{})

	st, err := llm.Stream(context.Background(), aiprovider.LLMRequest{})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := st.Recv(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}
