package aiprovider_test

import (
	"errors"
	"fmt"
	"testing"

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
