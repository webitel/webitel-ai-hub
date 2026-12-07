package hub_test

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

type liveItem struct {
	ev  aiprovider.Event
	err error
}

// fakeLive is a RealtimeSession the test feeds by hand. Closing the events
// channel is a clean end; Close makes Recv fail.
type fakeLive struct {
	events  chan liveItem
	closeCh chan struct{}
	once    sync.Once
	closed  atomic.Int32

	mu      sync.Mutex
	audio   [][]byte
	texts   []string
	results [][]aiprovider.ToolResult
}

func newFakeLive() *fakeLive {
	return &fakeLive{events: make(chan liveItem, 64), closeCh: make(chan struct{})}
}

func (f *fakeLive) push(ev aiprovider.Event) { f.events <- liveItem{ev: ev} }

func (f *fakeLive) SendAudio(_ context.Context, frame []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.audio = append(f.audio, frame)

	return nil
}

func (f *fakeLive) SendText(_ context.Context, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.texts = append(f.texts, text)

	return nil
}

func (f *fakeLive) SendToolResults(_ context.Context, r []aiprovider.ToolResult) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.results = append(f.results, r)

	return nil
}

func (f *fakeLive) Recv(ctx context.Context) (aiprovider.Event, error) {
	select {
	case <-ctx.Done():
		return aiprovider.Event{}, ctx.Err()
	case <-f.closeCh:
		return aiprovider.Event{}, errors.New("fake: session closed")
	case it, ok := <-f.events:
		if !ok {
			return aiprovider.Event{}, io.EOF
		}

		return it.ev, it.err
	}
}

func (f *fakeLive) Close() error {
	f.closed.Add(1)
	f.once.Do(func() { close(f.closeCh) })

	return nil
}

func (f *fakeLive) sent() (audio, texts, results int) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return len(f.audio), len(f.texts), len(f.results)
}

type liveClient struct {
	sess    *fakeLive
	openErr error
	cfg     aiprovider.RealtimeConfig
}

func (c *liveClient) Open(_ context.Context, cfg aiprovider.RealtimeConfig) (aiprovider.RealtimeSession, error) {
	c.cfg = cfg

	if c.openErr != nil {
		return nil, c.openErr
	}

	return c.sess, nil
}

func usageEvent(u aiprovider.RealtimeUsage) aiprovider.Event {
	return aiprovider.Event{Type: aiprovider.EventUsage, Usage: u}
}

func rtUsage(prompt, resp, inMs, outMs int64) aiprovider.RealtimeUsage {
	return aiprovider.RealtimeUsage{
		BaseTokenUsage: aiprovider.BaseTokenUsage{PromptTokens: prompt, ResponseTokens: resp},
		AudioInMs:      inMs,
		AudioOutMs:     outMs,
	}
}

func openVoice(t *testing.T, h *hub.Hub) *hub.VoiceSession {
	t.Helper()

	s, err := h.OpenVoice(context.Background(), "voice", aiprovider.RealtimeConfig{})
	if err != nil {
		t.Fatalf("OpenVoice: %v", err)
	}

	return s
}

