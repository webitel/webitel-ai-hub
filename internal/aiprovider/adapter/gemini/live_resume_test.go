package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// liveServers hands out one prepared connection per Connect.
type liveServers struct {
	conns   []*fakeLive
	handles []string
	slow    time.Duration // of every connection but the first
}

func (s *liveServers) Connect(ctx context.Context, model string, cfg *genai.LiveConnectConfig) (liveConn, error) {
	n := len(s.handles)
	s.handles = append(s.handles, cfg.SessionResumption.Handle)

	if n > 0 && s.slow > 0 {
		select {
		case <-ctx.Done():
			return nil, aiprovider.MapTransport(ctx.Err())
		case <-time.After(s.slow):
		}
	}

	if n >= len(s.conns) {
		return nil, aiprovider.Failed(errors.New("no server"))
	}

	return s.conns[n].Connect(ctx, model, cfg)
}

func openResuming(t *testing.T, servers *liveServers) aiprovider.RealtimeSession {
	t.Helper()

	c := newClient(aiprovider.TierConsumer, &fakeModels{})
	c.sdk.live = resumingDialer{servers}

	s, err := c.Open(t.Context(), aiprovider.RealtimeConfig{})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = s.Close() })

	return s
}

func servers(n int) *liveServers {
	s := &liveServers{}
	for range n {
		s.conns = append(s.conns, newFakeLive())
	}

	return s
}

func (f *fakeLive) says(messages ...*genai.LiveServerMessage) {
	for _, m := range messages {
		f.incoming <- m
	}
}

// breaks ends the connection as a network failure does.
func (f *fakeLive) breaks() {
	f.recvErr = aiprovider.Failed(errors.New("reset"))
	f.end()
}

// heard is what reached the server: audio and text as they are, results by id.
func (f *fakeLive) heard() string {
	f.mu.Lock()
	defer f.mu.Unlock()

	var out []string

	for _, in := range f.rtInputs {
		if in.Audio != nil {
			out = append(out, string(in.Audio.Data))
		} else {
			out = append(out, in.Text)
		}
	}

	for _, in := range f.tools {
		for _, r := range in.FunctionResponses {
			out = append(out, "result "+r.ID)
		}
	}

	return strings.Join(out, " ")
}

func handle(name string) *genai.LiveServerMessage {
	return &genai.LiveServerMessage{SessionResumptionUpdate: &genai.LiveServerSessionResumptionUpdate{
		NewHandle: name, Resumable: name != "",
	}}
}

func goAway() *genai.LiveServerMessage {
	return &genai.LiveServerMessage{GoAway: &genai.LiveServerGoAway{TimeLeft: 50 * time.Second}}
}

func spoken(text string) *genai.LiveServerMessage {
	return &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{
		ModelTurn: &genai.Content{Parts: []*genai.Part{{InlineData: &genai.Blob{Data: []byte(text)}}}},
	}}
}

func asked(text string) *genai.LiveServerMessage {
	return &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{
		InputTranscription: &genai.Transcription{Text: text},
	}}
}

func turnComplete() *genai.LiveServerMessage {
	return &genai.LiveServerMessage{ServerContent: &genai.LiveServerContent{TurnComplete: true}}
}

func calls(id string) *genai.LiveServerMessage {
	return &genai.LiveServerMessage{ToolCall: &genai.LiveServerToolCall{FunctionCalls: []*genai.FunctionCall{
		{ID: id, Name: "create_ticket", Args: map[string]any{"days": 1}},
	}}}
}

func say(t *testing.T, s aiprovider.RealtimeSession, audio string) {
	t.Helper()

	if err := s.SendAudio(t.Context(), []byte(audio)); err != nil {
		t.Fatal(err)
	}
}

func answer(t *testing.T, s aiprovider.RealtimeSession, id string) {
	t.Helper()

	if err := s.SendToolResults(t.Context(), []aiprovider.ToolResult{{ID: id, Name: "create_ticket", Output: []byte(`{"number":7}`)}}); err != nil {
		t.Fatal(err)
	}
}

func wantEvents(t *testing.T, s aiprovider.RealtimeSession, want ...aiprovider.EventType) {
	t.Helper()

	for i, w := range want {
		if ev := recv(t, s); ev.Type != w {
			t.Fatalf("event %d = %v, want %v", i, ev.Type, w)
		}
	}
}

