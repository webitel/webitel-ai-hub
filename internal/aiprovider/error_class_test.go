package aiprovider_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestRetryableAndFallbackable(t *testing.T) {
	t.Parallel()

	cause := errors.New("vendor said no")

	tests := []struct {
		name         string
		err          error
		retryable    bool
		fallbackable bool
	}{
		{name: "nil", err: nil},
		{name: "quota", err: aiprovider.ErrQuotaExceeded, retryable: true, fallbackable: true},
		{name: "timeout", err: aiprovider.ErrTimeout, retryable: true, fallbackable: true},
		{name: "failed wrapped", err: fmt.Errorf("gemini: %w", aiprovider.Failed(cause)), retryable: true, fallbackable: true},
		{name: "auth failed", err: aiprovider.AuthFailed(cause), fallbackable: true},
		{name: "model not found", err: aiprovider.ModelNotFound(cause), fallbackable: true},
		{name: "context length", err: aiprovider.ContextLength(cause), fallbackable: true},
		{name: "invalid request", err: aiprovider.InvalidRequest(cause)},
		{name: "content filtered", err: aiprovider.ContentFiltered(cause)},
		{name: "unknown", err: cause},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := aiprovider.Retryable(tc.err); got != tc.retryable {
				t.Errorf("Retryable = %v, want %v", got, tc.retryable)
			}

			if got := aiprovider.Fallbackable(tc.err); got != tc.fallbackable {
				t.Errorf("Fallbackable = %v, want %v", got, tc.fallbackable)
			}
		})
	}
}
