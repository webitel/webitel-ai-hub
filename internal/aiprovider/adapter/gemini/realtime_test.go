package gemini

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

type fakeLive struct {
	mu       sync.Mutex
	model    string
	cfg      *genai.LiveConnectConfig
	connErr  error
	incoming chan *genai.LiveServerMessage
	rtInputs []genai.LiveRealtimeInput
	tools    []genai.LiveToolResponseInput
	closed   bool
	recvErr  error
}

func newFakeLive() *fakeLive { return &fakeLive{incoming: make(chan *genai.LiveServerMessage, 16)} }

func (f *fakeLive) Connect(_ context.Context, model string, cfg *genai.LiveConnectConfig) (liveConn, error) {
	f.model, f.cfg = model, cfg

	if f.connErr != nil {
		return nil, f.connErr
	}

	return f, nil
}

func (f *fakeLive) SendRealtimeInput(_ context.Context, in genai.LiveRealtimeInput) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.rtInputs = append(f.rtInputs, in)

	return nil
}

func (f *fakeLive) SendToolResponse(_ context.Context, in genai.LiveToolResponseInput) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.tools = append(f.tools, in)

	return nil
}

func (f *fakeLive) Receive() (*genai.LiveServerMessage, error) {
	msg, ok := <-f.incoming
	if !ok {
		if f.recvErr != nil {
			return nil, f.recvErr
		}

		return nil, errLiveEnded
	}

	return msg, nil
}

// end closes the incoming stream once; the server ending a session and Close both use it.
func (f *fakeLive) end() {
	f.mu.Lock()
	defer f.mu.Unlock()

	if !f.closed {
		f.closed = true
		close(f.incoming)
	}
}

func (f *fakeLive) Close() error {
	f.end()

	return nil
}

func rtClient(f *fakeLive) *client {
	c := newClient(aiprovider.TierConsumer, &fakeModels{})
	c.sdk.live = f

	return c
}

func open(t *testing.T, f *fakeLive, cfg aiprovider.RealtimeConfig) aiprovider.RealtimeSession {
	t.Helper()

	s, err := rtClient(f).Open(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = s.Close() })

	return s
}

func recv(t *testing.T, s aiprovider.RealtimeSession) aiprovider.Event {
	t.Helper()

	ev, err := s.Recv(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	return ev
}

func TestOpen_ConfiguresTheLiveSession(t *testing.T) {
	t.Parallel()

	f := newFakeLive()
	open(t, f, aiprovider.RealtimeConfig{
		Instructions: "be kind",
		Tools:        []aiprovider.Tool{{Name: "lookup", Parameters: []byte(`{"type":"object"}`)}},
		StartMessage: "hello",
	})

	cfg := f.cfg
	if f.model != "gemini-x" || len(cfg.ResponseModalities) != 1 || cfg.ResponseModalities[0] != genai.ModalityAudio {
		t.Errorf("model = %q cfg = %+v", f.model, cfg)
	}

	if cfg.SystemInstruction == nil || cfg.SystemInstruction.Parts[0].Text != "be kind" {
		t.Errorf("system = %+v", cfg.SystemInstruction)
	}

	if cfg.InputAudioTranscription == nil || cfg.OutputAudioTranscription == nil {
		t.Error("transcription must be on: without it Hub gets no transcript events")
	}

	if d := cfg.Tools[0].FunctionDeclarations[0]; d.Name != "lookup" || d.Behavior != genai.BehaviorBlocking {
		t.Errorf("declaration = %+v", d)
	}

	if len(f.rtInputs) != 1 || f.rtInputs[0].Text != "hello" {
		t.Errorf("start message = %+v", f.rtInputs)
	}
}

func TestOpen_BackgroundTools(t *testing.T) {
	t.Parallel()

	tools := []aiprovider.Tool{{Name: "find"}, {Name: "report", Background: true}}

	for _, tt := range []struct {
		model string
		tools []aiprovider.Tool
		want  error
	}{
		{"gemini-4-live", tools, nil},
		{"models/gemini-3.1-flash-live-preview", tools, aiprovider.ErrInvalidRequest},
		{"gemini-3.1-flash-live-preview", tools[:1], nil},
	} {
		f := newFakeLive()
		c := rtClient(f)
		c.ep.ModelName = tt.model

		s, err := c.Open(t.Context(), aiprovider.RealtimeConfig{Tools: tt.tools})
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v, want %v", tt.model, err, tt.want)
		}

		if err != nil {
			continue
		}

		_ = s.Close()

		want := []genai.Behavior{genai.BehaviorBlocking, genai.BehaviorNonBlocking}
		for i, d := range f.cfg.Tools[0].FunctionDeclarations {
			if d.Behavior != want[i] {
				t.Errorf("%s: %s is %s", tt.model, d.Name, d.Behavior)
			}
		}
	}
}

