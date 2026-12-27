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

	tests := map[int]error{
		http.StatusOK:                    nil,
		http.StatusNoContent:             nil,
		http.StatusSwitchingProtocols:    nil,
		http.StatusMultipleChoices:       aiprovider.ErrFailed,
		http.StatusBadRequest:            aiprovider.ErrInvalidRequest,
		http.StatusUnauthorized:          aiprovider.ErrAuthFailed,
		http.StatusForbidden:             aiprovider.ErrAuthFailed,
		http.StatusNotFound:              aiprovider.ErrModelNotFound,
		http.StatusRequestTimeout:        aiprovider.ErrTimeout,
		http.StatusConflict:              aiprovider.ErrFailed,
		http.StatusRequestEntityTooLarge: aiprovider.ErrInvalidRequest,
		http.StatusUnprocessableEntity:   aiprovider.ErrInvalidRequest,
		http.StatusTooManyRequests:       aiprovider.ErrQuotaExceeded,
		http.StatusInternalServerError:   aiprovider.ErrFailed,
		http.StatusGatewayTimeout:        aiprovider.ErrTimeout,
	}

	for status, want := range tests {
		got := aiprovider.MapStatus(status)
		if (want == nil && got != nil) || !errors.Is(got, want) {
			t.Errorf("MapStatus(%d) = %v, want %v", status, got, want)
		}
	}
}

func TestMapTransport(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want error
	}{
		{name: "nil"},
		{name: "deadline", err: fmt.Errorf("dial: %w", context.DeadlineExceeded), want: aiprovider.ErrTimeout},
		{name: "net timeout", err: timeoutError{}, want: aiprovider.ErrTimeout},
		{name: "word timeout is not a timeout", err: errors.New("client timeout talking to upstream"), want: aiprovider.ErrFailed},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := aiprovider.MapTransport(tt.err)
			if (tt.want == nil && got != nil) || !errors.Is(got, tt.want) {
				t.Errorf("MapTransport(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

func TestMapTransport_canceledIsNotAProviderFailure(t *testing.T) {
	t.Parallel()

	err := aiprovider.MapTransport(fmt.Errorf("post: %w", context.Canceled))

	if !errors.Is(err, context.Canceled) || errors.Is(err, aiprovider.ErrFailed) {
		t.Fatalf("err = %v, want context.Canceled only", err)
	}

	if aiprovider.Retryable(err) || aiprovider.Fallbackable(err) {
		t.Error("nobody waits for a canceled call")
	}
}
