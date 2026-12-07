package aiprovider_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"google.golang.org/grpc/codes"

	kiterrors "github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestProviderErrorKeepsClassification(t *testing.T) {
	t.Parallel()

	cause := errors.New("429 from vendor")

	err := fmt.Errorf("openai: %w", &aiprovider.ProviderError{
		Err:        aiprovider.Failed(cause),
		Status:     429,
		RetryAfter: 3 * time.Second,
		RequestID:  "req_1",
	})

	if !errors.Is(err, aiprovider.ErrFailed) || !errors.Is(err, cause) {
		t.Fatalf("errors.Is lost the sentinel or the cause: %v", err)
	}

	// The gRPC error interceptor reads id and code from the go-kit chain.
	if got := kiterrors.ID(err); got != "ai_hub.provider.failed" {
		t.Errorf("ID = %q", got)
	}

	if got := kiterrors.Code(err); got != codes.Unavailable {
		t.Errorf("Code = %s", got)
	}

	if d, ok := aiprovider.RetryAfter(err); !ok || d != 3*time.Second {
		t.Errorf("RetryAfter = %v, %v", d, ok)
	}

	if got := aiprovider.RequestID(err); got != "req_1" {
		t.Errorf("RequestID = %q", got)
	}

	if !aiprovider.Retryable(err) {
		t.Error("a wrapped ErrFailed must stay retryable")
	}
}

func TestPlainSentinelHasNoDetail(t *testing.T) {
	t.Parallel()

	if d, ok := aiprovider.RetryAfter(aiprovider.ErrQuotaExceeded); ok || d != 0 {
		t.Errorf("RetryAfter = %v, %v", d, ok)
	}

	if got := aiprovider.RequestID(aiprovider.ErrQuotaExceeded); got != "" {
		t.Errorf("RequestID = %q", got)
	}

	// A zero hint is not a hint.
	zero := &aiprovider.ProviderError{Err: aiprovider.ErrQuotaExceeded}
	if _, ok := aiprovider.RetryAfter(zero); ok {
		t.Error("zero RetryAfter reported as a hint")
	}

	if got := (&aiprovider.ProviderError{}).Error(); got == "" {
		t.Error("empty ProviderError has no message")
	}
}

func TestContextLength(t *testing.T) {
	t.Parallel()

	cause := errors.New("maximum context length is 8192 tokens")
	err := fmt.Errorf("openai: %w", aiprovider.ContextLength(cause))

	if !errors.Is(err, aiprovider.ErrContextLength) || !errors.Is(err, cause) {
		t.Fatalf("errors.Is lost the sentinel or the cause: %v", err)
	}

	if got := kiterrors.ID(err); got != "ai_hub.provider.context_length" {
		t.Errorf("ID = %q", got)
	}

	if got := kiterrors.Code(err); got != codes.InvalidArgument {
		t.Errorf("Code = %s", got)
	}

	if aiprovider.Retryable(err) {
		t.Error("the same request would overflow again")
	}

	if !aiprovider.Fallbackable(err) {
		t.Error("a profile with a larger window may succeed")
	}
}
