package gemini

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"google.golang.org/genai"

	kiterrors "github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// mapError classifies an SDK error. It returns nil for nil and keeps the class
// of an error that is already an adapter error.
func mapError(err error) error {
	if err == nil {
		return nil
	}

	var pe *aiprovider.Error
	if errors.As(err, &pe) {
		return err
	}

	var api genai.APIError
	if !errors.As(err, &api) {
		return aiprovider.MapTransport(err)
	}

	return &aiprovider.Error{
		Err:        withCause(classify(api), fmt.Errorf("gemini: HTTP %d: %s", api.Code, api.Message)),
		Status:     api.Code,
		RetryAfter: retryDelay(api.Details),
	}
}

// withCause keeps the vendor text for the log. The text of the result stays the
// one of class, because it reaches the client.
func withCause(class, cause error) error {
	return kiterrors.Wrap(class, kiterrors.WithCause(cause))
}

func classify(api genai.APIError) error {
	if api.Code == 400 {
		switch msg := strings.ToLower(api.Message); {
		case hasReason(api.Details, "API_KEY_INVALID"):
			// The consumer API answers 400, not 401, to a wrong or expired key.
			return aiprovider.ErrAuthFailed
		case strings.Contains(msg, "token count") && strings.Contains(msg, "exceeds"):
			return aiprovider.ErrContextLength
		case looksBlocked(msg):
			return aiprovider.ErrContentFiltered
		}
	}

	return aiprovider.MapStatus(api.Code)
}

// hasReason looks for the reason in google.rpc.ErrorInfo of the error details.
func hasReason(details []map[string]any, reason string) bool {
	return slices.ContainsFunc(details, func(d map[string]any) bool { return text(d, "reason") == reason })
}

// blockMarkers follow the Gemini API "generation blocked" codes.
var blockMarkers = []string{
	"safety", "blocked", "prohibit", "content_filter", "recitation", "spii", "blocklist",
}

func looksBlocked(msg string) bool {
	for _, m := range blockMarkers {
		if strings.Contains(msg, m) {
			return true
		}
	}

	return false
}

// retryDelay reads google.rpc.RetryInfo from the error details.
func retryDelay(details []map[string]any) time.Duration {
	for _, d := range details {
		if !strings.HasSuffix(text(d, "@type"), "google.rpc.RetryInfo") {
			continue
		}

		if delay, err := time.ParseDuration(text(d, "retryDelay")); err == nil && delay > 0 {
			return delay
		}
	}

	return 0
}

func text(m map[string]any, key string) string {
	v, ok := m[key].(string)
	if !ok {
		return ""
	}

	return v
}
