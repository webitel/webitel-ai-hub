package gemini

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"google.golang.org/genai"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

const (
	// liveResumeTimeout bounds one replacement of a connection, all attempts together.
	// The person hears silence meanwhile.
	liveResumeTimeout  = 20 * time.Second
	liveResumeAttempts = 3
	liveResumePause    = 500 * time.Millisecond
	// A connection shorter than liveShortLife is a bad sign: after liveShortLimit of
	// them in a row the session is given up.
	liveShortLife  = time.Minute
	liveShortLimit = 3
	// liveHistorySeconds of the latest audio are kept to be sent again. Without an
	// update from the server for that long nobody was speaking.
	liveHistorySeconds = 30
	liveSampleBytes    = 2
)

// resumingDialer opens sessions that outlive their connection. Google closes a
// connection after about 10 minutes, the session itself can go on over a new one:
// https://ai.google.dev/gemini-api/docs/live-session
type resumingDialer struct {
	liveConnector
}

func (d resumingDialer) Connect(ctx context.Context, model string, cfg *genai.LiveConnectConfig) (liveConn, error) {
	conn, err := d.liveConnector.Connect(ctx, model, cfg)
	if err != nil {
		return nil, err
	}

	c := &resumingConn{conn: conn, opened: time.Now()}
	c.ctx, c.cancel = context.WithCancel(context.WithoutCancel(ctx))
	c.dial = func(ctx context.Context, handle string) (liveConn, error) {
		again := *cfg
		again.SessionResumption = &genai.SessionResumptionConfig{Handle: handle}

		return d.liveConnector.Connect(ctx, model, &again)
	}

	return c, nil
}

// resumingConn is a session over one connection at a time. While a connection is
// being replaced, what the caller sends waits in the history.
//
// After a replacement Receive returns a message with SetupComplete. Its input
// transcription is what the model will hear and transcribe once more. It is also
// Interrupted when the speech of the model was cut: the model starts it anew.
type resumingConn struct {
	dial   func(ctx context.Context, handle string) (liveConn, error)
	ctx    context.Context //nolint:containedctx // ends a replacement on Close
	cancel context.CancelFunc

	// Touched only by Receive, which has one caller.
	goingAway bool
	opened    time.Time
	short     int

	sending sync.Mutex // keeps the order of the messages; taken before mu
	mu      sync.Mutex
	conn    liveConn // nil while it is being replaced and after Close
	closed  bool
	state   liveState
}

// Receive returns the next message of the session. It replaces the connection when
// the server is about to close it, at a moment when nothing is lost, or when it broke.
func (c *resumingConn) Receive() (*genai.LiveServerMessage, error) {
	c.mu.Lock()
	conn, quiet := c.conn, c.state.quiet
	c.mu.Unlock()

	if conn == nil {
		return nil, errLiveEnded
	}

	if c.goingAway && quiet {
		return c.resume(conn, nil)
	}

	msg, err := conn.Receive()
	if err != nil {
		return c.resume(conn, err)
	}

	if msg.GoAway != nil {
		c.goingAway = true
	}

	c.mu.Lock()
	msg, answers := c.state.received(msg)
	c.mu.Unlock()

	if len(answers) > 0 {
		err = c.send(c.ctx, liveMessage{ToolResponse: &genai.LiveToolResponseInput{FunctionResponses: answers}})
	}

	return msg, err
}

// resume replaces conn, which ended with cause, or returns cause when the session
// cannot go on.
func (c *resumingConn) resume(conn liveConn, cause error) (*genai.LiveServerMessage, error) {
	c.short++
	if time.Since(c.opened) >= liveShortLife {
		c.short = 0
	}

	c.mu.Lock()

	if c.closed {
		c.mu.Unlock()

		return nil, errLiveEnded
	}

	// Without a warning, a normal end or a refusal is the will of the server.
	broken := c.goingAway || transient(cause)
	handle := c.state.handle

	if handle == "" || !broken || c.short > liveShortLimit {
		c.mu.Unlock()

		if cause == nil || errors.Is(cause, errLiveEnded) && c.goingAway {
			cause = aiprovider.Failed(errors.New("gemini: live connection was closed and cannot be resumed"))
		}

		return nil, cause
	}

	c.conn = nil
	content := &genai.LiveServerContent{
		InputTranscription: &genai.Transcription{Text: c.state.heard},
		Interrupted:        c.state.speaking,
	}
	c.state.lose()
	c.mu.Unlock()

	go func() { _ = conn.Close() }() // a dead peer would hold it for seconds

	if err := c.redial(handle); err != nil {
		return nil, err
	}

	c.goingAway, c.opened = false, time.Now()

	return &genai.LiveServerMessage{SetupComplete: &genai.LiveServerSetupComplete{}, ServerContent: content}, nil
}

