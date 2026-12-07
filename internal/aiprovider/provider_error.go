package aiprovider

import (
	"errors"
	"time"

	kiterrors "github.com/webitel/webitel-go-kit/pkg/errors"
)

// ErrContextLength reports that the request does not fit the model context window.
var ErrContextLength = kiterrors.InvalidArgument("provider context length exceeded",
	kiterrors.WithID("ai_hub.provider.context_length"),
)

// ContextLength reports that the request does not fit the context window.
// MapStatus does not detect this: the provider has to read the body.
func ContextLength(cause error) error {
	return withCause(ErrContextLength, cause)
}

// ProviderError adds vendor-side detail next to the sentinel that classifies
// the failure. It unwraps to Err, so errors.Is on a sentinel and the code and
// id the gRPC error interceptor reads from the go-kit chain keep working.
type ProviderError struct {
	// Err is one of the sentinels of error.go, optionally wrapped with its cause.
	Err error
	// Status is the vendor HTTP status, zero when unknown.
	Status int
	// RetryAfter is the vendor retry hint, zero when absent.
	RetryAfter time.Duration
	// RequestID is the vendor request id to quote in a support ticket.
	RequestID string
}

func (e *ProviderError) Error() string {
	if e.Err == nil {
		return "provider error"
	}

	return e.Err.Error()
}

func (e *ProviderError) Unwrap() error { return e.Err }

// RetryAfter returns the vendor retry hint carried by err.
func RetryAfter(err error) (time.Duration, bool) {
	var pe *ProviderError
	if errors.As(err, &pe) && pe.RetryAfter > 0 {
		return pe.RetryAfter, true
	}

	return 0, false
}

// RequestID returns the vendor request id carried by err, or an empty string.
func RequestID(err error) string {
	var pe *ProviderError
	if errors.As(err, &pe) {
		return pe.RequestID
	}

	return ""
}