func TestVoiceSession_relaysEventsDelegatesSendsAndRecordsTheSumOnClose(t *testing.T) {
	live := newFakeLive()
	rt := &liveClient{sess: live}
	h, l := newHub(t, vendor{realtime: rt})
	cfg := aiprovider.RealtimeConfig{Instructions: "greet", InputRateHz: 16000}

	s, err := h.OpenVoice(context.Background(), "voice", cfg)
	if err != nil {
		t.Fatalf("OpenVoice: %v", err)
	}

	if rt.cfg.Instructions != "greet" || rt.cfg.InputRateHz != 16000 {
		t.Fatalf("provider got config %+v", rt.cfg)
	}

	call := aiprovider.ToolCall{ID: "c1", Name: "weather"}
	live.push(aiprovider.Event{Type: aiprovider.EventAudioOut, Audio: []byte{1, 2}})
	live.push(usageEvent(rtUsage(10, 2, 1000, 0)))
	live.push(aiprovider.Event{Type: aiprovider.EventToolCall, ToolCall: &call})
	live.push(usageEvent(rtUsage(5, 4, 0, 700)))

	var types []aiprovider.EventType

	for range 4 {
		ev, err := s.Recv(context.Background())
		if err != nil {
			t.Fatalf("Recv: %v", err)
		}

		types = append(types, ev.Type)
	}

	want := []aiprovider.EventType{aiprovider.EventAudioOut, aiprovider.EventUsage, aiprovider.EventToolCall, aiprovider.EventUsage}
	for i := range want {
		if types[i] != want[i] {
			t.Fatalf("events = %v, want %v", types, want)
		}
	}

	ctx := context.Background()
	_ = s.SendAudio(ctx, []byte{9})
	_ = s.SendText(ctx, "hi")
	_ = s.SendToolResults(ctx, []aiprovider.ToolResult{{ID: "c1"}})

	if a, tx, r := live.sent(); a != 1 || tx != 1 || r != 1 {
		t.Fatalf("the provider got audio=%d text=%d results=%d, want 1 each", a, tx, r)
	}

	if len(l.all()) != 0 {
		t.Fatal("the spend is recorded when the session ends")
	}

	_ = s.Close()

	recs := l.all()
	if len(recs) != 1 {
		t.Fatalf("records = %d, want 1", len(recs))
	}

	r := recs[0]
	if r.ID != s.ID() || r.Kind != hub.KindVoice || !r.Streamed || r.Outcome != hub.OutcomeOK || r.Voice == nil ||
		r.Voice.PromptTokens != 15 || r.Voice.ResponseTokens != 6 || r.Voice.AudioInMs != 1000 || r.Voice.AudioOutMs != 700 {
		t.Fatalf("record = %+v voice = %+v", r, r.Voice)
	}
}

func TestVoiceSession_cleanEndFromTheProviderIsEOFAndOneOKRecord(t *testing.T) {
	live := newFakeLive()
	h, l := newHub(t, vendor{realtime: &liveClient{sess: live}})
	s := openVoice(t, h)

	close(live.events)

	if _, err := s.Recv(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("Recv = %v, want io.EOF", err)
	}

	if len(h.Sessions()) != 0 || live.closed.Load() == 0 {
		t.Fatalf("open = %d, provider closed = %d", len(h.Sessions()), live.closed.Load())
	}

	recs := l.all()
	if len(recs) != 1 || recs[0].Outcome != hub.OutcomeOK || recs[0].Voice != nil {
		t.Fatalf("a session that reported no usage records none: %+v", recs)
	}
}

func TestVoiceSession_providerFailureEndsItAndRecordsEarlierSpend(t *testing.T) {
	boom := errors.New("websocket reset")
	live := newFakeLive()
	h, l := newHub(t, vendor{realtime: &liveClient{sess: live}})
	s := openVoice(t, h)

	live.push(usageEvent(rtUsage(10, 1, 0, 0)))
	live.events <- liveItem{err: boom}

	if _, err := s.Recv(context.Background()); err != nil {
		t.Fatalf("first Recv: %v", err)
	}

	if _, err := s.Recv(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("second Recv = %v, want the provider error", err)
	}

	recs := l.all()
	if len(recs) != 1 || recs[0].Outcome != hub.OutcomeError || recs[0].Voice == nil || recs[0].Voice.PromptTokens != 10 {
		t.Fatalf("records = %+v", recs)
	}
}

func TestVoiceSession_openFailureIsRecordedAndLeavesNothingOpen(t *testing.T) {
	boom := errors.New("bad key")
	h, l := newHub(t, vendor{realtime: &liveClient{openErr: boom}})

	if _, err := h.OpenVoice(context.Background(), "voice", aiprovider.RealtimeConfig{}); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}

	if len(h.Sessions()) != 0 {
		t.Fatalf("a session that never opened must not be listed: %+v", h.Sessions())
	}

	if recs := l.all(); len(recs) != 1 || recs[0].Outcome != hub.OutcomeError {
		t.Fatalf("records = %+v", recs)
	}
}

func TestVoiceSession_everyCallAfterCloseIsRejected(t *testing.T) {
	h, l := newHub(t, vendor{realtime: &liveClient{sess: newFakeLive()}})
	s := openVoice(t, h)

	_ = s.Close()
	_ = s.Close()

	ctx := context.Background()
	if _, err := s.Recv(ctx); !errors.Is(err, hub.ErrClosed) {
		t.Fatalf("Recv: %v", err)
	}

	for name, err := range map[string]error{
		"SendAudio":       s.SendAudio(ctx, []byte{1}),
		"SendText":        s.SendText(ctx, "x"),
		"SendToolResults": s.SendToolResults(ctx, nil),
	} {
		if !errors.Is(err, hub.ErrClosed) {
			t.Fatalf("%s after Close: %v", name, err)
		}
	}

	if len(l.all()) != 1 {
		t.Fatalf("records = %d, want 1", len(l.all()))
	}
}

