package aiprovider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

type timeouter interface {
	Timeout() bool
}

// MapTransport maps a transport failure to a provider error. A nil error stays
// nil. A canceled call is returned as is: the caller left, so it is neither a
// vendor failure nor a reason to retry or fall back.
func MapTransport(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled):
		return err
	case isTimeout(err):
		return withCause(ErrTimeout, err)
	default:
		return withCause(ErrFailed, err)
	}
}

// MapStatus maps an HTTP status to a provider error. A 2xx or 101 returns nil.
// A safety or context overflow body is not decoded here: the adapter reads it
// first and returns ContentFiltered or ContextLength.
func MapStatus(status int) error {
	switch {
	case isOKStatus(status):
		return nil
	case status == http.StatusTooManyRequests:
		return ErrQuotaExceeded
	case isTimeoutStatus(status):
		return ErrTimeout
	case isAuthStatus(status):
		return ErrAuthFailed
	case status == http.StatusNotFound:
		return ErrModelNotFound
	case status == http.StatusConflict:
		// A conflict on the vendor side can clear, so the same call may pass.
		return ErrFailed
	case isClientStatus(status):
		return ErrInvalidRequest
	default:
		return ErrFailed
	}
}

// CheckEmbedCount returns ErrFailed when the vendor did not answer every input.
func CheckEmbedCount(vectors, inputs int) error {
	if vectors == inputs {
		return nil
	}

	return Failed(fmt.Errorf("got %d embeddings for %d inputs", vectors, inputs))
}

func isOKStatus(status int) bool {
	return status == http.StatusSwitchingProtocols || (status >= http.StatusOK && status < http.StatusMultipleChoices)
}

func isTimeoutStatus(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusGatewayTimeout
}

func isAuthStatus(status int) bool {
	return status == http.StatusUnauthorized || status == http.StatusForbidden
}

func isClientStatus(status int) bool {
	return status >= http.StatusBadRequest && status < http.StatusInternalServerError
}

func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}

	var te timeouter

	return errors.As(err, &te) && te.Timeout()
}