func TestOpen_ConnectErrorIsMapped(t *testing.T) {
	t.Parallel()

	f := newFakeLive()
	f.connErr = genai.APIError{Code: 403}

	if _, err := rtClient(f).Open(t.Context(), aiprovider.RealtimeConfig{}); !errors.Is(err, aiprovider.ErrAuthFailed) {
		t.Errorf("err = %v", err)
	}
}

func TestSend_AudioTextAndToolResults(t *testing.T) {
	t.Parallel()

	f := newFakeLive()
	s := open(t, f, aiprovider.RealtimeConfig{InputRateHz: 16000})

	if err := s.SendAudio(t.Context(), []byte{1, 2, 3, 4}); err != nil {
		t.Fatal(err)
	}

	if err := s.SendText(t.Context(), "hi"); err != nil {
		t.Fatal(err)
	}

	err := s.SendToolResults(t.Context(), []aiprovider.ToolResult{{ID: "c1", Name: "lookup", Output: []byte(`{"ok":true}`), Scheduling: aiprovider.ToolSchedulingInterrupt}})
	if err != nil {
		t.Fatal(err)
	}

	if a := f.rtInputs[0].Audio; a == nil || a.MIMEType != "audio/pcm;rate=16000" || len(a.Data) != 4 {
		t.Errorf("audio = %+v", a)
	}

	if f.rtInputs[1].Text != "hi" {
		t.Errorf("text = %+v", f.rtInputs[1])
	}

	r := f.tools[0].FunctionResponses[0]
	if r.ID != "c1" || r.Name != "lookup" || r.Response["ok"] != true || r.Scheduling != "INTERRUPT" {
		t.Errorf("tool response = %+v", r)
	}

	if err := s.SendToolResults(t.Context(), nil); err != nil || len(f.tools) != 1 {
		t.Error("empty results must send nothing")
	}
}

func TestRecv_TranslatesServerMessages(t *testing.T) {
	t.Parallel()

	f := newFakeLive()
	s := open(t, f, aiprovider.RealtimeConfig{})

	f.incoming <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{
		ModelTurn:           &genai.Content{Parts: []*genai.Part{{InlineData: &genai.Blob{Data: []byte{9, 9}}}, {Text: "thinking", Thought: true}}},
		InputTranscription:  &genai.Transcription{Text: "hello", Finished: false},
		OutputTranscription: &genai.Transcription{Text: "hi there", Finished: true},
		TurnComplete:        true,
	}}

	f.incoming <- &genai.LiveServerMessage{ToolCall: &genai.LiveServerToolCall{FunctionCalls: []*genai.FunctionCall{{ID: "c1", Name: "lookup", Args: map[string]any{"q": "x"}}}}}

	f.incoming <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{Interrupted: true}}

	want := []aiprovider.EventType{
		aiprovider.EventAudioOut, aiprovider.EventTranscriptPartial, aiprovider.EventTranscriptFinal,
		aiprovider.EventTurnComplete, aiprovider.EventToolCall, aiprovider.EventInterrupted,
	}

	got := make([]aiprovider.Event, 0, len(want))

	for range want {
		got = append(got, recv(t, s))
	}

	for i, w := range want {
		if got[i].Type != w {
			t.Errorf("event %d = %v, want %v", i, got[i].Type, w)
		}
	}

	if len(got[0].Audio) != 2 || got[1].Text != "hello" || got[2].Text != "hi there" {
		t.Errorf("payloads = %+v", got[:3])
	}

	if tc := got[4].ToolCall; tc == nil || tc.ID != "c1" || tc.Name != "lookup" || string(tc.Args) != `{"q":"x"}` {
		t.Errorf("tool call = %+v", tc)
	}
}

func TestRecv_TokenUsageIsTakenAsReportedPerMessage(t *testing.T) {
	t.Parallel()

	f := newFakeLive()
	s := open(t, f, aiprovider.RealtimeConfig{})

	usage := func(prompt, resp, audioIn int32) *genai.LiveServerMessage {
		return &genai.LiveServerMessage{UsageMetadata: &genai.UsageMetadata{
			PromptTokenCount: prompt, ResponseTokenCount: resp,
			PromptTokensDetails: []*genai.ModalityTokenCount{{Modality: genai.MediaModalityAudio, TokenCount: audioIn}},
		}}
	}

	f.incoming <- usage(10, 4, 8)

	f.incoming <- usage(25, 9, 20)

	first, second := recv(t, s), recv(t, s)

	u1, ok1 := first.Usage.(aiprovider.RealtimeUsage)
	u2, ok2 := second.Usage.(aiprovider.RealtimeUsage)

	if first.Type != aiprovider.EventUsage || !ok1 || !ok2 {
		t.Fatalf("events = %+v %+v", first, second)
	}

	if u1.Tokens.PromptTokens != 10 || u1.Tokens.ResponseTokens != 4 || u1.AudioInTokens != 8 {
		t.Errorf("first = %+v", u1)
	}

	// Live bills each turn on the full context, so each report is its own
	// charge and the second must not be reduced by the first.
	if u2.Tokens.PromptTokens != 25 || u2.Tokens.ResponseTokens != 9 || u2.AudioInTokens != 20 {
		t.Errorf("second = %+v", u2)
	}
}

