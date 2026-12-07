package gemini

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// mapError classifies an SDK error. It returns nil for nil and keeps the class
// of an error that is already an adapter error.
func mapError(err error) error {
	if err == nil {
		return nil
	}

	var pe *aiprovider.ProviderError
	if errors.As(err, &pe) {
		return err
	}

	var api genai.APIError
	if !errors.As(err, &api) {
		return aiprovider.MapStatus(0, err)
	}

	class := classify(api)

	return &aiprovider.ProviderError{
		Err:        fmt.Errorf("gemini: %s: %w", api.Message, class),
		Status:     api.Code,
		RetryAfter: retryDelay(api.Details),
	}
}

func classify(api genai.APIError) error {
	if api.Code == 400 {
		switch msg := strings.ToLower(api.Message); {
		case strings.Contains(msg, "token count") && strings.Contains(msg, "exceeds"):
			return aiprovider.ContextLength(nil)
		case looksBlocked(msg):
			return aiprovider.ContentFiltered(nil)
		}
	}

	return aiprovider.MapStatus(api.Code, nil)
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
