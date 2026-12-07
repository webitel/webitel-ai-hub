package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

type fakeLiveSession struct {
	events chan aiprovider.Event
	closed chan struct{}

	mu      sync.Mutex
	results []aiprovider.ToolResult
	texts   []string
	audio   [][]byte
}

func newFakeLiveSession() *fakeLiveSession {
	return &fakeLiveSession{
		events: make(chan aiprovider.Event, 8),
		closed: make(chan struct{}),
	}
}

func (s *fakeLiveSession) SendAudio(_ context.Context, frame []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	cp := append([]byte(nil), frame...)
	s.audio = append(s.audio, cp)

	return nil
}

func (s *fakeLiveSession) SendText(_ context.Context, text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.texts = append(s.texts, text)

	return nil
}

func (s *fakeLiveSession) SendToolResults(_ context.Context, results []aiprovider.ToolResult) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.results = append(s.results, results...)

	return nil
}

func (s *fakeLiveSession) Recv(ctx context.Context) (aiprovider.Event, error) {
	select {
	case <-ctx.Done():
		return aiprovider.Event{}, ctx.Err()
	case ev, ok := <-s.events:
		if !ok {
			return aiprovider.Event{}, io.EOF
		}

		return ev, nil
	}
}

func (s *fakeLiveSession) Close() error {
	select {
	case <-s.closed:
	default:
		close(s.closed)
		close(s.events)
	}

	return nil
}

func TestLiveToolHost_endCallClosesAfterTurnComplete(t *testing.T) {
	t.Parallel()

	inner := newFakeLiveSession()
	host := attachLiveTools(context.Background(), inner, nil)

	inner.events <- aiprovider.Event{
		Type: aiprovider.EventToolCall,
		ToolCall: &aiprovider.ToolCall{
			ID:   "c1",
			Name: "end_call",
			Args: json.RawMessage(`{}`),
		},
	}

	deadline := time.After(2 * time.Second)

waitResults:
	for {
		inner.mu.Lock()
		n := len(inner.results)
		inner.mu.Unlock()

		if n > 0 {
			break waitResults
		}

		select {
		case <-deadline:
			t.Fatal("timed out waiting for tool result")
		case <-time.After(10 * time.Millisecond):
		}
	}

	inner.mu.Lock()
	got := inner.results[0]
	inner.mu.Unlock()

	if got.Scheduling != scheduleSilent {
		t.Fatalf("scheduling = %q, want %q", got.Scheduling, scheduleSilent)
	}

	inner.events <- aiprovider.Event{Type: aiprovider.EventTurnComplete}

	select {
	case <-inner.closed:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for session close after turnComplete")
	}

	_ = host.Close()
}

func TestLiveToolHost_dropsAudioWhileToolInFlight(t *testing.T) {
	t.Parallel()

	inner := newFakeLiveSession()
	host := attachLiveTools(context.Background(), inner, nil)

	host.mu.Lock()
	host.inflight["c1"] = func() {}
	host.mu.Unlock()

	if err := host.SendAudio(context.Background(), []byte{1, 2, 3, 4}); err != nil {
		t.Fatalf("SendAudio: %v", err)
	}

	inner.mu.Lock()
	n := len(inner.audio)
	inner.mu.Unlock()

	if n != 0 {
		t.Fatalf("audio frames forwarded while tool in flight: %d", n)
	}

	host.endTool("c1")

	if err := host.SendAudio(context.Background(), []byte{1, 2, 3, 4}); err != nil {
		t.Fatalf("SendAudio after end: %v", err)
	}

	inner.mu.Lock()
	n = len(inner.audio)
	inner.mu.Unlock()

	if n != 1 {
		t.Fatalf("audio frames after endTool = %d, want 1", n)
	}

	_ = host.Close()
}

func TestLiveToolHost_dropsAudioAfterHangup(t *testing.T) {
	t.Parallel()

	inner := newFakeLiveSession()
	host := attachLiveTools(context.Background(), inner, nil)

	if err := host.EndAfterTurn("c1"); err != nil {
		t.Fatal(err)
	}

	if err := host.SendAudio(context.Background(), []byte{9, 9}); err != nil {
		t.Fatalf("SendAudio after hangup: %v", err)
	}

	inner.mu.Lock()
	n := len(inner.audio)
	inner.mu.Unlock()

	if n != 0 {
		t.Fatalf("audio forwarded after hangup: %d", n)
	}

	_ = host.Close()
}

