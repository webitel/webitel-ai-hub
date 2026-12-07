package main

import (
	"net/http"
	"strings"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider/adapter/cohere"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/adapter/gemini"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

// demoProvider is everything the demo knows about one provider. Adding a
// provider is adding one entry to demoProviderTable: the adapters, the API key
// flags and variables, the status line, the cases and the unary and session
// routes are all derived from it.
type demoProvider struct {
	name string

	// adapter builds the provider's adapter over the demo's shared transport.
	adapter func(http.RoundTripper) registry.Adapter

	// keyEnv are the variables the API key is read from, first set wins.
	keyEnv []string

	// chatModel and embedModel are the default models of the unary chat (and its
	// sessions) and of embed. Empty means the provider has no such case.
	chatModel, embedModel string

	// extra are the cases that need a handler of their own: rerank, transcribe,
	// live. Each is written out in full.
	extra []demoCase
}

// demoProviderTable is where a provider is added.
func demoProviderTable() []demoProvider {
	return []demoProvider{
		{
			name:       "gemini",
			adapter:    func(rt http.RoundTripper) registry.Adapter { return gemini.New(gemini.WithTransport(rt)) },
			keyEnv:     []string{"GEMINI_API_KEY", "GOOGLE_API_KEY"},
			chatModel:  "gemini-2.5-flash",
			embedModel: "gemini-embedding-001",
			extra: []demoCase{{
				ID: "gemini.live", Provider: "gemini", Kind: "realtime",
				Title:        "Gemini live (mic)",
				Description:  "Realtime WebSocket with browser mic/speaker",
				DefaultModel: "gemini-2.5-flash-native-audio-preview-12-2025",
				Transport:    "ws",
			}},
		},
		{
			name:       "cohere",
			adapter:    func(rt http.RoundTripper) registry.Adapter { return cohere.New(cohere.WithTransport(rt)) },
			keyEnv:     []string{"COHERE_API_KEY"},
			chatModel:  "command-a-03-2025",
			embedModel: "embed-v4.0",
			extra: []demoCase{
				{
					ID: "cohere.transcribe", Provider: "cohere", Kind: "transcription",
					Title:        "Cohere transcribe",
					Description:  "Unary Transcribe (audio file upload)",
					DefaultModel: "cohere-transcribe-03-2026",
					Transport:    "http",
				},
				{
					ID: "cohere.rerank", Provider: "cohere", Kind: "reranker",
					Title:        "Cohere rerank",
					Description:  "Unary Rerank",
					DefaultModel: "rerank-v4.0-pro",
					Transport:    "http",
				},
			},
		},
	}
}

// label is the provider's name as the demo shows it.
func (p demoProvider) label() string {
	return strings.ToUpper(p.name[:1]) + p.name[1:]
}

// cases are the provider's cases: chat and embed when it has them, then its own.
func (p demoProvider) cases() []demoCase {
	var out []demoCase

	if p.chatModel != "" {
		out = append(out, demoCase{
			ID: chatProfile(p.name), Provider: p.name, Kind: "llm",
			Title: p.label() + " chat", Description: "Unary LLM Generate",
			DefaultModel: p.chatModel, Transport: "http",
		})
	}

	if p.embedModel != "" {
		out = append(out, demoCase{
			ID: embedProfile(p.name), Provider: p.name, Kind: "embedding",
			Title: p.label() + " embed", Description: "Unary Embed",
			DefaultModel: p.embedModel, Transport: "http",
		})
	}

	return append(out, p.extra...)
}
