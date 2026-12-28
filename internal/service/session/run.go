package session

import (
	"io"
	"strings"
	"time"

	"google.golang.org/grpc/codes"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/service"
)

type providerEvent struct {
	aiprovider.Event

	err error
}

// run is the state of a session. One goroutine, the one of Serve, has it.
type run struct {
	*Session

	send   func(Event) error
	live   *service.RealtimeCall // nil until the audio stream comes
	events chan providerEvent
	usage  aiprovider.RealtimeUsage
	dialog *dialog

	// responding is true while the model speaks or is about to.
	responding bool
	// audible is when the person hears the end of the speech. The model sends it
	// faster than it is played.
	audible time.Time

	tools  map[string]*pendingTool
	untold untoldResults
	timers silenceTimers
	person strings.Builder
	model  strings.Builder
}

// Serve runs the session until the caller, the call or the provider ends it.
// commands is closed when the caller has nothing more to say: the model then
// finishes its speech. send is called from this goroutine only.
func (s *Session) Serve(commands <-chan Command, send func(Event) error) error {
	r := &run{
		Session: s, send: send,
		events: make(chan providerEvent),
		tools:  make(map[string]*pendingTool), untold: newUntoldResults(), timers: newSilenceTimers(s.setup.Timers),
	}

	end, err := r.loop(commands)
	r.close(end, err)

	return err
}

func (r *run) loop(commands <-chan Command) (endReason, error) {
	// The deadline is first the one of the audio stream, then of the whole
	// session and at last of the last words.
	deadline := time.NewTimer(attachTimeout)
	defer deadline.Stop()

	end := endConversation

	for !r.finishing.Load() || r.responding {
		var err error

		select {
		case <-r.ctx.Done():
			return endStreamBreak, r.ctx.Err()
		case <-r.hangup:
			return endHangup, r.phrases()
		case <-deadline.C:
			switch {
			case r.finishing.Load():
				return end, r.phrases()
			case r.live == nil:
				return endError, errors.New("no audio stream came for the voice session",
					errors.WithCode(codes.DeadlineExceeded), errors.WithID("ai_hub.session.audio_timeout"))
			}

			end = endLimit

			r.finish()
			deadline.Reset(finishTimeout)
		case a := <-r.attached:
			deadline.Stop()

			if err = a.err; err != nil {
				break
			}

			r.attach(a.live)

			if a.live.Limit > 0 {
				deadline.Reset(a.live.Limit)
			}
		case command, ok := <-commands:
			if ok {
				err = r.command(command)

				break
			}

			commands = nil

			r.finish()
			deadline.Reset(finishTimeout)
		case event := <-r.events:
			if err = event.err; err == nil {
				err = r.event(event.Event)
			}
		case now := <-r.timers.clock.C:
			err = r.fire(now)
		case <-r.untold.clock.C:
			err = r.tell()
		}

		if err != nil {
			return r.failure(end, err)
		}

		r.awaitPause()
	}

	return end, r.phrases()
}

// failure tells apart the ways a session breaks. end is why it was finishing.
func (r *run) failure(end endReason, err error) (endReason, error) {
	switch {
	case r.ctx.Err() != nil:
		return endStreamBreak, r.ctx.Err()
	case errors.Is(err, io.EOF) && r.finishing.Load():
		return end, r.phrases()
	case errors.Is(err, io.EOF):
		return endError, aiprovider.Failed(errors.New("the provider ended the session"))
	default:
		return endError, err
	}
}

func (r *run) attach(live *service.RealtimeCall) {
	r.live = live
	r.responding = r.setup.StartMessage != ""

	if live.DialogLimit > 0 {
		r.dialog = &dialog{limit: live.DialogLimit}
	}

	go func() {
		for {
			event, err := live.Session.Recv(r.ctx)

			select {
			case r.events <- providerEvent{Event: event, err: err}:
			case <-r.ctx.Done():
				return
			}

			if err != nil {
				return
			}
		}
	}()
}

// finish lets the model end its speech. It no longer hears the person, or the
// noise of the call would interrupt the goodbye.
func (r *run) finish() {
	r.finishing.Store(true)
	r.timers.stop()
	r.untold.drop()
}

func (r *run) close(end endReason, err error) {
	r.timers.stop()
	r.untold.drop()

	if end == endStreamBreak {
		r.out.silence()
	}

	r.Close()

	for _, tool := range r.tools {
		tool.span.end(r.ctx, false)
	}

	r.service.telemetry.countEnd(r.ctx, end)

	if r.live == nil {
		return
	}

	_ = r.live.Session.Close()

	r.usage.AudioIn, r.usage.AudioOut, r.usage.Session = r.meter.Snapshot()
	r.live.Finish(r.usage, r.dialog.text(), err)
}

func (r *run) event(event aiprovider.Event) error {
	r.untold.follow(event)

	switch event.Type {
	case aiprovider.EventAudioOut:
		r.responding = true
		r.meter.AddOut(event.Audio)
		r.out.play(event.Audio)
		r.audible = later(r.audible, time.Now()).
			Add(aiprovider.PCMDuration(int64(len(event.Audio)), outputRateHz))
	case aiprovider.EventTranscriptPartial, aiprovider.EventTranscriptFinal:
		return r.heard(event)
	case aiprovider.EventToolCall:
		return r.toolCall(*event.ToolCall)
	case aiprovider.EventTurnComplete:
		r.responding = false
		r.arm()

		return r.phrases()
	case aiprovider.EventInterrupted:
		r.responding = false
		r.out.silence()
		r.audible = time.Time{}
		r.timers.stop()
		r.dialog.add(dialogEntry{Event: "interrupted"})

		return r.phrases()
	case aiprovider.EventUsage:
		if usage, ok := event.Usage.(aiprovider.RealtimeUsage); ok {
			r.usage = addUsage(r.usage, usage)
		}
	case aiprovider.EventReconnected:
		r.reconnected(event.Text)
	case aiprovider.EventUnspecified:
	}

	return nil
}

// reconnected notes a new connection to the provider, which nobody else sees.
// The end of the phrase of the person, again, will come once more.
func (r *run) reconnected(again string) {
	phrase := strings.TrimSuffix(r.person.String(), again)

	r.person.Reset()
	_, _ = r.person.WriteString(phrase) // strings.Builder never returns an error

	r.dialog.add(dialogEntry{Event: "reconnected"})
	r.service.telemetry.countReconnect(r.live.Context)
	r.service.log.InfoContext(r.ctx, "the connection to the provider was replaced", "dialog_id", r.ID)
}

func (r *run) command(command Command) error {
	switch {
	case command.Err != nil:
		return command.Err
	case command.Tool != nil:
		return r.toolReply(*command.Tool)
	case command.Timeout != nil:
		return r.timeoutReply(*command.Timeout)
	default:
		return nil
	}
}

// addUsage sums the tokens. The audio is measured by the session itself.
func addUsage(a, b aiprovider.RealtimeUsage) aiprovider.RealtimeUsage {
	a.Tokens.PromptTokens += b.Tokens.PromptTokens
	a.Tokens.ResponseTokens += b.Tokens.ResponseTokens
	a.Tokens.ThinkingTokens += b.Tokens.ThinkingTokens
	a.Tokens.CachedReadTokens += b.Tokens.CachedReadTokens
	a.Tokens.CacheWriteTokens += b.Tokens.CacheWriteTokens
	a.Tokens.ThoughtsOutsideResponse = b.Tokens.ThoughtsOutsideResponse
	a.ToolUsePromptTokens += b.ToolUsePromptTokens

	return a
}
