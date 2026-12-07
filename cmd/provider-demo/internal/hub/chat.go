package hub

import (
	"context"
	"errors"
	"io"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// ChatResult is the answer of Hub.Chat.
type ChatResult struct {
	Response aiprovider.LLMResponse
	Usage    aiprovider.TokenUsage
	TraceID  string
}

// Chat runs one assistant turn. The caller owns the history and the tools: it
// sends the whole conversation and gets one turn back.
func (h *Hub) Chat(ctx context.Context, profile string, req aiprovider.LLMRequest) (ChatResult, error) {
	resp, usage, traceID, err := unary(ctx, h, profile, KindChat,
		func(ctx context.Context, c aiprovider.LLMClient) (aiprovider.LLMResponse, aiprovider.TokenUsage, error) {
			return c.Generate(ctx, req)
		},
		func(rec *UsageRecord, u aiprovider.TokenUsage) { rec.Tokens = &u })

	return ChatResult{Response: resp, Usage: usage, TraceID: traceID}, err
}

// ChatStream is a streamed assistant turn. The spend is recorded once, when the
// stream completes, fails or is closed, whichever comes first.
type ChatStream struct {
	rn    *run
	inner aiprovider.LLMStream
}

// StreamOpen is the answer of Hub.ChatStream. Stream is nil when the call
// failed; TraceID says where to look.
type StreamOpen struct {
	Stream  *ChatStream
	TraceID string
}

// ChatStream opens a streamed assistant turn.
func (h *Hub) ChatStream(ctx context.Context, profile string, req aiprovider.LLMRequest) (StreamOpen, error) {
	rn, t, err := h.begin(ctx, profile, KindChat, true)
	if err != nil {
		return StreamOpen{TraceID: rn.traceID()}, err
	}

	client, err := bind[aiprovider.LLMClient](rn, t)
	if err != nil {
		rn.finish(err, nil)

		return StreamOpen{TraceID: rn.traceID()}, err
	}

	cctx, end := rn.stage(StepCall)

	inner, err := client.Stream(cctx, req)
	end("stream", err)

	if err != nil {
		rn.finish(err, nil)

		return StreamOpen{TraceID: rn.traceID()}, err
	}

	return StreamOpen{Stream: &ChatStream{rn: rn, inner: inner}, TraceID: rn.traceID()}, nil
}

// Recv returns the next event. io.EOF follows the completed event.
func (s *ChatStream) Recv(ctx context.Context) (aiprovider.LLMEvent, error) {
	ev, err := s.inner.Recv(ctx)

	switch {
	case errors.Is(err, io.EOF):
		s.rn.finish(errors.New("stream ended before completion"), nil)
	case err != nil:
		s.rn.finish(err, nil)
	case ev.Type == aiprovider.LLMEventCompleted:
		s.rn.finish(nil, func(rec *UsageRecord) { rec.Tokens = ev.Usage })
	}

	return ev, err
}

// Close ends the stream. A stream closed before it completed is recorded as a
// failed call.
func (s *ChatStream) Close() error {
	s.rn.finish(errors.New("stream closed before completion"), nil)

	return s.inner.Close()
}

// TraceID names the trace of the call.
func (s *ChatStream) TraceID() string { return s.rn.traceID() }
