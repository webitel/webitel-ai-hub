package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// serverWithKeys is the demo server over the fake hub with the keys it was
// started with, by provider name.
func serverWithKeys(t *testing.T, keys map[string]string) *demoServer {
	t.Helper()

	return newDemoServerFor(fakeDemoHub(t), keys)
}

func localRequest(method, path string) *http.Request {
	req := httptest.NewRequest(method, path, nil)
	req.Host = "127.0.0.1:8099"

	return req
}

func TestDemoCases_theListTheUISeesDoesNotDrift(t *testing.T) {
	t.Parallel()

	want := []demoCase{
		{"gemini.chat", "gemini", "llm", "Gemini chat", "Unary LLM Generate", "gemini-2.5-flash", "http"},
		{"gemini.embed", "gemini", "embedding", "Gemini embed", "Unary Embed", "gemini-embedding-001", "http"},
		{"gemini.live", "gemini", "realtime", "Gemini live (mic)", "Realtime WebSocket with browser mic/speaker", "gemini-2.5-flash-native-audio-preview-12-2025", "ws"},
		{"cohere.chat", "cohere", "llm", "Cohere chat", "Unary LLM Generate", "command-a-03-2025", "http"},
		{"cohere.embed", "cohere", "embedding", "Cohere embed", "Unary Embed", "embed-v4.0", "http"},
		{"cohere.transcribe", "cohere", "transcription", "Cohere transcribe", "Unary Transcribe (audio file upload)", "cohere-transcribe-03-2026", "http"},
		{"cohere.rerank", "cohere", "reranker", "Cohere rerank", "Unary Rerank", "rerank-v4.0-pro", "http"},
	}

	if got := demoCases(); !slices.Equal(got, want) {
		t.Fatalf("cases = %+v\nwant    %+v", got, want)
	}
}

func TestStatus_reportsAKeyPerProvider(t *testing.T) {
	t.Parallel()

	s := serverWithKeys(t, map[string]string{"gemini": " k ", "cohere": "  "})

	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, localRequest(http.MethodGet, "/api/status"))

	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}

	if got["gemini_key"] != true || got["cohere_key"] != false {
		t.Fatalf("status = %v", got)
	}
}

func TestRoutes_everyProviderEndpointIsServedAndNeedsItsKey(t *testing.T) {
	t.Parallel()

	s := serverWithKeys(t, nil)

	for _, route := range []struct{ method, path string }{
		{"POST", "/api/gemini/session"}, {"POST", "/api/cohere/session"},
		{"POST", "/api/gemini/chat"}, {"POST", "/api/cohere/chat"},
		{"POST", "/api/gemini/embed"}, {"POST", "/api/cohere/embed"},
		{"POST", "/api/cohere/rerank"}, {"POST", "/api/cohere/transcribe"},
		{"GET", "/api/gemini/live"},
	} {
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, localRequest(route.method, route.path))

		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s %s without a key = %d, want 503", route.method, route.path, rec.Code)
		}
	}
}

func TestRoutes_aKeyBelongsToItsProviderOnly(t *testing.T) {
	t.Parallel()

	s := serverWithKeys(t, map[string]string{"gemini": "k"})

	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, localRequest("POST", "/api/cohere/chat"))

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("cohere chat with only a gemini key = %d, want 503", rec.Code)
	}
}

func TestDemoProvider_anEntryYieldsItsCases(t *testing.T) {
	t.Parallel()

	p := demoProvider{name: "acme", chatModel: "acme-1", embedModel: "acme-e"}

	want := []demoCase{
		{"acme.chat", "acme", "llm", "Acme chat", "Unary LLM Generate", "acme-1", "http"},
		{"acme.embed", "acme", "embedding", "Acme embed", "Unary Embed", "acme-e", "http"},
	}

	if got := p.cases(); !slices.Equal(got, want) {
		t.Fatalf("cases = %+v, want %+v", got, want)
	}

	if got := (demoProvider{name: "acme"}).cases(); len(got) != 0 {
		t.Fatalf("a provider with no models has cases %+v", got)
	}
}

func TestDemoProviderTable_everyProviderIsInTheRegistryAndHasAKeyFlag(t *testing.T) {
	t.Parallel()

	_, names, err := newDemoRegistry(nil)
	if err != nil {
		t.Fatal(err)
	}

	var flagged []string

	for _, f := range keyFlags() {
		flagged = append(flagged, f.Names()[0])
	}

	for _, p := range demoProviderTable() {
		if !slices.Contains(names, p.name) {
			t.Errorf("%s is not in the registry", p.name)
		}

		if !slices.Contains(flagged, p.name+"-key") {
			t.Errorf("%s has no key flag", p.name)
		}
	}
}
