// Package hub is the shape of the future AI Hub runtime, kept inside the demo.
//
// A caller names a profile; the hub finds its target, binds the capability
// through the registry, calls the provider and records the spend. It knows
// nothing about HTTP, the CLI or a database: Profiles and Ledger are the two
// seams a real service fills with a store.
//
// One-shot calls (Chat, Embed, Rerank, Transcribe) and streams (ChatStream)
// live for a single request. A session (OpenChat) lives across requests, holds
// its own history and is tracked by the hub, so many connections can be listed,
// capped and expired in one place.
package hub

import (
	"time"

	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

// tracerName is the instrumentation scope of the hub's spans.
const tracerName = "github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"

// Defaults for a hub that is given no options.
const (
	DefaultIdleTimeout = 5 * time.Minute
	DefaultMaxSessions = 1000
)

// Hub runs calls against provider adapters.
type Hub struct {
	reg      *registry.Registry
	profiles Profiles
	ledger   Ledger
	tracer   trace.Tracer

	sessions *sessions
}

// Option tunes a Hub.
type Option func(*Hub)

// WithIdleTimeout closes a session that nobody used for d. It covers a client
// that vanished and one that never answers a tool call.
func WithIdleTimeout(d time.Duration) Option {
	return func(h *Hub) { h.sessions.idle = d }
}

// WithMaxSessions caps the open sessions of the hub; the next OpenChat fails
// with ErrTooManySessions until one closes.
func WithMaxSessions(n int) Option {
	return func(h *Hub) { h.sessions.max = n }
}

// WithTracerProvider sends the hub's spans to tp. Without it the hub traces
// nothing: the spans are no-ops and cost nothing.
func WithTracerProvider(tp trace.TracerProvider) Option {
	return func(h *Hub) { h.tracer = tp.Tracer(tracerName) }
}

// New builds a hub. reg holds the adapters, profiles says where a profile name
// leads, ledger receives one record per call.
func New(reg *registry.Registry, profiles Profiles, ledger Ledger, opts ...Option) *Hub {
	h := &Hub{
		reg:      reg,
		profiles: profiles,
		ledger:   ledger,
		tracer:   noop.NewTracerProvider().Tracer(tracerName),
		sessions: newSessions(DefaultIdleTimeout, DefaultMaxSessions),
	}

	for _, o := range opts {
		o(h)
	}

	return h
}

// Sessions lists the open sessions, oldest first.
func (h *Hub) Sessions() []SessionInfo { return h.sessions.list() }
