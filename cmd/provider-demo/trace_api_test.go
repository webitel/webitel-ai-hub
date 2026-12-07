package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func postRaw(s *demoServer, path string, body any) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)

	ctx, done := context.WithCancel(context.Background())
	defer done()

	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw)).WithContext(ctx)
	req.Host = "127.0.0.1:8099"

	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)

	return rec
}

func TestChatAPI_aResultNamesItsTrace(t *testing.T) {
	t.Parallel()

	tp, spans := recorder()
	s, _ := sessionServer(t, [][]aiprovider.LLMEvent{textTurn("ok", tok(1, 1))}, hub.WithTracerProvider(tp))

	rec := postRaw(s, "/api/gemini/chat", map[string]any{"prompt": "hi", "tools": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}

	var out struct {
		TraceID string `json:"trace_id"`
		Trace   any    `json:"trace"`
	}

	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}

	if want := sessionSpan(t, spans).SpanContext().TraceID().String(); out.TraceID == "" || out.TraceID != want {
		t.Fatalf("trace_id = %q, want %q", out.TraceID, want)
	}

	if out.Trace != nil {
		t.Fatalf("the local trace is gone from the result, got %v", out.Trace)
	}
}

func TestChatAPI_aFailedCallNamesItsTraceInAHeader(t *testing.T) {
	t.Parallel()

	tp, spans := recorder()

	// Without tools the chat is one unary call; the scripted provider fails it.
	s, _ := sessionServer(t, nil, hub.WithTracerProvider(tp))

	rec := postRaw(s, "/api/gemini/chat", map[string]any{"prompt": "hi", "tools": false})
	if rec.Code == http.StatusOK {
		t.Fatal("the scripted provider must fail a unary call")
	}

	want := spanByName(t, spans, "hub.chat").SpanContext().TraceID().String()
	if got := rec.Header().Get("X-Trace-Id"); got == "" || got != want {
		t.Fatalf("X-Trace-Id = %q, want %q", got, want)
	}
}

func TestStatus_tellsWhereTracesAreRead(t *testing.T) {
	t.Parallel()

	s, _ := sessionServer(t, nil)
	s.traceURL = "http://localhost:18888/traces/detail/"

	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.Host = "127.0.0.1:8099"

	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)

	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}

	if out["trace_url"] != "http://localhost:18888/traces/detail/" {
		t.Fatalf("status = %v", out)
	}
}

func TestStatus_hasNoTraceURLWhenNothingIsTraced(t *testing.T) {
	t.Parallel()

	s, _ := sessionServer(t, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.Host = "127.0.0.1:8099"

	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)

	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)

	if _, ok := out["trace_url"]; ok {
		t.Fatalf("status = %v, want no trace_url", out)
	}
}

func TestSessionOpen_namesTheTraceOfTheSession(t *testing.T) {
	t.Parallel()

	tp, spans := recorder()
	s, _ := sessionServer(t, nil, hub.WithTracerProvider(tp))

	var o openedView
	if code := post(t, s, "/api/gemini/session", map[string]any{}, &o); code != http.StatusOK {
		t.Fatalf("open: %d", code)
	}

	var root string

	for _, sp := range spans.Started() {
		if sp.Name() == "hub.chat" {
			root = sp.SpanContext().TraceID().String()
		}
	}

	if o.TraceID == "" || o.TraceID != root {
		t.Fatalf("trace_id = %q, want %q", o.TraceID, root)
	}
}
