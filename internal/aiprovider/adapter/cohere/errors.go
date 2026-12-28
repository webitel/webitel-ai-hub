package cohere

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	kiterrors "github.com/webitel/webitel-go-kit/pkg/errors"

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

	var pe *aiprovider.Error
	if errors.As(err, &pe) {
		return err
	}

	var se *statusError
	if !errors.As(err, &se) {
		return aiprovider.MapTransport(err)
	}

	msg := vendorMessage(se)

	return &aiprovider.Error{
		Err:        withCause(classify(se.status, msg), fmt.Errorf("cohere: HTTP %d: %s", se.status, msg)),
		Status:     se.status,
		RetryAfter: retryAfter(se.header),
	}
}

// withCause keeps the vendor text for the log. The text of the result stays the
// one of class, because it reaches the client.
func withCause(class, cause error) error {
	return kiterrors.Wrap(class, kiterrors.WithCause(cause))
}

func classify(status int, msg string) error {
	switch {
	case status == statusDenyListed:
		return aiprovider.ErrContentFiltered
	case status == http.StatusBadRequest && strings.Contains(strings.ToLower(msg), "too many tokens"):
		return aiprovider.ErrContextLength
	default:
		return aiprovider.MapStatus(status)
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
