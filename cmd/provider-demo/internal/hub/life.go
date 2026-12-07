package hub

import (
	"context"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/trace"
)

// life is what every kind of session shares: its identity, the connection
// context, the idle timer and the way out of the hub. A session embeds it and
// owns the rest of its state under its own lock; the fields marked guarded are
// read and written with that lock held.
type life struct {
	sessions *sessions // the list this session is in, and its idle timeout
	rn       *run
	ctx      context.Context //nolint:containedctx // the session's own lifetime, cancelled when it ends
	cancel   context.CancelFunc
	started  time.Time

	timer *time.Timer // guarded
	last  time.Time   // guarded
}

func newLife(ctx context.Context, m *sessions, rn *run) *life {
	sctx, cancel := context.WithCancel(ctx)
	now := time.Now()

	return &life{sessions: m, rn: rn, ctx: sctx, cancel: cancel, started: now, last: now}
}

// arm starts the two watches that end a session nobody closes: the idle timer
// (the client vanished or went quiet) and the connection context (it dropped).
// end is called with why. The caller holds its lock.
func (l *life) arm(end func(failure error)) {
	l.timer = time.AfterFunc(l.sessions.idle, func() { end(ErrIdleTimeout) })

	context.AfterFunc(l.ctx, func() { end(nil) })
}

// touch marks activity and restarts the idle timer. The caller holds its lock.
func (l *life) touch() {
	l.last = time.Now()

	if l.timer != nil {
		l.timer.Reset(l.sessions.idle)
	}
}

// stopTimer is the first step of ending. The caller holds its lock.
func (l *life) stopTimer() {
	if l.timer != nil {
		l.timer.Stop()
	}
}

// leave takes the session out of the hub: the context is cancelled and the
// listing forgets it. It is the second step of ending, after the lock is
// released.
func (l *life) leave() {
	l.cancel()
	l.sessions.remove(l.ID())
}

// ID identifies the session; it is also the ID of its ledger record.
func (l *life) ID() uuid.UUID { return l.rn.rec.ID }

// TraceContext returns ctx carrying the session's span. A client that runs a
// tool for the session starts the tool's span from it, so the tool lands under
// the session in the trace. A client in another process sends the span's
// identity over the wire (W3C traceparent) instead.
func (l *life) TraceContext(ctx context.Context) context.Context {
	return trace.ContextWithSpan(ctx, l.rn.root)
}

// TraceID names the trace of the session, for a client that wants to find it in
// the backend.
func (l *life) TraceID() string { return l.rn.traceID() }

// baseInfo fills the listing fields every session has. The caller holds its lock.
func (l *life) baseInfo() SessionInfo {
	return SessionInfo{
		ID:         l.rn.rec.ID,
		Profile:    l.rn.rec.Profile,
		Provider:   l.rn.rec.Provider,
		Model:      l.rn.rec.Model,
		Kind:       l.rn.rec.Kind,
		Started:    l.started,
		LastActive: l.last,
	}
}
