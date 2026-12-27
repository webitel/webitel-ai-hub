package aiprovider_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"

	kiterrors "github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestSentinelIs(t *testing.T) {
	t.Parallel()

	cause := errors.New("blocked")

	tests := []struct {
		name string
		err  error
		want error
		id   string
		code codes.Code
	}{
		{
			name: "quota",
			err:  fmt.Errorf("gemini: %w", aiprovider.ErrQuotaExceeded),
			want: aiprovider.ErrQuotaExceeded,
			id:   "ai_hub.provider.quota_exceeded",
			code: codes.ResourceExhausted,
		},
		{
			name: "timeout",
			err:  aiprovider.ErrTimeout,
			want: aiprovider.ErrTimeout,
			id:   "ai_hub.provider.timeout",
			code: codes.DeadlineExceeded,
		},
		{
			name: "content filtered",
			err:  fmt.Errorf("gemini: %w", aiprovider.ContentFiltered(cause)),
			want: aiprovider.ErrContentFiltered,
			id:   "ai_hub.provider.content_filtered",
			code: codes.FailedPrecondition,
		},
		{
			name: "failed",
			err:  aiprovider.ErrFailed,
			want: aiprovider.ErrFailed,
			id:   "ai_hub.provider.failed",
			code: codes.Unavailable,
		},
		{
			name: "auth failed",
			err:  fmt.Errorf("gemini: %w", aiprovider.AuthFailed(cause)),
			want: aiprovider.ErrAuthFailed,
			id:   "ai_hub.provider.auth_failed",
			code: codes.FailedPrecondition,
		},
		{
			name: "invalid request",
			err:  aiprovider.InvalidRequest(cause),
			want: aiprovider.ErrInvalidRequest,
			id:   "ai_hub.provider.invalid_request",
			code: codes.InvalidArgument,
		},
		{
			name: "failed with cause",
			err:  aiprovider.Failed(cause),
			want: aiprovider.ErrFailed,
			id:   "ai_hub.provider.failed",
			code: codes.Unavailable,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if !errors.Is(tt.err, tt.want) {
				t.Fatalf("errors.Is(%v, %v) = false", tt.err, tt.want)
			}

			if kiterrors.ID(tt.err) != tt.id {
				t.Errorf("ID = %q, want %q", kiterrors.ID(tt.err), tt.id)
			}

			if kiterrors.Code(tt.err) != tt.code {
				t.Errorf("Code = %s, want %s", kiterrors.Code(tt.err), tt.code)
			}
		})
	}

	for _, wrap := range []error{
		aiprovider.ContentFiltered(cause),
		aiprovider.AuthFailed(cause),
		aiprovider.InvalidRequest(cause),
		aiprovider.Failed(cause),
	} {
		if !errors.Is(wrap, cause) {
			t.Fatalf("errors.Is(%v, cause) = false", wrap)
		}
	}
}

func TestErrorKeepsClassification(t *testing.T) {
	t.Parallel()

	cause := errors.New("429 from vendor")

	err := fmt.Errorf("openai: %w", &aiprovider.Error{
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
	zero := &aiprovider.Error{Err: aiprovider.ErrQuotaExceeded}
	if _, ok := aiprovider.RetryAfter(zero); ok {
		t.Error("zero RetryAfter reported as a hint")
	}

	if got := (&aiprovider.Error{}).Error(); got == "" {
		t.Error("empty Error has no message")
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

func TestPartialEmbedErrorHidesTheCause(t *testing.T) {
	t.Parallel()

	err := &aiprovider.PartialEmbedError{
		Vectors: []aiprovider.Embedding{{}},
		Total:   2,
		Err:     aiprovider.Failed(errors.New("POST https://internal/v1: vendor body")),
	}

	// The interceptor sends Error() to the client.
	if got, want := err.Error(), "embedded 1 of 2 inputs: provider request failed"; got != want {
		t.Errorf("Error = %q, want %q", got, want)
	}

	if got := kiterrors.ID(err); got != "ai_hub.provider.failed" {
		t.Errorf("ID = %q", got)
	}

	// The log still gets the cause.
	if !strings.Contains(kiterrors.Details(err), "vendor body") {
		t.Errorf("Details lost the cause: %s", kiterrors.Details(err))
	}
}