func TestResume_ReplacesTheConnectionBeforeItIsClosed(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		live := servers(2)
		s := openResuming(t, live)
		first, second := live.conns[0], live.conns[1]

		first.says(handle("h1"), spoken("a"), goAway())
		wantEvents(t, s, aiprovider.EventAudioOut)
		synctest.Wait()

		if len(live.handles) != 1 {
			t.Fatal("the connection was replaced while the model spoke")
		}

		first.says(turnComplete(), handle("h2"))
		wantEvents(t, s, aiprovider.EventTurnComplete, aiprovider.EventReconnected)
		synctest.Wait()

		if want := []string{"", "h2"}; !slices.Equal(live.handles, want) {
			t.Errorf("handles = %q, want %q", live.handles, want)
		}

		if !first.closed {
			t.Error("the old connection is still open")
		}

		say(t, s, "x")
		second.says(spoken("b"))
		wantEvents(t, s, aiprovider.EventAudioOut)

		if got := second.heard(); got != "x" {
			t.Errorf("the new connection heard %q", got)
		}
	})
}

// The audio that comes during the replacement, and what the handle does not cover,
// reaches the new connection in order.
func TestResume_RepeatsWhatWasNotHeard(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		live := servers(2)
		live.slow = time.Second
		s := openResuming(t, live)

		say(t, s, "old")
		live.conns[0].says(handle("h1"))
		synctest.Wait()
		say(t, s, "one")
		live.conns[0].breaks()
		synctest.Wait()
		say(t, s, "two") // nobody is connected
		wantEvents(t, s, aiprovider.EventReconnected)
		say(t, s, "three")

		if got := live.conns[1].heard(); got != "one two three" {
			t.Errorf("the new connection heard %q", got)
		}
	})
}

func TestResume_AnsweredPhraseIsNotRepeated(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		live := servers(2)
		s := openResuming(t, live)

		live.conns[0].says(handle("h1"))
		synctest.Wait()
		say(t, s, "question")
		live.conns[0].says(spoken("a"), turnComplete(), handle(""))
		synctest.Wait()
		say(t, s, "next")
		live.conns[0].says(asked("ne"), asked("xt"))
		live.conns[0].breaks()
		wantEvents(t, s, aiprovider.EventAudioOut, aiprovider.EventTurnComplete,
			aiprovider.EventTranscriptPartial, aiprovider.EventTranscriptPartial)

		if ev := recv(t, s); ev.Type != aiprovider.EventReconnected || ev.Text != "next" {
			t.Errorf("event = %+v, want the transcript that comes again", ev)
		}

		if got := live.conns[1].heard(); got != "next" {
			t.Errorf("the new connection heard %q", got)
		}
	})
}

func TestResume_CutSpeechStartsAnew(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		live := servers(2)
		s := openResuming(t, live)

		live.conns[0].says(handle("h1"))
		synctest.Wait()
		say(t, s, "question")
		live.conns[0].says(spoken("a"))
		synctest.Wait()
		live.conns[0].breaks()
		wantEvents(t, s, aiprovider.EventAudioOut, aiprovider.EventReconnected, aiprovider.EventInterrupted)

		if got := live.conns[1].heard(); got != "question" {
			t.Errorf("the new connection heard %q", got)
		}
	})
}

// The restored session has not seen the call, so the result goes as text, whether
// it was sent before the break or after it.
func TestResume_FunctionsAreNotCalledTwice(t *testing.T) {
	t.Parallel()

	for _, before := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			live := servers(2)
			s := openResuming(t, live)

			live.conns[0].says(handle("h1"))
			synctest.Wait()
			say(t, s, "PHRASE")
			live.conns[0].says(calls("c1"), handle(""))
			wantEvents(t, s, aiprovider.EventToolCall)
			synctest.Wait()

			if before {
				answer(t, s, "c1")
			}

			live.conns[0].breaks()
			wantEvents(t, s, aiprovider.EventReconnected)

			if !before {
				answer(t, s, "c1")
			}

			got := live.conns[1].heard()
			if strings.Contains(got, "PHRASE") || strings.Contains(got, "result c1") ||
				!strings.Contains(got, `{"function":"create_ticket","arguments":{"days":1},"result":{"number":7}}`) {
				t.Errorf("answered before the break: %v, the new connection heard %q", before, got)
			}

			// Once the model has used the result, a call of the new connection is as usual.
			live.conns[1].says(turnComplete(), calls("c2"))
			wantEvents(t, s, aiprovider.EventTurnComplete, aiprovider.EventToolCall)
			answer(t, s, "c2")

			if got := live.conns[1].heard(); !strings.HasSuffix(got, "result c2") {
				t.Errorf("the new connection heard %q", got)
			}
		})
	}
}

