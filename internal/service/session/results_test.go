package session

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/service"
)

// quiet is a model that says only what a test makes it say.
type quiet struct {
	aiprovider.RealtimeSession

	events  chan aiprovider.Event
	started time.Time
	got     []delivery
}

// delivery is a result that the model gets, as text or as the answer to its call.
type delivery struct {
	at   time.Duration
	text bool
	when aiprovider.ToolScheduling
}

func (q *quiet) Recv(ctx context.Context) (aiprovider.Event, error) {
	select {
	case <-ctx.Done():
		return aiprovider.Event{}, ctx.Err()
	case event := <-q.events:
		return event, nil
	}
}

func (q *quiet) SendText(_ context.Context, text string) error {
	if text != `{"function":"check","result":{"ok":true}}` {
		return errors.New(text)
	}

	q.got = append(q.got, delivery{at: time.Since(q.started), text: true})

	return nil
}

func (q *quiet) SendToolResults(_ context.Context, results []aiprovider.ToolResult) error {
	q.got = append(q.got, delivery{at: time.Since(q.started), when: results[0].Scheduling})

	return nil
}

func (*quiet) Close() error { return nil }

// step is something that happens at a moment of the conversation. The background
// function is called at the start, and its result comes after a second.
type step struct {
	at    time.Duration
	event aiprovider.Event
}

func TestBackgroundResultIsTold(t *testing.T) {
	t.Parallel()

	var (
		speech   = aiprovider.Event{Type: aiprovider.EventAudioOut, Audio: make([]byte, 2)}
		turn     = aiprovider.Event{Type: aiprovider.EventTurnComplete}
		cut      = aiprovider.Event{Type: aiprovider.EventInterrupted}
		question = aiprovider.Event{Type: aiprovider.EventTranscriptPartial, Role: aiprovider.RoleUser, Text: "and?"}
	)

	const (
		s    = time.Second
		idle = aiprovider.ToolSchedulingWhenIdle
		cuts = aiprovider.ToolSchedulingInterrupt
	)

	for _, tt := range []struct {
		name  string
		when  aiprovider.ToolScheduling
		steps []step
		got   []delivery
		// silence is when the timer of 10 s for a silent person fires.
		silence time.Duration
	}{
		{
			name: "at once in a pause", when: idle,
			steps: []step{{0, turn}, {2 * s, speech}, {3 * s, turn}},
			got:   []delivery{{at: s, when: idle}}, silence: 13 * s,
		},
		{
			name:  "after the speech",
			steps: []step{{0, speech}, {4 * s, turn}, {5 * s, speech}, {6 * s, turn}},
			got:   []delivery{{at: 4 * s}}, silence: 16 * s,
		},
		{
			name: "after the answer to another question", when: idle,
			steps: []step{{0, turn}, {s / 2, question}, {3 * s, speech}, {4 * s, turn}, {5 * s, speech}, {6 * s, turn}},
			got:   []delivery{{at: 4 * s, when: idle}}, silence: 16 * s,
		},
		{
			name: "the person interrupts the speech", when: idle,
			steps: []step{{0, speech}, {2 * s, cut}, {2 * s, turn}, {4 * s, speech}, {5 * s, turn}, {6 * s, speech}, {7 * s, turn}},
			got:   []delivery{{at: 5 * s, when: idle}}, silence: 17 * s,
		},
		{
			name: "the person asks something else just after the result", when: idle,
			steps: []step{{0, turn}, {2 * s, question}, {3 * s, speech}, {4 * s, turn}, {5 * s, speech}, {6 * s, turn}},
			got:   []delivery{{at: s, when: idle}, {at: 4 * s, text: true}}, silence: 16 * s,
		},
		{
			name: "again if the model says nothing", when: idle,
			steps: []step{{0, turn}, {8 * s, speech}, {9 * s, turn}},
			got:   []delivery{{at: s, when: idle}, {at: s + pause, text: true}}, silence: 19 * s,
		},
		{
			name: "not forever", when: idle, steps: []step{{0, turn}},
			got: []delivery{{at: s, when: idle}, {at: s + pause, text: true}}, silence: 11*s + 2*pause,
		},
		{
			name: "an interrupting result", when: cuts,
			steps: []step{{0, speech}, {2 * s, speech}, {3 * s, turn}},
			got:   []delivery{{at: s, when: cuts}}, silence: 13 * s,
		},
		{
			name: "an interrupting result without words", when: cuts,
			steps: []step{{0, turn}, {7 * s, speech}, {8 * s, turn}},
			got:   []delivery{{at: s, when: cuts}, {at: s + pause, text: true}}, silence: 18 * s,
		},
		{
			name: "a silent result", when: aiprovider.ToolSchedulingSilent, steps: []step{{0, turn}},
			got: []delivery{{at: s, when: aiprovider.ToolSchedulingSilent}}, silence: 11 * s,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				q := &quiet{events: make(chan aiprovider.Event), started: time.Now()}

				silence := backgroundConversation(t, q, tt.when, tt.steps)

				if !slices.Equal(q.got, tt.got) {
					t.Errorf("the model got %+v, want %+v", q.got, tt.got)
				}

				// The speech itself takes no time, up to a fraction of a millisecond.
				if silence.Round(time.Millisecond) != tt.silence {
					t.Errorf("the silence was noticed at %s, want %s", silence, tt.silence)
				}
			})
		})
	}
}

// backgroundConversation runs until the timer fires and returns when it did.
func backgroundConversation(
	t *testing.T, q *quiet, when aiprovider.ToolScheduling, steps []step,
) (silence time.Duration) {
	t.Helper()

	commands := make(chan Command, 1)
	session := &Session{
		service: &Service{log: slog.New(slog.DiscardHandler)},
		setup: Setup{
			Tools:  []aiprovider.Tool{{Name: "check", Background: true}},
			Timers: []Timer{{Name: "silence", After: 10 * time.Second}},
		},
		attached: make(chan attachment, 1), hangup: make(chan struct{}),
		meter: aiprovider.NewMediaMeter(InputRateHz, outputRateHz), out: newQueue(),
	}

	finish := serveLive(t, session, q, commands, func(event Event) error {
		if event.Timeout != nil && silence == 0 {
			silence = time.Since(q.started)
		}

		return nil
	})

	q.events <- aiprovider.Event{
		Type: aiprovider.EventToolCall, ToolCall: &aiprovider.ToolCall{ID: "c1", Name: "check"},
	}

	go func() {
		time.Sleep(time.Second)

		commands <- Command{Tool: &ToolReply{Result: aiprovider.ToolResult{ID: "c1", Output: []byte(`{"ok":true}`), Scheduling: when}}}
	}()

	for _, s := range steps {
		time.Sleep(s.at - time.Since(q.started))

		q.events <- s.event
	}

	time.Sleep(time.Minute)
	finish()

	return silence
}

// serveLive runs a session with an open provider. The returned function hangs up.
func serveLive(
	t *testing.T, s *Session, live aiprovider.RealtimeSession, commands <-chan Command, send func(Event) error,
) (finish func()) {
	t.Helper()

	tel, err := newTelemetry()
	if err != nil {
		t.Fatal(err)
	}

	s.service.telemetry = tel
	s.ctx, s.cancel = context.WithCancel(t.Context())

	s.attached <- attachment{live: &service.RealtimeCall{
		Context: s.ctx, Session: live, Finish: func(aiprovider.Usage, *string, error) {},
	}}

	served := make(chan error, 1)

	go func() { served <- s.Serve(commands, send) }()

	return func() {
		close(s.hangup)

		if err := <-served; err != nil {
			t.Error(err)
		}
	}
}
