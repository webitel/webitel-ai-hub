package main

import (
	"context"
	"io"
	"log/slog"
	"sync"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// liveToolHooks are callbacks the tool host injects into demoCall for Live.
type liveToolHooks struct {
	Say          func(text string) error
	EndAfterTurn func() error
	TakeSilent   func(callID string) bool
}

// liveItem is one Recv result: an event, or the error that ended the session.
type liveItem struct {
	ev  aiprovider.Event
	err error
}

// liveToolHost executes EventToolCall locally and closes after end_call + turnComplete.
// It is itself a RealtimeSession: Recv yields the inner events except tool calls.
//
// While a tool is in flight, SendAudio is dropped so mic barge-in cannot cancel
// the pending Gemini toolCall (interrupted → retry loop).
type liveToolHost struct {
	inner aiprovider.RealtimeSession

	out      chan liveItem
	stop     chan struct{}
	done     chan struct{}
	stopOnce sync.Once
	cancel   context.CancelFunc

	mu       sync.Mutex
	hangup   bool
	toolSeen bool
	turnDone bool
	silent   map[string]struct{}
	inflight map[string]context.CancelFunc
	canceled map[string]struct{}
	closing  sync.Once

	onTool func(name, detail string)
	tools  toolHost // runs the tools; the zero value is untraced
}

func attachLiveTools(parent context.Context, inner aiprovider.RealtimeSession, onTool func(name, detail string)) *liveToolHost {
	return newLiveToolHost(parent, inner, onTool, toolHost{})
}

// attachLive is attachLiveTools for a voice session of this hub: the tools run
// through the hub's tool host, under the session's span and in its conversation,
// so a trace shows a tool call (and the HTTP calls in it) as part of the session.
func (d *demoHub) attachLive(parent context.Context, voice *hub.VoiceSession, onTool func(name, detail string)) *liveToolHost {
	if parent == nil {
		parent = context.Background()
	}

	return newLiveToolHost(withConversation(voice.TraceContext(parent), voice.ID()), voice, onTool, d.tools)
}

func newLiveToolHost(parent context.Context, inner aiprovider.RealtimeSession, onTool func(name, detail string), tools toolHost) *liveToolHost {
	if parent == nil {
		parent = context.Background()
	}

	ctx, cancel := context.WithCancel(parent)
	h := &liveToolHost{
		inner:    inner,
		out:      make(chan liveItem, 256),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
		cancel:   cancel,
		silent:   make(map[string]struct{}),
		inflight: make(map[string]context.CancelFunc),
		canceled: make(map[string]struct{}),
		onTool:   onTool,
		tools:    tools,
	}

	go h.loop(ctx)

	return h
}

func (h *liveToolHost) SendAudio(ctx context.Context, frame []byte) error {
	h.mu.Lock()
	drop := len(h.inflight) > 0 || h.hangup
	h.mu.Unlock()

	if drop {
		// Drop mic while a tool runs (avoids barge-in cancel) and after
		// end_call marks hangup (browser still flushes PCM into a closing socket).
		return nil
	}

	return h.inner.SendAudio(ctx, frame)
}

func (h *liveToolHost) SendText(ctx context.Context, text string) error {
	return h.inner.SendText(ctx, text)
}

func (h *liveToolHost) SendToolResults(ctx context.Context, results []aiprovider.ToolResult) error {
	return h.inner.SendToolResults(ctx, results)
}

func (h *liveToolHost) Recv(ctx context.Context) (aiprovider.Event, error) {
	select {
	case <-ctx.Done():
		return aiprovider.Event{}, ctx.Err()
	case it, ok := <-h.out:
		if !ok {
			return aiprovider.Event{}, io.EOF
		}

		return it.ev, it.err
	}
}

func (h *liveToolHost) Close() error {
	h.cancel()
	h.stopOnce.Do(func() { close(h.stop) })

	err := h.inner.Close()
	<-h.done

	return err
}

// push hands one item to Recv; false means Close was called.
func (h *liveToolHost) push(it liveItem) bool {
	select {
	case h.out <- it:
		return true
	case <-h.stop:
		return false
	}
}

// EndAfterTurn marks this live call as the end of the conversation.
// The tool result is sent with scheduling SILENT; the session closes on turnComplete.
func (h *liveToolHost) EndAfterTurn(callID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.silent[callID] = struct{}{}
	h.hangup = true

	return nil
}

func (h *liveToolHost) takeSilent(callID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	_, ok := h.silent[callID]
	delete(h.silent, callID)

	return ok
}

func (h *liveToolHost) beginTool(callID string) (context.Context, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if callID == "" {
		callID = "_"
	}

	if _, done := h.canceled[callID]; done {
		return nil, false
	}

	ctx, cancel := context.WithCancel(context.Background())
	h.inflight[callID] = cancel

	return ctx, true
}

func (h *liveToolHost) endTool(callID string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if callID == "" {
		callID = "_"
	}

	if cancel, ok := h.inflight[callID]; ok {
		cancel()
		delete(h.inflight, callID)
	}
}

func (h *liveToolHost) isCancelled(callID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	if callID == "" {
		callID = "_"
	}

	_, ok := h.canceled[callID]

	return ok
}

// cancelInflight marks every pending tool as canceled (Gemini barge-in).
func (h *liveToolHost) cancelInflight() {
	h.mu.Lock()
	defer h.mu.Unlock()

	for id, cancel := range h.inflight {
		h.canceled[id] = struct{}{}

		cancel()
		delete(h.inflight, id)
	}
}

func (h *liveToolHost) loop(ctx context.Context) {
	defer close(h.done)
	defer close(h.out)

	for {
		ev, err := h.inner.Recv(ctx)
		if err != nil {
			// Close (or hangup) cancels ctx; that ends the session, it is not a failure.
			if ctx.Err() == nil {
				h.push(liveItem{err: err})
			}

			return
		}

		if ev.Type == aiprovider.EventToolCall && ev.ToolCall != nil {
			h.noteTool()

			go h.runTool(ctx, *ev.ToolCall)

			continue
		}

		if ev.Type == aiprovider.EventInterrupted {
			h.cancelInflight()
		}

		if !h.push(liveItem{ev: ev}) {
			return
		}

		if ev.Type == aiprovider.EventTurnComplete && h.noteTurnComplete() {
			h.closeAsync()
		}
	}
}

func (h *liveToolHost) noteTool() {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.toolSeen = true
	h.turnDone = false
}

func (h *liveToolHost) noteTurnComplete() bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.toolSeen {
		h.turnDone = true
	}

	return h.hangup && h.turnDone
}

