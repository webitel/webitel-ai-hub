package aiprovider

import (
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

// InvalidRequest reports a bad local request or HTTP 400/422 that is not a content block.
func InvalidRequest(cause error) error {
	return withCause(ErrInvalidRequest, cause)
}

// Failed reports a transport, 5xx, or unusable success-body failure.
func Failed(cause error) error {
	return withCause(ErrFailed, cause)
}

func withCause(sentinel, cause error) error {
	if cause == nil {
		return sentinel
	}

	return kiterrors.Wrap(sentinel, kiterrors.WithCause(cause))
}
