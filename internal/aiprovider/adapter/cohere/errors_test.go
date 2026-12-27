package cohere

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func apiError(status int, body string, header http.Header) error {
	return &statusError{status: status, header: header, body: []byte(body)}
}

// logText is the error with its cause chain, as the log prints it.
func logText(err error) string { return fmt.Sprintf("%v", errors.Unwrap(err)) }

func TestMapError_ClassifiesVendorStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		err    error
		want   error
		status int
	}{
		{"rate limit", apiError(429, `{"message":"too many requests"}`, nil), aiprovider.ErrQuotaExceeded, 429},
		{"bad key", apiError(401, `{"message":"invalid api token"}`, nil), aiprovider.ErrAuthFailed, 401},
		{"forbidden", apiError(403, `{"message":"no access"}`, nil), aiprovider.ErrAuthFailed, 403},
		{"invalid", apiError(400, `{"message":"messages must not be empty"}`, nil), aiprovider.ErrInvalidRequest, 400},
		{"unprocessable", apiError(422, `{"message":"bad schema"}`, nil), aiprovider.ErrInvalidRequest, 422},
		{"context length", apiError(400, `{"message":"too many tokens: total number of tokens in the prompt exceeded the limit of 4096"}`, nil), aiprovider.ErrContextLength, 400},
		{"no such model", apiError(404, `{"message":"model not found"}`, nil), aiprovider.ErrModelNotFound, 404},
		{"too large", apiError(413, `{"message":"too large"}`, nil), aiprovider.ErrInvalidRequest, 413},
		{"deny-listed token", apiError(498, `{"message":"blocked output"}`, nil), aiprovider.ErrContentFiltered, 498},
		{"gateway timeout", apiError(504, `{"message":"timeout"}`, nil), aiprovider.ErrTimeout, 504},
		{"server", apiError(500, `{"message":"boom"}`, nil), aiprovider.ErrFailed, 500},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := mapError(tt.err)
			if !errors.Is(got, tt.want) {
				t.Fatalf("mapError = %v, want class %v", got, tt.want)
			}

			var pe *aiprovider.Error
			if !errors.As(got, &pe) || pe.Status != tt.status {
				t.Errorf("ProviderError = %+v, want status %d", pe, tt.status)
			}
		})
	}
}

func TestMapError_RetryAfter(t *testing.T) {
	t.Parallel()

	got := mapError(apiError(429, `{}`, http.Header{"Retry-After": {"7"}}))

	if d, ok := aiprovider.RetryAfter(got); !ok || d != 7*time.Second {
		t.Errorf("RetryAfter = %v, %v, want 7s", d, ok)
	}

	date := time.Now().Add(30 * time.Second).UTC().Format(http.TimeFormat)

	got = mapError(apiError(429, `{}`, http.Header{"Retry-After": {date}}))
	if d, ok := aiprovider.RetryAfter(got); !ok || d < 20*time.Second || d > 31*time.Second {
		t.Errorf("RetryAfter from a date = %v, %v, want about 30s", d, ok)
	}

	got = mapError(apiError(429, `{}`, http.Header{"Retry-After": {"soon"}}))
	if _, ok := aiprovider.RetryAfter(got); ok {
		t.Error("an unreadable Retry-After must not give a delay")
	}
}

func TestMapError_KeepsMessageButNotTheWholeBody(t *testing.T) {
	t.Parallel()

	got := mapError(apiError(400, `{"message":"messages must not be empty","id":"abc"}`, nil))

	// Error reaches the client, so the vendor text is only in the log form.
	if msg := got.Error(); msg != aiprovider.ErrInvalidRequest.Error() {
		t.Errorf("error text = %q, want no vendor text", msg)
	}

	if msg := logText(got); !strings.Contains(msg, "messages must not be empty") || strings.Contains(msg, `"id"`) {
		t.Errorf("log text = %q, want the vendor message only", msg)
	}
}

func TestMapError_NonAPIErrors(t *testing.T) {
	t.Parallel()

	if mapError(nil) != nil {
		t.Error("nil must stay nil")
	}

	if !errors.Is(mapError(context.DeadlineExceeded), aiprovider.ErrTimeout) {
		t.Error("a deadline must map to ErrTimeout")
	}

	if err := mapError(context.Canceled); !errors.Is(err, context.Canceled) || aiprovider.Retryable(err) {
		t.Errorf("a canceled call = %v, want it as is", err)
	}

	if !errors.Is(mapError(errors.New("connection reset")), aiprovider.ErrFailed) {
		t.Error("a transport failure must map to ErrFailed")
	}

	already := &aiprovider.Error{Err: aiprovider.ErrQuotaExceeded, Status: 429}
	if mapError(already) != error(already) {
		t.Error("an adapter error must pass through unchanged")
	}
}

func TestMapError_BodyWithoutMessage(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("x", 5000)

	if msg := logText(mapError(apiError(502, long, nil))); len(msg) > 400 {
		t.Errorf("error text is %d bytes, want the body cut short", len(msg))
	}

	if msg := logText(mapError(apiError(503, "  ", nil))); !strings.Contains(msg, "Service Unavailable") {
		t.Errorf("error text = %q, want the status text for an empty body", msg)
	}
}