func (h *liveToolHost) hangupReady() bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.hangup && h.turnDone
}

func (h *liveToolHost) closeAsync() {
	h.closing.Do(func() {
		go func() { _ = h.Close() }()
	})
}

func (h *liveToolHost) runTool(parent context.Context, call aiprovider.ToolCall) {
	if h.onTool != nil {
		h.onTool(call.Name, "looking up… args="+string(call.Args))
	}

	toolCtx, ok := h.beginTool(call.ID)
	if !ok {
		return
	}
	defer h.endTool(call.ID)

	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	go func() {
		select {
		case <-toolCtx.Done():
			cancel()
		case <-ctx.Done():
		}
	}()

	hooks := &liveToolHooks{
		Say: nil, // never SendText during a pending toolCall
		EndAfterTurn: func() error {
			return h.EndAfterTurn(call.ID)
		},
		TakeSilent: h.takeSilent,
	}

	res := h.tools.run(ctx, call, hooks)
	if h.isCancelled(call.ID) || ctx.Err() != nil {
		if h.onTool != nil {
			h.onTool(call.Name, "canceled")
		}

		slog.Info("provider-demo: drop tool result after cancel", "tool", call.Name, "call_id", call.ID)

		return
	}

	if sendErr := h.inner.SendToolResults(context.Background(), []aiprovider.ToolResult{res}); sendErr != nil {
		if h.onTool != nil {
			h.onTool(call.Name, "send failed: "+sendErr.Error())
		}

		slog.Warn("provider-demo: tool result send failed", "tool", call.Name, "call_id", call.ID, "err", sendErr)
	} else if h.onTool != nil {
		h.onTool(call.Name, "result="+string(res.Output))
	}

	if h.hangupReady() {
		h.closeAsync()
	}
}
