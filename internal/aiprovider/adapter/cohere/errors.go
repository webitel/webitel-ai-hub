package cohere

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// statusDenyListed is returned when a request or a response holds a deny-listed
// token.
const statusDenyListed = 498

// mapError classifies a failed call. It returns nil for nil and keeps the class
// of an error that is already an adapter error.
func mapError(err error) error {
	if err == nil {
		return nil
	}

	var pe *aiprovider.ProviderError
	if errors.As(err, &pe) {
		return err
	}

	var se *statusError
	if !errors.As(err, &se) {
		return aiprovider.MapStatus(0, err)
	}

	msg := vendorMessage(se)

	return &aiprovider.ProviderError{
		Err:        fmt.Errorf("cohere: %s: %w", msg, classify(se.status, msg)),
		Status:     se.status,
		RetryAfter: retryAfter(se.header),
	}
}

func classify(status int, msg string) error {
	switch {
	case status == statusDenyListed:
		return aiprovider.ContentFiltered(nil)
	case status == http.StatusRequestEntityTooLarge:
		return aiprovider.InvalidRequest(nil)
	case status == http.StatusBadRequest && strings.Contains(strings.ToLower(msg), "too many tokens"):
		return aiprovider.ContextLength(nil)
	default:
		return aiprovider.MapStatus(status, nil)
	}
}

// vendorMessage returns the "message" field of the error body. The body may
// carry more than the message, so a body without one is cut short.
func vendorMessage(se *statusError) string {
	body := strings.TrimSpace(string(se.body))
	if body == "" {
		return http.StatusText(se.status)
	}

	var parsed struct {
		Message string `json:"message"`
	}

	if json.Unmarshal([]byte(body), &parsed) == nil && parsed.Message != "" {
		return parsed.Message
	}

	const limit = 200
	if len(body) > limit {
		return body[:limit]
	}

	return body
}

// retryAfter reads the delay in seconds or an HTTP date; it returns 0 for a
// missing or unreadable value.
func retryAfter(h http.Header) time.Duration {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}

	if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}

	if at, err := http.ParseTime(v); err == nil {
		if d := time.Until(at); d > 0 {
			return d
		}
	}

	return 0
}
