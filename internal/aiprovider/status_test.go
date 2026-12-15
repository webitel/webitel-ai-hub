package aiprovider_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

type timeoutError struct{}

func (timeoutError) Error() string   { return "boom" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return false }

func TestMapCall_runsInspectBeforeStatus(t *testing.T) {
	t.Parallel()

	err := aiprovider.MapCall(http.StatusBadRequest, []byte("x"), nil, func(status int, body []byte) error {
		if status != http.StatusBadRequest || string(body) != "x" {
			t.Fatalf("inspect got %d %q", status, body)
		}

		return aiprovider.ErrContentFiltered
	})
	if !errors.Is(err, aiprovider.ErrContentFiltered) {
		t.Fatalf("err = %v", err)
	}
}

func TestCheckEmbedCount(t *testing.T) {
	t.Parallel()

	if err := aiprovider.CheckEmbedCount(2, 2); err != nil {
		t.Fatalf("err = %v", err)
	}

	err := aiprovider.CheckEmbedCount(1, 2)
	// Error() of a go-kit error leaves the cause out, formatting includes it.
	if !errors.Is(err, aiprovider.ErrFailed) || !strings.Contains(fmt.Sprint(err), "got 1 embeddings for 2 inputs") {
		t.Fatalf("err = %v", err)
	}
}

func TestMapStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		status    int
		transport error
		want      error
	}{
		{name: "ok", status: http.StatusOK},
		{name: "no content", status: http.StatusNoContent},
		{name: "switching protocols", status: http.StatusSwitchingProtocols},
		{name: "multiple choices is not success", status: http.StatusMultipleChoices, want: aiprovider.ErrFailed},
		{name: "too many requests", status: http.StatusTooManyRequests, want: aiprovider.ErrQuotaExceeded},
		{name: "request timeout", status: http.StatusRequestTimeout, want: aiprovider.ErrTimeout},
		{name: "gateway timeout", status: http.StatusGatewayTimeout, want: aiprovider.ErrTimeout},
		{name: "server error", status: http.StatusInternalServerError, want: aiprovider.ErrFailed},
		{name: "bad request is not safety", status: http.StatusBadRequest, want: aiprovider.ErrInvalidRequest},
		{name: "unprocessable", status: http.StatusUnprocessableEntity, want: aiprovider.ErrInvalidRequest},
		{name: "unauthorized", status: http.StatusUnauthorized, want: aiprovider.ErrAuthFailed},
		{name: "forbidden", status: http.StatusForbidden, want: aiprovider.ErrAuthFailed},
		{name: "deadline", transport: fmt.Errorf("dial: %w", context.DeadlineExceeded), want: aiprovider.ErrTimeout},
		{name: "net timeout", transport: timeoutError{}, want: aiprovider.ErrTimeout},
		{name: "word timeout is not a timeout", transport: errors.New("client timeout talking to upstream"), want: aiprovider.ErrFailed},
		{name: "transport wins over status", status: http.StatusInternalServerError, transport: context.DeadlineExceeded, want: aiprovider.ErrTimeout},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := aiprovider.MapStatus(tt.status, tt.transport)
			if tt.want == nil {
				if got != nil {
					t.Errorf("MapStatus(%d, %v) = %v, want nil", tt.status, tt.transport, got)
				}

				return
			}

			if !errors.Is(got, tt.want) {
				t.Errorf("errors.Is(MapStatus(%d, %v), %v) = false", tt.status, tt.transport, tt.want)
			}
		})
	}
}