func (c *resumingConn) redial(handle string) error {
	ctx, cancel := context.WithTimeout(c.ctx, liveResumeTimeout)
	defer cancel()

	var err error

	for attempt := range liveResumeAttempts {
		if attempt > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(liveResumePause):
			}
		}

		var conn liveConn
		if conn, err = c.dial(ctx, handle); err == nil {
			if err = c.takeOver(ctx, conn); err == nil {
				return nil
			}

			_ = conn.Close()
		}

		// A refused key, quota or handle will not get better.
		if ctx.Err() != nil || !transient(err) {
			break
		}
	}

	if c.ctx.Err() != nil {
		return errLiveEnded
	}

	return aiprovider.Failed(fmt.Errorf("gemini: live session was not resumed: %w", err))
}

// takeOver repeats on conn what the restored session has not heard, and makes it
// the connection of the session.
func (c *resumingConn) takeOver(ctx context.Context, conn liveConn) error {
	c.sending.Lock()
	defer c.sending.Unlock()

	c.mu.Lock()
	sent := c.state.sent
	c.mu.Unlock()

	for _, msg := range sent {
		if err := deliver(ctx, conn, msg); err != nil {
			return err
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return errLiveEnded
	}

	c.conn = conn
	c.state.lost.resumed = time.Now()

	return nil
}

func (c *resumingConn) SendRealtimeInput(ctx context.Context, input genai.LiveRealtimeInput) error {
	return c.send(ctx, liveMessage{RealtimeInput: &input})
}

func (c *resumingConn) SendToolResponse(ctx context.Context, input genai.LiveToolResponseInput) error {
	return c.send(ctx, liveMessage{ToolResponse: &input})
}

func (c *resumingConn) send(ctx context.Context, msg liveMessage) error {
	if err := ctx.Err(); err != nil {
		return aiprovider.MapTransport(err)
	}

	c.sending.Lock()
	defer c.sending.Unlock()

	c.mu.Lock()
	conn, closed := c.conn, c.closed
	messages := c.state.outgoing(msg)
	c.mu.Unlock()

	if closed {
		return errLiveEnded
	}

	if conn == nil {
		return nil // takeOver sends it
	}

	for _, m := range messages {
		err := deliver(ctx, conn, m)
		if err == nil {
			continue
		}

		c.mu.Lock()
		kept := c.state.handle != ""
		c.mu.Unlock()

		// Receive learns about the broken connection too and replaces it.
		if kept && transient(err) {
			return nil
		}

		return err
	}

	return nil
}

// transient reports a failure of the connection, not a refusal.
func transient(err error) bool {
	return errors.Is(err, aiprovider.ErrFailed) || errors.Is(err, aiprovider.ErrTimeout)
}

func deliver(ctx context.Context, conn liveConn, msg liveMessage) error {
	if msg.ToolResponse != nil {
		return conn.SendToolResponse(ctx, *msg.ToolResponse)
	}

	return conn.SendRealtimeInput(ctx, *msg.RealtimeInput)
}

func (c *resumingConn) Close() error {
	c.cancel()

	c.mu.Lock()
	conn := c.conn
	c.conn, c.closed = nil, true
	c.mu.Unlock()

	if conn == nil {
		return nil
	}

	return conn.Close()
}

// liveState is what a new connection needs to go on where the old one ended. The
// server gives a handle of the session as it is at some moment; everything after it
// is unknown to the restored session.
type liveState struct {
	handle string
	// quiet is true while the handle covers all that the model has done.
	quiet bool
	// speaking is true from the first sound of a turn of the model to its end.
	speaking bool

	sent  []liveMessage // since the handle, without what the model has dealt with
	audio int           // bytes of audio in sent
	heard string        // the transcript of that audio

	calls map[string]*genai.FunctionCall // since the handle
	lost  lostCalls
}

// received returns the message without the calls that the caller already has, and the
// results that are known for them.
func (s *liveState) received(msg *genai.LiveServerMessage) (*genai.LiveServerMessage, []*genai.FunctionResponse) {
	var answers []*genai.FunctionResponse

	if sc := msg.ServerContent; sc != nil {
		if sc.InputTranscription != nil {
			s.heard += sc.InputTranscription.Text
		}

		if sc.ModelTurn != nil || sc.OutputTranscription != nil {
			s.quiet, s.speaking = false, true
		}

		if sc.TurnComplete || sc.Interrupted {
			s.speaking = false
		}

		// The phrase was answered. Sent again, it would be answered twice.
		if sc.TurnComplete {
			s.forgetResults()
			s.forgetInput()
			s.lost.dropResults()
		}
	}

	if tc := msg.ToolCall; tc != nil {
		s.quiet = false
		s.forgetInput() // the phrase led to the call

		if s.calls == nil {
			s.calls = make(map[string]*genai.FunctionCall, len(tc.FunctionCalls))
		}

		for _, call := range tc.FunctionCalls {
			s.calls[call.ID] = call
		}

		msg, answers = s.lost.withoutRepeated(msg)
	}

	if canceled := msg.ToolCallCancellation; canceled != nil {
		for _, id := range canceled.IDs {
			delete(s.calls, id)
		}
	}

	if update := msg.SessionResumptionUpdate; update != nil {
		if s.quiet = update.Resumable && update.NewHandle != ""; s.quiet {
			s.handle, s.calls, s.sent, s.audio, s.heard = update.NewHandle, nil, nil, 0, ""
		}
	}

	return msg, answers
}

// forgetInput drops what the person said and keeps the results of functions.
func (s *liveState) forgetInput() {
	s.sent = slices.DeleteFunc(slices.Clone(s.sent), func(m liveMessage) bool { return m.RealtimeInput != nil })
	s.audio, s.heard = 0, ""
}

// forgetResults drops the functions whose results the model has used.
func (s *liveState) forgetResults() {
	for _, msg := range s.sent {
		if msg.ToolResponse == nil {
			continue
		}

		for _, response := range msg.ToolResponse.FunctionResponses {
			delete(s.calls, response.ID)
		}
	}

	s.sent = slices.DeleteFunc(slices.Clone(s.sent), func(m liveMessage) bool { return m.ToolResponse != nil })
}

// outgoing returns msg as the session understands it and keeps it to be repeated.
func (s *liveState) outgoing(msg liveMessage) []liveMessage {
	messages := s.lost.translate(s.lost.renamed(msg))

	if s.handle == "" {
		return messages // there is nothing to resume yet
	}

	s.sent = append(s.sent, messages...)

	if msg.RealtimeInput != nil && msg.RealtimeInput.Audio != nil {
		s.audio += len(msg.RealtimeInput.Audio.Data)
		s.trim()
	}

	return messages
}

// trim drops the oldest audio over the limit.
func (s *liveState) trim() {
	const limit = liveHistorySeconds * defaultLiveInRateHz * liveSampleBytes

	for i := 0; s.audio > limit && i < len(s.sent); {
		input := s.sent[i].RealtimeInput
		if input == nil || input.Audio == nil {
			i++

			continue
		}

		s.audio -= len(input.Audio.Data)
		s.sent = append(s.sent[:i:i], s.sent[i+1:]...)
	}
}

// lose prepares the state for a new connection.
func (s *liveState) lose() {
	s.quiet, s.speaking, s.heard = false, false, ""

	s.lost.add(s.calls)
	s.calls = nil

	sent := s.sent
	s.sent = nil

	for _, msg := range sent {
		s.sent = append(s.sent, s.lost.translate(msg)...)
	}
}
