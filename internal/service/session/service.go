// Package session runs the conversations of people with models.
package session

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/service"
)

const (
	// InputRateHz is the rate of the audio of the person. mod_grpc
	// resamples the call to it.
	InputRateHz = 16000
	// outputRateHz is the only rate mod_grpc plays.
	outputRateHz = 24000

	// attachTimeout bounds the wait for the audio stream of a new session.
	attachTimeout = 30 * time.Second
	// finishTimeout bounds the last words of the model.
	finishTimeout = 30 * time.Second
)

// Setup is what a voice session has besides its profile.
type Setup struct {
	Instructions string
	Tools        []aiprovider.Tool
	// StartMessage makes the model speak first.
	StartMessage string
	// Timers start when the model finishes its turn.
	Timers           []Timer
	ReturnTranscript bool
}

type Timer struct {
	Name  string
	After time.Duration
}

// Service holds the voice sessions of this instance.
type Service struct {
	calls       *service.InferenceService
	telemetry   *telemetry
	log         *slog.Logger
	maxSessions int

	mu       sync.Mutex
	sessions map[uuid.UUID]*Session
}

// NewService limits the sessions that may be open at once.
func NewService(calls *service.InferenceService, log *slog.Logger, maxSessions int) (*Service, error) {
	t, err := newTelemetry()
	if err != nil {
		return nil, err
	}

	s := &Service{calls: calls, telemetry: t, log: log, maxSessions: maxSessions, sessions: make(map[uuid.UUID]*Session)}

	return s, observeActive(s.active)
}

func (s *Service) active() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	return int64(len(s.sessions))
}

// Open creates a session. It lives as long as ctx and until Serve returns; the
// caller must run Serve or Close. The provider is called once the audio arrives.
func (s *Service) Open(ctx context.Context, call service.Call, setup Setup) (*Session, error) {
	// The id admits to the session, so it has to be random.
	id, err := uuid.NewRandom()
	if err != nil {
		return nil, err
	}

	session := &Session{
		ID: id, service: s, call: call, setup: setup,
		attached: make(chan attachment), hangup: make(chan struct{}),
		meter: aiprovider.NewMediaMeter(InputRateHz, outputRateHz), out: newQueue(),
	}
	session.ctx, session.cancel = context.WithCancel(ctx)

	if err := s.add(session); err != nil {
		session.cancel()

		return nil, err
	}

	// A broken profile has to fail before the bot takes the call.
	if err := s.calls.CheckRealtime(ctx, call); err != nil {
		session.Close()

		return nil, err
	}

	return session, nil
}

func (s *Service) add(session *Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.sessions) >= s.maxSessions {
		return errors.New("the instance has no room for another voice session",
			errors.WithCode(codes.ResourceExhausted), errors.WithID("ai_hub.session.capacity_exhausted"))
	}

	s.sessions[session.ID] = session

	return nil
}

func (s *Service) remove(id uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.sessions, id)
}

// Attach connects the audio stream of a call to its session and opens the
// provider. A session takes one stream. ctx is the one of the stream.
func (s *Service) Attach(ctx context.Context, id uuid.UUID) (*Audio, error) {
	s.mu.Lock()
	session := s.sessions[id]
	s.mu.Unlock()

	if session == nil {
		return nil, errors.NotFound("the voice session does not exist", errors.WithID("ai_hub.session.not_found"))
	}

	if !session.claimed.CompareAndSwap(false, true) {
		return nil, errors.FailedPrecondition("the voice session already has an audio stream",
			errors.WithID("ai_hub.session.audio_attached"))
	}

	live, err := session.connect(ctx)

	select {
	case session.attached <- attachment{live: live, err: err}:
	case <-session.ctx.Done():
		if live != nil {
			_ = live.Session.Close()
			live.Finish(nil, nil, context.Canceled)
		}

		return nil, errors.NotFound("the voice session has ended", errors.WithID("ai_hub.session.not_found"))
	}

	if err != nil {
		return nil, err
	}

	return &Audio{session: session, live: live.Session}, nil
}

// Session is one conversation of a call with a model. Serve owns its state;
// the audio stream only sends the audio of the person and takes that of the model.
type Session struct {
	ID uuid.UUID

	service *Service
	call    service.Call
	setup   Setup

	ctx    context.Context //nolint:containedctx // the life of the session, shared by its two streams
	cancel context.CancelFunc

	claimed   atomic.Bool     // an audio stream has come
	attached  chan attachment // its result, sent once
	hangup    chan struct{}   // closed when the audio stream has ended
	finishing atomic.Bool     // the person is no longer heard

	meter *aiprovider.MediaMeter
	out   *queue
}

type attachment struct {
	live *service.RealtimeCall
	err  error
}

// connect opens the provider, or the fallback when that fails. It stops when
// the call or the session ends.
func (s *Session) connect(audio context.Context) (*service.RealtimeCall, error) {
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()

	stop := context.AfterFunc(audio, cancel)
	defer stop()

	return s.service.calls.OpenRealtime(ctx, s.call, s.ID.String(), aiprovider.RealtimeConfig{
		Instructions: s.setup.Instructions,
		Tools:        s.setup.Tools,
		StartMessage: s.setup.StartMessage,
		InputRateHz:  InputRateHz,
		OutputRateHz: outputRateHz,
	})
}

// Close releases the session and may be repeated. The audio that is queued is still
// played.
func (s *Session) Close() {
	s.cancel()
	s.service.remove(s.ID)
	s.out.close()
}

// Audio is the audio stream of a session. Send, with Hangup after it, and
// Next may run in two goroutines.
type Audio struct {
	session *Session
	live    aiprovider.RealtimeSession
}

// Send passes the audio of the person to the model. A failed provider ends the
// session through its own events, so the error only stops the stream.
func (a *Audio) Send(ctx context.Context, pcm []byte) error {
	if len(pcm) == 0 || a.session.finishing.Load() {
		return nil
	}

	if err := a.live.SendAudio(ctx, pcm); err != nil {
		return err
	}

	a.session.meter.AddIn(pcm)

	return nil
}

// Hangup reports that the call has left the stream. It is called once.
func (a *Audio) Hangup() { close(a.session.hangup) }

// Next waits for something to play. It returns false when the session is over
// and everything was taken.
func (a *Audio) Next(ctx context.Context) (Output, bool) { return a.session.out.next(ctx) }

// endReason is why a session ended, a label of a metric.
type endReason string

const (
	endConversation endReason = "end_conversation" // the caller closed its side
	endLimit        endReason = "limit"            // the longest session of the profile
	endHangup       endReason = "hangup"
	endStreamBreak  endReason = "stream_break" // the caller was lost or canceled
	endError        endReason = "error"
)
