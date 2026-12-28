package gemini

import (
	"context"
	"errors"
	"testing"
	"time"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestMapError_Classes(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		err  error
		want error
	}{
		{"rate limit", genai.APIError{Code: 429, Message: "quota"}, aiprovider.ErrQuotaExceeded},
		{"bad key", genai.APIError{Code: 403, Message: "denied"}, aiprovider.ErrAuthFailed},
		{"unauthenticated", genai.APIError{Code: 401}, aiprovider.ErrAuthFailed},
		{"unknown key", genai.APIError{
			Code: 400, Message: "API key not valid. Please pass a valid API key.",
			Details: []map[string]any{{"@type": "type.googleapis.com/google.rpc.ErrorInfo", "reason": "API_KEY_INVALID"}},
		}, aiprovider.ErrAuthFailed},
		{"invalid", genai.APIError{Code: 400, Message: "bad field"}, aiprovider.ErrInvalidRequest},
		{"no such model", genai.APIError{Code: 404}, aiprovider.ErrModelNotFound},
		{"server", genai.APIError{Code: 503}, aiprovider.ErrFailed},
		{"gateway timeout", genai.APIError{Code: 504}, aiprovider.ErrTimeout},
		{"safety block", genai.APIError{Code: 400, Message: "Request blocked: SAFETY"}, aiprovider.ErrContentFiltered},
		{"too long", genai.APIError{Code: 400, Message: "The input token count (2000000) exceeds the maximum number of tokens allowed (1048576)."}, aiprovider.ErrContextLength},
		{"deadline", context.DeadlineExceeded, aiprovider.ErrTimeout},
		{"network", errors.New("connection reset"), aiprovider.ErrFailed},
	}

	for _, tc := range cases {
		if err := mapError(tc.err); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
}

// Error reaches the client, so the vendor text stays in the cause.
func TestMapError_HidesTheVendorText(t *testing.T) {
	t.Parallel()

	if msg := mapError(genai.APIError{Code: 400, Message: "vendor detail"}).Error(); msg != aiprovider.ErrInvalidRequest.Error() {
		t.Errorf("error text = %q, want no vendor text", msg)
	}
}

func TestMapError_NilAndAlreadyMapped(t *testing.T) {
	t.Parallel()

	if mapError(nil) != nil {
		t.Error("nil must stay nil")
	}

	mapped := aiprovider.InvalidRequest(errors.New("x"))
	if !errors.Is(mapError(mapped), aiprovider.ErrInvalidRequest) {
		t.Error("an adapter error must keep its class")
	}
}

func TestMapError_CarriesStatusAndRetryAfter(t *testing.T) {
	t.Parallel()

	err := mapError(genai.APIError{Code: 429, Details: []map[string]any{
		{"@type": "type.googleapis.com/google.rpc.RetryInfo", "retryDelay": "7s"},
	}})

	d, ok := aiprovider.RetryAfter(err)
	if !ok || d != 7*time.Second {
		t.Errorf("retry after = %v, %v", d, ok)
	}

	var pe *aiprovider.Error
	if !errors.As(err, &pe) || pe.Status != 429 {
		t.Errorf("provider error = %+v", pe)
	}
}
