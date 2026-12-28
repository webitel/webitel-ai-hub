package session

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/service"
)

// talker is a model that never stops speaking.
type talker struct{ aiprovider.RealtimeSession }

func (talker) Recv(ctx context.Context) (aiprovider.Event, error) {
	select {
	case <-ctx.Done():
		return aiprovider.Event{}, ctx.Err()
	case <-time.After(time.Second):
		return aiprovider.Event{Type: aiprovider.EventAudioOut, Audio: make([]byte, 2)}, nil
	}
}

func (talker) Close() error { return nil }

// serveFor runs a session on a fake clock and returns how long it lasted. A nil
// limit means that no audio stream comes. finished is how the call of the provider
// ended, by its error.
func serveFor(t *testing.T, limit *time.Duration) (lasted time.Duration, finished []error, err error) {
	t.Helper()

	synctest.Test(t, func(t *testing.T) {
		tel, telErr := newTelemetry()
		if telErr != nil {
			t.Fatal(telErr)
		}

		voice := &Service{telemetry: tel, log: slog.New(slog.DiscardHandler)}
		session := &Session{
			service: voice, attached: make(chan attachment, 1), hangup: make(chan struct{}),
			meter: aiprovider.NewMediaMeter(InputRateHz, outputRateHz), out: newQueue(),
		}
		session.ctx, session.cancel = context.WithCancel(t.Context())

		if limit != nil {
			session.attached <- attachment{live: &service.RealtimeCall{
				Context: session.ctx, Session: talker{}, Limit: *limit,
				Finish: func(_ aiprovider.Usage, _ *string, err error) { finished = append(finished, err) },
			}}
		}

		started := time.Now()
		err = session.Serve(nil, nil)
		lasted = time.Since(started)
	})

	return lasted, finished, err
}

func TestVoiceSessionWithoutAudioEnds(t *testing.T) {
	lasted, _, err := serveFor(t, nil)
	if lasted != attachTimeout || errors.ID(err) != "ai_hub.session.audio_timeout" {
		t.Errorf("ended after %s with %v", lasted, err)
	}
}

// The limit of the profile ends the session, but not in the middle of a speech
// that ends in time.
func TestVoiceSessionLimit(t *testing.T) {
	limit := 2 * time.Minute

	lasted, finished, err := serveFor(t, &limit)
	if err != nil || lasted != limit+finishTimeout {
		t.Errorf("ended after %s with %v", lasted, err)
	}

	if len(finished) != 1 || finished[0] != nil {
		t.Errorf("the call finished with %v, want once and without an error", finished)
	}
}

func TestVoiceQueue(t *testing.T) {
	t.Parallel()

	pcm := bytes.Repeat([]byte{1, 2}, chunk)
	q := newQueue()
	q.play(pcm)
	q.close()

	var got []byte

	for {
		item, ok := q.next(t.Context())
		if !ok {
			break
		}

		if len(item.Audio) > chunk {
			t.Errorf("a chunk has %d bytes", len(item.Audio))
		}

		got = append(got, item.Audio...)
	}

	if !bytes.Equal(got, pcm) {
		t.Errorf("got %d bytes, want %d", len(got), len(pcm))
	}

	q.play(pcm)
	q.silence()

	if item, _ := q.next(t.Context()); !item.StopTalk || len(q.items) != 0 {
		t.Error("the speech was not dropped")
	}
}

func TestDialogIsBounded(t *testing.T) {
	t.Parallel()

	const limit = 1000

	d := &dialog{limit: limit}
	for range 3 {
		d.add(dialogEntry{Role: "user", Text: string(make([]byte, limit/10))})
	}

	if d.text(); !d.full || len(*d.text()) > limit+100 || !strings.HasSuffix(*d.text(), `,{"event":"truncated"}]`) {
		t.Errorf("%d bytes, full = %v", len(*d.text()), d.full)
	}
}

// The model sends ten seconds of speech at once. The person has to hear them before
// the silence begins, unless the speech was interrupted.
func TestSilenceBeginsWhenTheSpeechIsHeard(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name  string
		event aiprovider.EventType // after the speech
		want  time.Duration
	}{
		{"heard to the end", aiprovider.EventUnspecified, 15 * time.Second},
		{"interrupted", aiprovider.EventInterrupted, 5 * time.Second},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				var fired time.Duration

				started := time.Now()
				r := &run{
					Session: &Session{
						meter: aiprovider.NewMediaMeter(InputRateHz, outputRateHz), out: newQueue(),
					},
					send: func(Event) error {
						fired = time.Since(started)

						return nil
					},
					untold: newUntoldResults(),
					timers: newSilenceTimers([]Timer{{Name: "silence", After: 5 * time.Second}}),
				}

				second := make([]byte, 2*outputRateHz)
				for range 10 {
					if err := r.event(aiprovider.Event{Type: aiprovider.EventAudioOut, Audio: second}); err != nil {
						t.Fatal(err)
					}
				}

				for _, typ := range []aiprovider.EventType{tt.event, aiprovider.EventTurnComplete} {
					if err := r.event(aiprovider.Event{Type: typ}); err != nil {
						t.Fatal(err)
					}
				}

				if err := r.fire(<-r.timers.clock.C); err != nil {
					t.Fatal(err)
				}

				if fired != tt.want {
					t.Errorf("fired after %s, want %s", fired, tt.want)
				}
			})
		})
	}
}
