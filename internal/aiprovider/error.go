package aiprovider

import (
	"errors"
	"fmt"
	"time"

	"google.golang.org/grpc/codes"

	kiterrors "github.com/webitel/webitel-go-kit/pkg/errors"
)

// Sentinel vendor failures. Handle them with errors.Is.
// The gRPC code and id are already set, so the service interceptor maps them.
var (
	ErrQuotaExceeded = kiterrors.New("provider quota exceeded",
		kiterrors.WithCode(codes.ResourceExhausted),
		kiterrors.WithID("ai_hub.provider.quota_exceeded"),
	)
	ErrTimeout = kiterrors.DeadlineExceeded("provider request timed out",
		kiterrors.WithID("ai_hub.provider.timeout"),
	)
	ErrContentFiltered = kiterrors.FailedPrecondition("provider filtered the content",
		kiterrors.WithID("ai_hub.provider.content_filtered"),
	)
	// ErrAuthFailed is a rejected provider credential. It is FailedPrecondition
	// (HTTP 400), not Unauthenticated (401): the caller's own session is valid,
	// the connection configuration is broken, and clients read 401 as "log in again".
	ErrAuthFailed = kiterrors.FailedPrecondition("provider authentication failed",
		kiterrors.WithID("ai_hub.provider.auth_failed"),
	)
	ErrInvalidRequest = kiterrors.InvalidArgument("provider request is invalid",
		kiterrors.WithID("ai_hub.provider.invalid_request"),
	)
	ErrFailed = kiterrors.Unavailable("provider request failed",
		kiterrors.WithID("ai_hub.provider.failed"),
	)
	// ErrModelNotFound reports that the vendor has no such model, deployment or
	// endpoint (HTTP 404).
	ErrModelNotFound = kiterrors.FailedPrecondition("provider model or endpoint not found",
		kiterrors.WithID("ai_hub.provider.model_not_found"),
	)
	// ErrContextLength reports that the request does not fit the model context window.
	ErrContextLength = kiterrors.InvalidArgument("provider context length exceeded",
		kiterrors.WithID("ai_hub.provider.context_length"),
	)
)

// ContentFiltered reports that the vendor blocked the content.
// MapStatus does not detect this: the provider has to read the body.
func ContentFiltered(cause error) error {
	return withCause(ErrContentFiltered, cause)
}

// AuthFailed reports a missing, invalid, or rejected credential (HTTP 401/403).
func AuthFailed(cause error) error {
	return withCause(ErrAuthFailed, cause)
}

// ModelNotFound reports that the vendor has no such model, deployment or
// endpoint. MapStatus returns it for HTTP 404.
func ModelNotFound(cause error) error {
	return withCause(ErrModelNotFound, cause)
}

// InvalidRequest reports a bad local request or a rejected one (HTTP 4xx) that
// is not a content block.
func InvalidRequest(cause error) error {
	return withCause(ErrInvalidRequest, cause)
}

// Failed reports a transport, 5xx, or unusable success-body failure.
func Failed(cause error) error {
	return withCause(ErrFailed, cause)
}

// ContextLength reports that the request does not fit the context window.
// MapStatus does not detect this: the provider has to read the body.
func ContextLength(cause error) error {
	return withCause(ErrContextLength, cause)
}

func withCause(sentinel, cause error) error {
	if cause == nil {
		return sentinel
	}

	return kiterrors.Wrap(sentinel, kiterrors.WithCause(cause))
}

// Error adds vendor-side detail next to the sentinel that classifies the
// failure. It unwraps to Err, so errors.Is on a sentinel and the code and id
// the gRPC error interceptor reads from the go-kit chain keep working.
type Error struct {
	// Err is one of the sentinels above, optionally wrapped with its cause.
	Err error
	// Status is the vendor HTTP status, zero when unknown.
	Status int
	// RetryAfter is the vendor retry hint, zero when absent.
	RetryAfter time.Duration
	// RequestID is the vendor request id to quote in a support ticket.
	RequestID string
}

func (e *Error) Error() string {
	if e.Err == nil {
		return "provider error"
	}

	return e.Err.Error()
}

// Unwrap keeps errors.Is and errors.As working on the sentinel.
func (e *Error) Unwrap() error { return e.Err }

// RetryAfter returns the vendor retry hint carried by err.
func RetryAfter(err error) (time.Duration, bool) {
	if pe, ok := errors.AsType[*Error](err); ok && pe.RetryAfter > 0 {
		return pe.RetryAfter, true
	}

	return 0, false
}

// RequestID returns the vendor request id carried by err, or an empty string.
func RequestID(err error) string {
	if pe, ok := errors.AsType[*Error](err); ok {
		return pe.RequestID
	}

	return ""
}

// PartialEmbedError means that a later call of a split Embed request failed.
// Vectors holds the results of the finished calls, so a caller can keep them and
// repeat only the rest: Embedding.Index is the position in the request, and the
// positions may have gaps. The EmbedUsage returned with
// the error counts what the vendor already reported.
type PartialEmbedError struct {
	Vectors []Embedding
	Total   int
	Err     error
}

// Error leaves out the cause of Err: the text reaches the client, and a cause
// can carry the vendor URL or response body.
func (e *PartialEmbedError) Error() string {
	return fmt.Sprintf("embedded %d of %d inputs: %s", len(e.Vectors), e.Total, e.Err.Error())
}

// Unwrap keeps errors.Is and errors.As working on the cause.
func (e *PartialEmbedError) Unwrap() error { return e.Err }