func TestResume_Fails(t *testing.T) {
	t.Parallel()

	refused := newFakeLive()
	refused.connErr = aiprovider.InvalidRequest(errors.New("bad handle"))

	tests := map[string]struct {
		live  *liveServers
		play  func(f *fakeLive)
		want  error
		dials int
	}{
		"no handle yet": {servers(2), func(f *fakeLive) { f.breaks() }, aiprovider.ErrFailed, 1},
		"no server": {servers(1), func(f *fakeLive) {
			f.says(handle("h1"))
			f.breaks()
		}, aiprovider.ErrFailed, 1 + liveResumeAttempts},
		"the handle is refused": {&liveServers{conns: []*fakeLive{newFakeLive(), refused}}, func(f *fakeLive) {
			f.says(handle("h1"))
			f.breaks()
		}, aiprovider.ErrFailed, 2},
		"the quota is over": {servers(2), func(f *fakeLive) {
			f.says(handle("h1"))
			f.recvErr = aiprovider.ErrQuotaExceeded
			f.end()
		}, aiprovider.ErrQuotaExceeded, 1},
		"the server ends the session": {servers(2), func(f *fakeLive) {
			f.says(handle("h1"))
			f.end()
		}, io.EOF, 1},
		"a warning, but no handle": {servers(2), func(f *fakeLive) {
			f.says(goAway())
			f.end()
		}, aiprovider.ErrFailed, 1},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				for i := range tt.live.conns { // channels belong to the bubble
					tt.live.conns[i].incoming = make(chan *genai.LiveServerMessage, 16)
				}

				s := openResuming(t, tt.live)
				tt.play(tt.live.conns[0])

				if _, err := s.Recv(t.Context()); !errors.Is(err, tt.want) {
					t.Errorf("err = %v, want %v", err, tt.want)
				}

				if len(tt.live.handles) != tt.dials {
					t.Errorf("%d connections, want %d", len(tt.live.handles), tt.dials)
				}
			})
		})
	}
}

// Connections that break at once must not be opened forever, while a long session
// may have any number of them.
func TestResume_GivesUpOnShortConnections(t *testing.T) {
	t.Parallel()

	for _, life := range []time.Duration{time.Second, 10 * time.Minute} {
		synctest.Test(t, func(t *testing.T) {
			live := servers(8)
			s := openResuming(t, live)

			live.conns[0].says(handle("h1"))

			var err error

			resumed := 0
			for ; resumed < 7 && err == nil; resumed++ {
				time.Sleep(life)
				live.conns[resumed].breaks()

				_, err = s.Recv(t.Context())
			}

			if long := life >= liveShortLife; long != (err == nil) {
				t.Errorf("connections of %v: err = %v after %d", life, err, resumed)
			}
		})
	}
}

func TestResume_CloseStopsTheReplacement(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		live := servers(2)
		live.slow = time.Hour
		s := openResuming(t, live)

		live.conns[0].says(handle("h1"))
		live.conns[0].breaks()
		synctest.Wait()

		if err := s.Close(); err != nil {
			t.Fatal(err)
		}

		if _, err := s.Recv(t.Context()); !errors.Is(err, io.EOF) {
			t.Errorf("err = %v", err)
		}

		if err := s.SendText(t.Context(), "x"); !errors.Is(err, aiprovider.ErrFailed) {
			t.Errorf("send after close: %v", err)
		}
	})
}

func TestResume_KeepsTheLatestAudioOnly(t *testing.T) {
	t.Parallel()

	second := make([]byte, defaultLiveInRateHz*liveSampleBytes)
	state := liveState{handle: "h"}

	state.outgoing(liveMessage{RealtimeInput: &genai.LiveRealtimeInput{Text: "text"}})

	for range liveHistorySeconds + 5 {
		state.outgoing(liveMessage{RealtimeInput: &genai.LiveRealtimeInput{Audio: &genai.Blob{Data: second}}})
	}

	if got := len(state.sent); got != liveHistorySeconds+1 || state.sent[0].RealtimeInput.Text != "text" {
		t.Errorf("%d messages are kept", got)
	}
}

