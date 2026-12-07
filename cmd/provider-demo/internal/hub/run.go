package hub

import (
	"context"
	"reflect"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

// run is one call in flight: its trace and the one ledger record it owes.
// Every call kind goes through it, so the order of the steps and the
// "exactly one record" rule live here and nowhere else.
//
// The call is also one span, "hub.<kind>", that lives as long as the call does
// (for a session, until it ends); each step is a child span under it. The Trace
// and the spans are written together, in stage and step, so they cannot disagree.
type run struct {
	h    *Hub
	ctx  context.Context //nolint:containedctx // carries the root span; steps start from it
	root trace.Span

	mu        sync.Mutex
	rec       UsageRecord
	chosen    bool // a target is known, so there is something to bill
	done      bool
	rootEnded bool
	session   bool // outlives the request: its tokens are on its turns
}

// begin looks the profile up. The returned run is never nil: on failure it
// holds the trace but owes no record, because no provider was chosen.
func (h *Hub) begin(ctx context.Context, profile string, kind Kind, streamed bool) (*run, Target, error) {
	attrs := []attribute.KeyValue{
		attribute.String(attrKind, string(kind)),
		attribute.String(attrProfile, profile),
		attribute.Bool(attrStreamed, streamed),
	}
	if op, ok := operationName(kind); ok {
		attrs = append(attrs, attribute.String(attrOperation, op))
	}

	ctx, root := h.tracer.Start(ctx, "hub."+string(kind), trace.WithAttributes(attrs...))
	rn := &run{h: h, ctx: ctx, root: root}

	// The lookup runs under its own span: a service reads the profile from a
	// store here, and that call is what the span should show.
	pctx, end := rn.stage(StepProfile)

	t, err := h.profiles.Get(pctx, profile)
	if err != nil {
		end(profile, err)

		rn.mu.Lock()
		rn.closeRoot("error", err)
		rn.mu.Unlock()

		return rn, Target{}, err
	}

	end(profile+" → "+t.Descriptor.Provider+"/"+t.Endpoint.EffectiveModel, nil)

	rn.chosen = true
	rn.rec = UsageRecord{
		ID:           uuid.New(),
		ConnectionID: t.ConnectionID,
		At:           time.Now(),
		Profile:      profile,
		Provider:     t.Descriptor.Provider,
		Model:        t.Endpoint.EffectiveModel,
		Kind:         kind,
		Outcome:      OutcomeOK,
		Streamed:     streamed,
	}

	root.SetAttributes(
		attribute.String(attrProvider, rn.rec.Provider),
		attribute.String(attrModel, rn.rec.Model),
		attribute.String(attrRecordID, rn.rec.ID.String()),
	)

	if t.ConnectionID != uuid.Nil {
		root.SetAttributes(attribute.String(attrConnectionID, t.ConnectionID.String()))
	}

	return rn, t, nil
}

// bind resolves capability C of the target through the registry.
func bind[C any](rn *run, t Target) (C, error) {
	started := time.Now()

	c, err := registry.Resolve[C](rn.h.reg, t.Descriptor, t.Endpoint, t.Credential)
	rn.step(StepResolve, reflect.TypeFor[C]().Name(), started, err)

	return c, err
}

// markSession says the call is a session, which outlives the request that
// opened it.
func (rn *run) markSession() {
	rn.session = true
	rn.root.SetAttributes(
		attribute.Bool(attrSession, true),
		attribute.String(attrConversation, rn.rec.ID.String()),
	)
}

// stage starts a step whose callee needs to run under its span: the returned
// context carries it, so what the callee starts (an HTTP request, say) nests
// there. end ends the span with the step's detail.
func (rn *run) stage(name string) (context.Context, func(detail string, err error)) {
	ctx, span := rn.h.tracer.Start(rn.ctx, "hub."+name)

	return ctx, func(detail string, err error) {
		span.SetAttributes(attribute.String(attrStepDetail, detail))
		endSpan(span, err)
	}
}

// step records a step that has already happened and has no callee to nest.
func (rn *run) step(name, detail string, started time.Time, err error) {
	rn.mu.Lock()
	defer rn.mu.Unlock()

	rn.span(name, detail, started, err)
}

// span writes the span of a finished step, under the call's span.
func (rn *run) span(name, detail string, started time.Time, err error) {
	_, sp := rn.h.tracer.Start(rn.ctx, "hub."+name, trace.WithTimestamp(started), detailAttr(detail))
	endSpan(sp, err)
}

// closeRoot ends the call's span with how the call went. The caller holds mu.
func (rn *run) closeRoot(outcome string, err error) {
	if rn.rootEnded {
		return
	}

	rn.rootEnded = true

	rn.root.SetAttributes(attribute.String(attrOutcome, outcome))
	endSpan(rn.root, err)
}

// discard drops the record the run owes: the call was refused (err says why)
// before anything happened, so there is nothing to bill.
func (rn *run) discard(err error) {
	rn.mu.Lock()
	defer rn.mu.Unlock()

	rn.chosen = false
	rn.closeRoot("refused", err)
}

// traceID names the trace the call is in, for a client that wants to find it in
// the backend. It is empty when nothing is traced.
func (rn *run) traceID() string {
	sc := rn.root.SpanContext()
	if !sc.HasTraceID() {
		return ""
	}

	return sc.TraceID().String()
}

// finish writes the record, once. err nil means the call delivered; note puts
// the usage on the record, also for a failed call. Later calls do nothing.
func (rn *run) finish(err error, note func(*UsageRecord)) {
	rn.mu.Lock()
	defer rn.mu.Unlock()

	if rn.done || !rn.chosen {
		return
	}

	rn.done = true

	// Spend that already happened is recorded whether or not the call ended well.
	if note != nil {
		note(&rn.rec)
	}

	// A call's tokens are on its span; a session's are on its turns.
	if rn.rec.Tokens != nil && !rn.session {
		rn.root.SetAttributes(tokenAttrs(*rn.rec.Tokens)...)
	}

	if err != nil {
		rn.rec.Outcome = OutcomeError
		rn.rec.Err = err.Error()
	} else {
		started := time.Now()
		rn.span(StepUsage, rn.rec.ID.String(), started, nil)
	}

	rn.h.ledger.Record(rn.rec)
	rn.closeRoot(string(rn.rec.Outcome), err)
}

// unary runs one request/response call: bind C, invoke it, record the spend.
func unary[C, R, U any](
	ctx context.Context, h *Hub, profile string, kind Kind,
	invoke func(context.Context, C) (R, U, error), note func(*UsageRecord, U),
) (res R, usage U, traceID string, err error) {
	rn, t, err := h.begin(ctx, profile, kind, false)
	if err != nil {
		return res, usage, rn.traceID(), err
	}

	client, err := bind[C](rn, t)
	if err != nil {
		rn.finish(err, nil)

		return res, usage, rn.traceID(), err
	}

	cctx, end := rn.stage(StepCall)

	res, usage, err = invoke(cctx, client)
	end(string(kind), err)

	if err != nil {
		rn.finish(err, nil)

		return res, usage, rn.traceID(), err
	}

	rn.finish(nil, func(rec *UsageRecord) { note(rec, usage) })

	return res, usage, rn.traceID(), nil
}
