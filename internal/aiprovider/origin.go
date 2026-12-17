package aiprovider

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// ParseHTTPSOrigin checks a connection base URL and returns scheme, host, and
// path with the trailing slash removed. Query, fragment, and userinfo are
// rejected. An empty raw value is an error; the vendor picks its own default.
func ParseHTTPSOrigin(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("https origin is empty")
	}

	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("parse https origin: %w", err)
	}

	if u.Scheme != "https" {
		return "", errors.New("https origin scheme must be https")
	}

	if u.User != nil {
		return "", errors.New("https origin must not contain userinfo")
	}

	if u.Host == "" {
		return "", errors.New("https origin host is empty")
	}

	if u.RawQuery != "" {
		return "", errors.New("https origin must not contain a query")
	}

	if u.Fragment != "" {
		return "", errors.New("https origin must not contain a fragment")
	}

	path := strings.TrimRight(u.EscapedPath(), "/")

	return u.Scheme + "://" + u.Host + path, nil
}