func TestCompression(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		``:                        `{"slidingWindow":{}}`,
		`{}`:                      `null`,
		`{"triggerTokens":"900"}`: `{"triggerTokens":"900","slidingWindow":{}}`,
		`{"triggerTokens":"900","slidingWindow":{"targetTokens":"5"}}`: `{"triggerTokens":"900","slidingWindow":{"targetTokens":"5"}}`,
	}

	for options, want := range tests {
		ep := aiprovider.Endpoint{ModelName: "gemini-x"}
		if options != "" {
			ep.ProviderOptions = []byte(`{"gemini":{"contextWindowCompression":` + options + `}}`)
		}

		cfg, err := (&client{ep: ep}).liveConfig()
		if err != nil {
			t.Fatal(err)
		}

		got, err := json.Marshal(cfg.ContextWindowCompression)
		if err != nil {
			t.Fatal(err)
		}

		if string(got) != want {
			t.Errorf("%s: compression = %s, want %s", options, got, want)
		}

		if cfg.SessionResumption == nil {
			t.Error("the session does not ask for its handle")
		}
	}
}

// The restored model asks for the same function again. The caller does not learn about
// it, and the new call gets the result of the first one, whenever that comes.
func TestResume_RepeatedCallGetsTheFirstResult(t *testing.T) {
	t.Parallel()

	const asText = `{"function":"create_ticket","arguments":{"days":1},"result":{"number":7}}`

	for name, tt := range map[string]struct {
		when aiprovider.ToolScheduling
		// repeats are the connections that break after the call is made again.
		repeats int
		before  bool // the result comes before the call is made again
		want    string
	}{
		"the result comes later":            {repeats: 0, want: "result c1x"},
		"the call is lost twice":            {repeats: 1, want: "result c1xx"},
		"the result is known":               {before: true, want: asText + " result c1x"},
		"a silent result is not told aloud": {before: true, when: aiprovider.ToolSchedulingSilent, want: "result c1x"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				live := servers(tt.repeats + 2)
				s := openResuming(t, live)

				live.conns[0].says(handle("h1"), calls("c1"))
				wantEvents(t, s, aiprovider.EventToolCall)

				reply := func() {
					if err := s.SendToolResults(t.Context(), []aiprovider.ToolResult{{
						ID: "c1", Name: "create_ticket", Output: []byte(`{"number":7}`), Scheduling: tt.when,
					}}); err != nil {
						t.Fatal(err)
					}
				}

				id := "c1"

				for _, conn := range live.conns[1:] {
					live.conns[len(live.handles)-1].breaks()
					wantEvents(t, s, aiprovider.EventReconnected)

					if tt.before {
						reply()
					}

					id += "x"
					conn.says(calls(id), spoken("so"), turnComplete())
					wantEvents(t, s, aiprovider.EventAudioOut, aiprovider.EventTurnComplete) // and no call before them
				}

				if !tt.before {
					reply()
				}

				if got := live.conns[tt.repeats+1].heard(); got != tt.want {
					t.Errorf("the last connection heard %q, want %q", got, tt.want)
				}
			})
		})
	}
}

// The person asks for the same thing once more: the stored result is old, and the
// function has to run again.
func TestResume_NewRequestRunsTheFunction(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		when  aiprovider.ToolScheduling
		first []*genai.LiveServerMessage // from the restored session, before the request
		wait  time.Duration
	}{
		"after the turn of the model":  {first: []*genai.LiveServerMessage{spoken("so"), turnComplete()}},
		"after a repeated call":        {first: []*genai.LiveServerMessage{calls("again"), spoken("so")}},
		"after a silent result":        {when: aiprovider.ToolSchedulingSilent, wait: liveRepeatWait + time.Second},
		"after a silent repeated call": {when: aiprovider.ToolSchedulingSilent, first: []*genai.LiveServerMessage{calls("again")}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				live := servers(2)
				s := openResuming(t, live)

				live.conns[0].says(handle("h1"), calls("c1"))
				wantEvents(t, s, aiprovider.EventToolCall)
				live.conns[0].breaks()
				wantEvents(t, s, aiprovider.EventReconnected)

				if err := s.SendToolResults(t.Context(), []aiprovider.ToolResult{{
					ID: "c1", Name: "create_ticket", Output: []byte(`{"number":7}`), Scheduling: tt.when,
				}}); err != nil {
					t.Fatal(err)
				}

				live.conns[1].says(tt.first...)
				time.Sleep(tt.wait)
				live.conns[1].says(calls("c2"))

				for {
					if ev := recv(t, s); ev.Type == aiprovider.EventToolCall {
						if ev.ToolCall.ID != "c2" {
							t.Errorf("call = %+v, want the new one", ev.ToolCall)
						}

						return
					}
				}
			})
		})
	}
}
