package hub

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// VoiceSession is a live duplex channel the hub tracks for a client: audio
// and text in, audio, transcripts, tool calls and usage out. The events are the
// port's own, already vendor neutral, so the hub relays them and adds what a
// service owes: the session is listed, capped, expired when idle, and its spend
// is recorded once when it ends. Tools run on the client: it answers an
// EventToolCall with SendToolResults.
//
// Recv, SendAudio, SendText and SendToolResults may run on different
// goroutines. A provider failure ends the session. A cancelled Recv leaves the
// session as it was; Close it when done.
type VoiceSession struct {
	*life

	mu     sync.Mutex
	inner  aiprovider.RealtimeSession // nil while opening
	closed bool
	sum    aiprovider.RealtimeUsage
	seen   bool // a usage event arrived, so there is something to record
}

// OpenVoice opens a live session on the profile. It ends when the client closes
// it, the provider ends or fails it, ctx is cancelled (a dropped connection) or
// nobody uses it for the idle timeout; the spend is recorded once then.
func (h *Hub) OpenVoice(ctx context.Context, profile string, cfg aiprovider.RealtimeConfig) (*VoiceSession, error) {
	rn, t, err := h.begin(ctx, profile, KindVoice, true)
	if err != nil {
		return nil, err
	}

	rn.markSession()

	client, err := bind[aiprovider.RealtimeClient](rn, t)
	if err != nil {
		rn.finish(err, nil)

		return nil, err
	}

	s := &VoiceSession{life: newLife(rn.ctx, h.sessions, rn)}

	// Take a slot before the provider is called: a refused open must not cost
	// a vendor connection.
	if err := h.sessions.add(s); err != nil {
		s.cancel()
		rn.discard(err)

		return nil, err
	}

	s.mu.Lock()
	s.arm(func(failure error) { _ = s.end(failure) })
	s.mu.Unlock()

	started := time.Now()

	inner, err := client.Open(s.ctx, cfg)
	rn.step(StepCall, "session open", started, err)

	if err != nil {
		_ = s.end(err)

		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		_ = inner.Close()

		return nil, ErrClosed
	}

	s.inner = inner

	return s, nil
}

func (s *VoiceSession) info() SessionInfo {
	s.mu.Lock()
	defer s.mu.Unlock()

	i := s.baseInfo()

	switch {
	case s.closed:
		i.State = "closed"
	case s.inner == nil:
		i.State = "opening"
	default:
		i.State = "live"
	}

	return i
}

// active returns the provider session for one call and counts it as activity.
func (s *VoiceSession) active() (aiprovider.RealtimeSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed || s.inner == nil {
		return nil, ErrClosed
	}

	s.touch()

	return s.inner, nil
}

// SendAudio sends one PCM frame of the caller's voice.
func (s *VoiceSession) SendAudio(ctx context.Context, frame []byte) error {
	in, err := s.active()
	if err != nil {
		return err
	}

	return s.sent(in.SendAudio(ctx, frame))
}

// SendText sends text as if the caller had said it.
func (s *VoiceSession) SendText(ctx context.Context, text string) error {
	in, err := s.active()
	if err != nil {
		return err
	}

	return s.sent(in.SendText(ctx, text))
}

// SendToolResults answers the tool calls the model made.
func (s *VoiceSession) SendToolResults(ctx context.Context, results []aiprovider.ToolResult) error {
	in, err := s.active()
	if err != nil {
		return err
	}

	return s.sent(in.SendToolResults(ctx, results))
}

// sent reports a failed send. A send that fails because the session ended is
// ErrClosed; any other failure leaves the session to Recv, which sees it too.
func (s *VoiceSession) sent(err error) error {
	if err != nil && s.isClosed() {
		return ErrClosed
	}

	return err
}

func (s *VoiceSession) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.closed
}

// Recv returns the next event. A usage event is added to the session total as
// it passes. io.EOF means the provider ended the session cleanly.
func (s *VoiceSession) Recv(ctx context.Context) (aiprovider.Event, error) {
	in, err := s.active()
	if err != nil {
		return aiprovider.Event{}, err
	}

	ev, err := in.Recv(ctx)
	if err != nil {
		return aiprovider.Event{}, s.recvFailed(ctx, err)
	}

	if u, ok := realtimeUsageOf(ev); ok {
		s.mu.Lock()
		s.sum = addRealtimeUsage(s.sum, u)
		s.seen = true
		s.mu.Unlock()
	}

	return ev, nil
}

func (s *VoiceSession) recvFailed(ctx context.Context, err error) error {
	if s.isClosed() {
		return ErrClosed
	}

	if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return err // the caller gave up waiting; the session is untouched
	}

	if errors.Is(err, io.EOF) {
		_ = s.end(nil)

		return io.EOF
	}

	_ = s.end(err)

	return err
}

// Close ends the session and records its spend.
func (s *VoiceSession) Close() error { return s.end(nil) }

// end closes the session once. failure is why it ended, nil for a normal end.
func (s *VoiceSession) end(failure error) error {
	s.mu.Lock()

	if s.closed {
		s.mu.Unlock()

		return nil
	}

	s.closed = true

	inner := s.inner
	s.inner = nil
	sum, seen := s.sum, s.seen

	s.stopTimer()
	s.mu.Unlock()

	s.leave()

	var closeErr error
	if inner != nil {
		closeErr = inner.Close()
	}

	s.rn.finish(failure, func(rec *UsageRecord) {
		if seen {
			rec.Voice = &sum
		}
	})

	return closeErr
}

// realtimeUsageOf reads the usage an EventUsage carries.
func realtimeUsageOf(ev aiprovider.Event) (aiprovider.RealtimeUsage, bool) {
	if ev.Type != aiprovider.EventUsage {
		return aiprovider.RealtimeUsage{}, false
	}

	u, ok := ev.Usage.(aiprovider.RealtimeUsage)

	return u, ok
}

// addRealtimeUsage sums two usage increments: a session reports usage as
// EventUsage increments, so the total is their sum.
func addRealtimeUsage(a, b aiprovider.RealtimeUsage) aiprovider.RealtimeUsage {
	return aiprovider.RealtimeUsage{
		BaseTokenUsage: aiprovider.BaseTokenUsage{
			PromptTokens:            a.PromptTokens + b.PromptTokens,
			ResponseTokens:          a.ResponseTokens + b.ResponseTokens,
			ThinkingTokens:          a.ThinkingTokens + b.ThinkingTokens,
			CachedReadTokens:        a.CachedReadTokens + b.CachedReadTokens,
			ThoughtsOutsideResponse: a.ThoughtsOutsideResponse || b.ThoughtsOutsideResponse,
		},
		AudioInMs:           a.AudioInMs + b.AudioInMs,
		AudioOutMs:          a.AudioOutMs + b.AudioOutMs,
		SessionMs:           a.SessionMs + b.SessionMs,
		AudioInTokens:       a.AudioInTokens + b.AudioInTokens,
		AudioOutTokens:      a.AudioOutTokens + b.AudioOutTokens,
		ToolUsePromptTokens: a.ToolUsePromptTokens + b.ToolUsePromptTokens,
	}
}