func TestLiveToolHost_interruptCancelsInflight(t *testing.T) {
	t.Parallel()

	inner := newFakeLiveSession()
	host := attachLiveTools(context.Background(), inner, nil)

	toolCtx, ok := host.beginTool("w1")
	if !ok {
		t.Fatal("beginTool failed")
	}

	inner.events <- aiprovider.Event{Type: aiprovider.EventInterrupted}

	select {
	case <-toolCtx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("inflight tool was not canceled on interrupt")
	}

	if !host.isCancelled("w1") {
		t.Fatal("call id was not marked canceled")
	}

	_ = host.Close()
}

func TestChatToolsEnabled(t *testing.T) {
	t.Parallel()

	if !chatToolsEnabled(chatBody{}) {
		t.Fatal("nil tools pointer should default to true")
	}

	off := false
	if chatToolsEnabled(chatBody{Tools: &off}) {
		t.Fatal("tools=false should disable")
	}
}

func TestLiveToolHost_recvForwardsEventsButNotToolCalls(t *testing.T) {
	t.Parallel()

	inner := newFakeLiveSession()
	host := attachLiveTools(context.Background(), inner, nil)

	defer host.Close()

	inner.events <- aiprovider.Event{
		Type:     aiprovider.EventToolCall,
		ToolCall: &aiprovider.ToolCall{ID: "c1", Name: "get_weather", Args: json.RawMessage(`{"city":""}`)},
	}

	inner.events <- aiprovider.Event{Type: aiprovider.EventTranscriptFinal, Text: "hi"}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	ev, err := host.Recv(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if ev.Type != aiprovider.EventTranscriptFinal || ev.Text != "hi" {
		t.Fatalf("first event = %+v, want the transcript (tool call must be swallowed)", ev)
	}
}

func TestLiveToolHost_recvEndsWithEOFWhenInnerEnds(t *testing.T) {
	t.Parallel()

	inner := newFakeLiveSession()
	host := attachLiveTools(context.Background(), inner, nil)

	_ = inner.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if _, err := host.Recv(ctx); !errors.Is(err, io.EOF) {
		t.Fatalf("Recv after inner end = %v, want io.EOF", err)
	}

	_ = host.Close()
}

func TestAddRealtimeUsage(t *testing.T) {
	t.Parallel()

	a := aiprovider.RealtimeUsage{AudioInMs: 10, SessionMs: 5, AudioOutTokens: 2}
	a.PromptTokens = 100

	b := aiprovider.RealtimeUsage{AudioInMs: 1, ToolUsePromptTokens: 7}
	b.PromptTokens = 50
	b.ThoughtsOutsideResponse = true

	got := addRealtimeUsage(a, b)

	if got.PromptTokens != 150 || got.AudioInMs != 11 || got.SessionMs != 5 ||
		got.AudioOutTokens != 2 || got.ToolUsePromptTokens != 7 || !got.ThoughtsOutsideResponse {
		t.Fatalf("sum = %+v", got)
	}
}

func TestRealtimeUsageOf(t *testing.T) {
	t.Parallel()

	u := aiprovider.RealtimeUsage{AudioInMs: 3}

	got, ok := realtimeUsageOf(aiprovider.Event{Type: aiprovider.EventUsage, Usage: u})
	if !ok || got.AudioInMs != 3 {
		t.Fatalf("got %+v ok=%v", got, ok)
	}

	if _, ok := realtimeUsageOf(aiprovider.Event{Type: aiprovider.EventTurnComplete}); ok {
		t.Fatal("non-usage event must not yield usage")
	}
}

// Hangup closes the host while its loop waits in inner.Recv. The canceled
// context that Recv then reports must read as a clean end, not as an error.
func TestLiveToolHost_closeEndsWithEOFNotContextError(t *testing.T) {
	t.Parallel()

	for range 50 {
		inner := newFakeLiveSession()
		host := attachLiveTools(context.Background(), inner, nil)

		_ = host.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)

		_, err := host.Recv(ctx)

		cancel()

		if !errors.Is(err, io.EOF) {
			t.Fatalf("Recv after Close = %v, want io.EOF", err)
		}
	}
}
