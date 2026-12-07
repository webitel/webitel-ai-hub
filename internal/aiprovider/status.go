package aiprovider

import (
	"context"
	"errors"
	"net/http"
)

type timeouter interface {
	Timeout() bool
}

// MapStatus maps an HTTP status or a transport failure to a provider error.
// A 2xx or 101 returns nil. A non-nil transport error wins over status.
// A safety body is not decoded here: the provider returns ContentFiltered.
func MapStatus(status int, transportErr error) error {
	if transportErr != nil {
		return mapTransport(transportErr)
	}

	return mapHTTPStatus(status)
}

// MapCall maps a finished vendor POST: transport first, optional body inspect
// (content-block), then HTTP status. inspect may be nil.
func MapCall(status int, body []byte, transportErr error, inspect func(int, []byte) error) error {
	if transportErr != nil {
		return MapStatus(0, transportErr)
	}

	if inspect != nil {
		if err := inspect(status, body); err != nil {
			return err
		}
	}

	return MapStatus(status, nil)
}

// CheckEmbedCount returns Failed(detail) when the vector count does not match inputs.
func CheckEmbedCount(vectors, inputs int, detail error) error {
	if vectors == inputs {
		return nil
	}

	return Failed(detail)
}

func mapTransport(err error) error {
	if isTimeout(err) {
		return withCause(ErrTimeout, err)
	}

	return withCause(ErrFailed, err)
}

func mapHTTPStatus(status int) error {
	switch {
	case isOKStatus(status):
		return nil
	case status == http.StatusTooManyRequests:
		return ErrQuotaExceeded
	case isTimeoutStatus(status):
		return ErrTimeout
	case isAuthStatus(status):
		return ErrAuthFailed
	case isInvalidStatus(status):
		return ErrInvalidRequest
	default:
		return ErrFailed
	}
}

func isOKStatus(status int) bool {
	return status == http.StatusSwitchingProtocols || (status >= 200 && status < 300)
}

func isTimeoutStatus(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusGatewayTimeout
}

func isAuthStatus(status int) bool {
	return status == http.StatusUnauthorized || status == http.StatusForbidden
}

func isInvalidStatus(status int) bool {
	return status == http.StatusBadRequest || status == http.StatusUnprocessableEntity
}

func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}

	var te timeouter

	return errors.As(err, &te) && te.Timeout()
}
