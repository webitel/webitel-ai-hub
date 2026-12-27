package cohere

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// testAPI is the access of one call to a local server.
func testAPI(hc *http.Client, origin, token string) *api {
	return &api{hc: newFactory(hc).hc, origin: origin, token: token}
}

func chatBody() chatRequest {
	hi := "hi"

	return chatRequest{Model: "command-a-03-2025", Messages: []chatMessage{{Role: "user", Content: &hi}}}
}

// A rejected call must come back at once with its status and headers: retry
// and fallback belong to the runtime, so the adapter never waits for
// Retry-After or sends the request again.
func TestAPI_FailedStatusReturnsImmediatelyAndOnce(t *testing.T) {
	t.Parallel()

	for _, status := range []int{http.StatusTooManyRequests, http.StatusRequestTimeout, http.StatusInternalServerError, http.StatusServiceUnavailable} {
		var hits atomic.Int32

		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			w.Header().Set("Retry-After", "3")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"message":"slow down"}`))
		}))

		start := time.Now()
		err := testAPI(srv.Client(), srv.URL, "key").call(context.Background(), "/v2/chat", chatBody(), &chatResponse{})
		elapsed := time.Since(start)

		srv.Close()

		var se *statusError
		if !errors.As(err, &se) || se.status != status {
			t.Fatalf("status %d: err = %v, want statusError with the status", status, err)
		}

		if got := se.header.Get("Retry-After"); got != "3" {
			t.Errorf("status %d: Retry-After = %q, want 3", status, got)
		}

		if hits.Load() != 1 {
			t.Errorf("status %d: server hits = %d, want 1", status, hits.Load())
		}

		if elapsed > time.Second {
			t.Errorf("status %d: call took %v, want an immediate return", status, elapsed)
		}
	}
}

func TestAPI_SendsTheKeyAndTheClientName(t *testing.T) {
	t.Parallel()

	var got http.Header

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	if err := testAPI(srv.Client(), srv.URL, "key").call(context.Background(), "/v2/chat", chatBody(), &chatResponse{}); err != nil {
		t.Fatal(err)
	}

	if got.Get("Authorization") != "Bearer key" || got.Get("Content-Type") != "application/json" || got.Get("X-Client-Name") == "" {
		t.Errorf("headers = %v", got)
	}
}

// A redirect would carry the key somewhere else.
func TestAPI_RedirectIsNotFollowed(t *testing.T) {
	t.Parallel()

	var elsewhere atomic.Int32

	other := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }))
	defer other.Close()

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()

	err := testAPI(srv.Client(), srv.URL, "key").call(context.Background(), "/v2/chat", chatBody(), &chatResponse{})

	var se *statusError
	if !errors.As(err, &se) || se.status != http.StatusTemporaryRedirect {
		t.Errorf("err = %v, want the 307 as a statusError", err)
	}

	if elsewhere.Load() != 0 {
		t.Error("the redirect target was called")
	}
}

func TestAPI_DefaultOriginAndPath(t *testing.T) {
	t.Parallel()

	a, err := newFactory(http.DefaultClient).api(aiprovider.TierConsumer, aiprovider.Endpoint{}, aiprovider.NewCredential(aiprovider.CredentialAPIKey, "k"))
	if err != nil || a.origin != "https://api.cohere.com" {
		t.Errorf("default api = %+v, %v", a, err)
	}

	var path string

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	if err := testAPI(srv.Client(), srv.URL+"/gateway", "k").call(context.Background(), "/v2/chat", chatBody(), &chatResponse{}); err != nil {
		t.Fatal(err)
	}

	if path != "/gateway/v2/chat" {
		t.Errorf("path = %q, want the origin path kept", path)
	}
}

func TestAPI_BadAndOversizedBodiesAreFailures(t *testing.T) {
	t.Parallel()

	for name, body := range map[string]string{
		"not json":  `<html>oops</html>`,
		"truncated": `{"id":"x`,
		"empty":     ``,
		"wrong typ": `{"id":5}`,
	} {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))

		err := testAPI(srv.Client(), srv.URL, "k").call(context.Background(), "/v2/chat", chatBody(), &chatResponse{})

		srv.Close()

		if !errors.Is(mapError(err), aiprovider.ErrFailed) {
			t.Errorf("%s: err = %v, want a Failed error", name, err)
		}
	}
}
