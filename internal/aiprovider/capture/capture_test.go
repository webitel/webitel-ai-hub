package capture_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider/capture"
)

// exchange sends a body to an echo server and returns what the server answered.
func exchange(t *testing.T, e *capture.Exchange, body string) string {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "echo ")
		_, _ = io.Copy(w, r.Body)
	}))
	defer server.Close()

	ctx := t.Context()
	if e != nil {
		ctx = capture.WithExchange(ctx, e)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"?key=secret", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}

	req.Header.Set("Authorization", "secret")

	client := &http.Client{Transport: capture.NewTransport(http.DefaultTransport)}

	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}

	return string(got)
}

func text(s *string) string {
	if s == nil {
		return "<nil>"
	}

	return *s
}

func TestExchange(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		exchange          *capture.Exchange
		request, response string
	}{
		"both":          {capture.NewExchange(100, true, true), "привіт", "echo привіт"},
		"request only":  {capture.NewExchange(100, true, false), "привіт", "<nil>"},
		"response only": {capture.NewExchange(100, false, true), "<nil>", "echo привіт"},
		// The limit falls inside a letter, which is dropped.
		"over the limit": {capture.NewExchange(7, true, true), "при…[truncated]", "echo п…[truncated]"},
	}
	for name, tt := range tests {
		if got := exchange(t, tt.exchange, "привіт"); got != "echo привіт" {
			t.Errorf("%s: the answer was changed: %q", name, got)
		}

		if got := text(tt.exchange.Request()); got != tt.request {
			t.Errorf("%s: request = %q, want %q", name, got, tt.request)
		}

		if got := text(tt.exchange.Response()); got != tt.response {
			t.Errorf("%s: response = %q, want %q", name, got, tt.response)
		}
	}
}

func TestNoExchange(t *testing.T) {
	t.Parallel()

	if got := exchange(t, nil, "x"); got != "echo x" {
		t.Errorf("answer = %q", got)
	}
}