func TestVoiceSession_idleIsClosedWithAnErrorRecordButAudioKeepsItAlive(t *testing.T) {
	h, l := newHub(t, vendor{realtime: &liveClient{sess: newFakeLive()}}, hub.WithIdleTimeout(150*time.Millisecond))
	busy := openVoice(t, h)

	for range 4 {
		time.Sleep(60 * time.Millisecond)

		if err := busy.SendAudio(context.Background(), []byte{1}); err != nil {
			t.Fatalf("a session that is used must not time out: %v", err)
		}
	}

	eventually(t, "the idle timeout", func() bool { return len(h.Sessions()) == 0 })
	eventually(t, "the record", func() bool { return len(l.all()) == 1 })

	if r := l.all()[0]; r.Outcome != hub.OutcomeError || r.Err == "" {
		t.Fatalf("record = %+v", r)
	}
}

func TestVoiceSession_droppedConnectionClosesAndRecordsIt(t *testing.T) {
	live := newFakeLive()
	h, l := newHub(t, vendor{realtime: &liveClient{sess: live}})
	ctx, drop := context.WithCancel(context.Background())

	if _, err := h.OpenVoice(ctx, "voice", aiprovider.RealtimeConfig{}); err != nil {
		t.Fatalf("OpenVoice: %v", err)
	}

	drop()

	eventually(t, "the session to close", func() bool { return len(h.Sessions()) == 0 })
	eventually(t, "the record", func() bool { return len(l.all()) == 1 })

	if l.all()[0].Outcome != hub.OutcomeOK || live.closed.Load() == 0 {
		t.Fatalf("record = %+v, provider closed = %d", l.all()[0], live.closed.Load())
	}
}

func TestSessions_chatAndVoiceShareTheListAndTheCap(t *testing.T) {
	h, l := newHub(t, vendor{llm: &sequenceLLM{}, realtime: &liveClient{sess: newFakeLive()}}, hub.WithMaxSessions(2))

	chat := openChat(t, h, hub.ChatOptions{})
	voice := openVoice(t, h)

	kinds := map[hub.Kind]string{}
	for _, i := range h.Sessions() {
		kinds[i.Kind] = i.State
	}

	if kinds[hub.KindChat] != "idle" || kinds[hub.KindVoice] != "live" {
		t.Fatalf("sessions = %+v", h.Sessions())
	}

	if _, err := h.OpenVoice(context.Background(), "voice", aiprovider.RealtimeConfig{}); !errors.Is(err, hub.ErrTooManySessions) {
		t.Fatalf("err = %v, want ErrTooManySessions", err)
	}

	if len(l.all()) != 0 {
		t.Fatalf("a refused open is not a call: %+v", l.all())
	}

	_, _ = chat, voice
}

func TestVoiceSession_sendingWhileAnotherGoroutineReceivesIsSafe(t *testing.T) {
	live := newFakeLive()
	h, l := newHub(t, vendor{realtime: &liveClient{sess: live}})
	s := openVoice(t, h)

	ended := make(chan error, 1)

	go func() {
		for {
			if _, err := s.Recv(context.Background()); err != nil {
				ended <- err

				return
			}
		}
	}()

	for range 200 {
		live.push(aiprovider.Event{Type: aiprovider.EventAudioOut, Audio: []byte{1}})

		if err := s.SendAudio(context.Background(), []byte{2}); err != nil {
			t.Fatalf("SendAudio: %v", err)
		}
	}

	_ = s.Close()

	if err := <-ended; !errors.Is(err, hub.ErrClosed) {
		t.Fatalf("reader ended with %v, want ErrClosed", err)
	}

	if len(l.all()) != 1 {
		t.Fatalf("records = %d, want 1", len(l.all()))
	}
}

func TestHub_chatSessionDoesNotFindAVoiceSession(t *testing.T) {
	h, _ := newHub(t, vendor{realtime: &liveClient{sess: newFakeLive()}})
	s := openVoice(t, h)

	if got, ok := h.ChatSession(s.ID()); ok || got != nil {
		t.Fatalf("a voice session is not a chat session: %v, %v", got, ok)
	}
}