func TestRecv_AudioDurationIsAnIncrementOfTheMeter(t *testing.T) {
	t.Parallel()

	f := newFakeLive()
	s := open(t, f, aiprovider.RealtimeConfig{InputRateHz: 16000})

	if err := s.SendAudio(t.Context(), make([]byte, 32000)); err != nil { // 1s
		t.Fatal(err)
	}

	f.incoming <- &genai.LiveServerMessage{UsageMetadata: &genai.UsageMetadata{PromptTokenCount: 1}}

	f.incoming <- &genai.LiveServerMessage{UsageMetadata: &genai.UsageMetadata{PromptTokenCount: 1}}

	u1, _ := recv(t, s).Usage.(aiprovider.RealtimeUsage)
	u2, _ := recv(t, s).Usage.(aiprovider.RealtimeUsage)

	if u1.AudioIn != time.Second || u2.AudioIn != 0 {
		t.Errorf("audio = %v then %v, want 1s then 0", u1.AudioIn, u2.AudioIn)
	}
}

func TestRecv_EndsWithEOFOnCleanCloseAndAfterClose(t *testing.T) {
	t.Parallel()

	f := newFakeLive()
	s := open(t, f, aiprovider.RealtimeConfig{})

	f.end() // server ends the session normally

	if _, err := s.Recv(t.Context()); !errors.Is(err, io.EOF) {
		t.Errorf("server close: %v", err)
	}

	f2 := newFakeLive()
	s2 := open(t, f2, aiprovider.RealtimeConfig{})

	_ = s2.Close()

	if _, err := s2.Recv(t.Context()); !errors.Is(err, io.EOF) {
		t.Errorf("after Close: %v", err)
	}
}

func TestRecv_TransportErrorIsMappedAndCtxIsHonored(t *testing.T) {
	t.Parallel()

	f := newFakeLive()
	f.recvErr = errors.New("connection reset by peer")
	s := open(t, f, aiprovider.RealtimeConfig{})

	f.end()

	if _, err := s.Recv(t.Context()); !errors.Is(err, aiprovider.ErrFailed) {
		t.Errorf("err = %v", err)
	}

	f2 := newFakeLive()
	s2 := open(t, f2, aiprovider.RealtimeConfig{})

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := s2.Recv(ctx); err == nil {
		t.Error("canceled context must stop Recv")
	}
}

func TestRecv_TranscriptsCarryTheSpeaker(t *testing.T) {
	t.Parallel()

	f := newFakeLive()
	s := open(t, f, aiprovider.RealtimeConfig{})

	f.incoming <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{
		InputTranscription:  &genai.Transcription{Text: "добрий день", Finished: true},
		OutputTranscription: &genai.Transcription{Text: "вітаю", Finished: false},
	}}

	user, assistant := recv(t, s), recv(t, s)

	if user.Role != aiprovider.RoleUser || user.Text != "добрий день" || user.Type != aiprovider.EventTranscriptFinal {
		t.Errorf("caller event = %+v", user)
	}

	if assistant.Role != aiprovider.RoleAssistant || assistant.Text != "вітаю" || assistant.Type != aiprovider.EventTranscriptPartial {
		t.Errorf("model event = %+v", assistant)
	}
}

func TestRecv_NonTranscriptEventsHaveNoRole(t *testing.T) {
	t.Parallel()

	f := newFakeLive()
	s := open(t, f, aiprovider.RealtimeConfig{})

	f.incoming <- &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{
		ModelTurn:    &genai.Content{Parts: []*genai.Part{{InlineData: &genai.Blob{Data: []byte{1}}}}},
		TurnComplete: true,
	}}

	if ev := recv(t, s); ev.Type != aiprovider.EventAudioOut || ev.Role != "" {
		t.Errorf("audio event = %+v", ev)
	}

	if ev := recv(t, s); ev.Type != aiprovider.EventTurnComplete || ev.Role != "" {
		t.Errorf("turn event = %+v", ev)
	}
}
