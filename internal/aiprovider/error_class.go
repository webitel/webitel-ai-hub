package aiprovider

import "errors"

// Retryable reports a failure the same profile may recover from: quota (429),
// timeout, transport error or 5xx.
func Retryable(err error) bool {
	return errors.Is(err, ErrQuotaExceeded) ||
		errors.Is(err, ErrTimeout) ||
		errors.Is(err, ErrFailed)
}

// Fallbackable reports a failure another profile may avoid: a retryable one, a
// credential the vendor rejected, a model it does not have, or a request that
// overflowed this model's context window. A bad request or filtered content would fail the same way on
// the fallback, so they are not fallbackable.
func Fallbackable(err error) bool {
	return Retryable(err) ||
		errors.Is(err, ErrAuthFailed) ||
		errors.Is(err, ErrModelNotFound) ||
		errors.Is(err, ErrContextLength)
}
