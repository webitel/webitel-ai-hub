package hub

import (
	"context"
	"errors"
	"io"
	"slices"
	"sync"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// Errors a session returns for a call it cannot take.
var (
	ErrClosed      = errors.New("hub: session is closed")
	ErrOutOfOrder  = errors.New("hub: call does not fit the session state")
	ErrToolResults = errors.New("hub: tool results do not answer the pending tool calls")
	ErrIdleTimeout = errors.New("hub: session idle timeout")
)

// EventType classifies what a session says to its client.
type EventType int

// Session events. A turn is a run of EventText closed by one of the other two.
const (
	// EventText is a piece of the assistant's answer.
	EventText EventType = iota + 1
	// EventToolCalls ends a turn: the model wants these tools run. The client
	// runs them and answers with SendToolResults.
	EventToolCalls
	// EventTurnDone ends a turn: the model has finished; the client may Send.
	EventTurnDone
)

// Event is one thing a session tells the client.
type Event struct {
	Type      EventType
	Text      string
	ToolCalls []aiprovider.ToolCall
	// Usage is the spend of the finished turn, set on EventToolCalls and
	// EventTurnDone. The client sees it as it happens; the ledger gets the sum
	// once, when the session ends.
	Usage *aiprovider.TokenUsage
}

// ChatOptions fix what a chat session asks of the model every turn.
type ChatOptions struct {
	Instructions string
	Tools        []aiprovider.Tool
}

type sessionState int

const (
	stIdle      sessionState = iota // waiting for Send
	stStreaming                     // a turn is open; Recv reads it
	stToolWait                      // waiting for SendToolResults
	stClosed
)

func (s sessionState) String() string {
	switch s {
	case stIdle:
		return "idle"
	case stStreaming:
		return "streaming"
	case stToolWait:
		return "waiting_tools"
	default:
		return "closed"
	}
}

// ChatSession is a conversation the hub holds for a client: it keeps the
// history, with each provider state, so the client sees text, tool calls and
// usage and nothing vendor specific. Tools run on the client.
//
// Calls follow the turn: Send, Recv until the turn ends, then Send again, or
// SendToolResults when the turn ended with tool calls. Any other order fails
// with ErrOutOfOrder and changes nothing. A provider failure ends the session.
// A cancelled Recv leaves the session as it was; Close it when done.
type ChatSession struct {
	*life

	client aiprovider.LLMClient
	opts   ChatOptions

	mu      sync.Mutex
	state   sessionState
	history []aiprovider.Message
	stream  aiprovider.LLMStream
	pending []aiprovider.ToolCall
	sum     aiprovider.TokenUsage
	turns   int
	turn    trace.Span // the open turn's span; nil between turns
}

// OpenChat opens a chat session on the profile. The session ends when the
// client closes it, ctx is cancelled (a dropped connection), nobody uses it for
// the idle timeout, or the provider fails; the spend is recorded once then.
func (h *Hub) OpenChat(ctx context.Context, profile string, opts ChatOptions) (*ChatSession, error) {
	rn, t, err := h.begin(ctx, profile, KindChat, true)
	if err != nil {
		return nil, err
	}

	rn.markSession()

	client, err := bind[aiprovider.LLMClient](rn, t)
	if err != nil {
		rn.finish(err, nil)

		return nil, err
	}

	s := &ChatSession{life: newLife(rn.ctx, h.sessions, rn), client: client, opts: opts}

	if err := h.sessions.add(s); err != nil {
		s.cancel()
		rn.discard(err)

		return nil, err
	}

	rn.step(StepCall, "session open", s.started, nil)

	s.mu.Lock()
	s.arm(func(failure error) { _ = s.end(failure) })
	s.mu.Unlock()

	return s, nil
}

func (s *ChatSession) info() SessionInfo {
	s.mu.Lock()
	defer s.mu.Unlock()

	i := s.baseInfo()
	i.State = s.state.String()
	i.Turns = s.turns

	return i
}

// Send adds a user message and opens the next turn.
func (s *ChatSession) Send(text string) error {
	msg := aiprovider.Message{
		Role:  aiprovider.RoleUser,
		Parts: []aiprovider.Part{{Type: aiprovider.PartText, Text: text}},
	}

	return s.startTurn(stIdle, msg, nil)
}

// SendToolResults answers the tool calls the last turn ended with and opens the
// next turn. results must answer each pending call exactly once.
func (s *ChatSession) SendToolResults(results []aiprovider.ToolResult) error {
	msg := aiprovider.Message{Role: aiprovider.RoleTool, ToolResults: results}

	return s.startTurn(stToolWait, msg, func() error {
		if !answersAll(s.pending, results) {
			return ErrToolResults
		}

		s.pending = nil

		return nil
	})
}

func answersAll(calls []aiprovider.ToolCall, results []aiprovider.ToolResult) bool {
	if len(calls) != len(results) {
		return false
	}

	want := make(map[string]bool, len(calls))
	for _, c := range calls {
		want[c.ID] = true
	}

	for _, r := range results {
		if !want[r.ID] {
			return false
		}

		delete(want, r.ID)
	}

	return true
}

// startTurn appends msg to the history and opens the provider stream. check runs
// under the lock and may refuse. The provider is called outside the lock so a
// slow handshake never blocks Close or the idle timeout.
func (s *ChatSession) startTurn(from sessionState, msg aiprovider.Message, check func() error) error {
	s.mu.Lock()

	switch {
	case s.state == stClosed:
		s.mu.Unlock()

		return ErrClosed
	case s.state != from:
		s.mu.Unlock()

		return ErrOutOfOrder
	}

	if check != nil {
		if err := check(); err != nil {
			s.mu.Unlock()

			return err
		}
	}

	s.touch()
	s.history = append(s.history, msg)
	s.state = stStreaming

	// The turn is a span under the session; the provider is called under it.
	// Its context also carries the session's life, so closing still cancels it.
	tctx, turn := s.rn.h.tracer.Start(s.ctx, "hub.turn", trace.WithAttributes(
		attribute.Int(attrTurn, s.turns+1),
		attribute.String(attrConversation, s.rn.rec.ID.String()),
	))
	s.turn = turn

	req := aiprovider.LLMRequest{
		Instructions: s.opts.Instructions,
		Tools:        s.opts.Tools,
		Messages:     slices.Clone(s.history),
	}

	s.mu.Unlock()

	st, err := s.client.Stream(tctx, req)
	if err != nil {
		return s.failed(err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.state == stClosed {
		_ = st.Close()

		return ErrClosed
	}

	s.stream = st

	return nil
}

// failed ends the session on a provider failure, unless it had already ended.
func (s *ChatSession) failed(err error) error {
	if s.closed() {
		return ErrClosed
	}

	_ = s.end(err)

	return err
}

func (s *ChatSession) closed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.state == stClosed
}

// Recv returns the next event of the open turn.
func (s *ChatSession) Recv(ctx context.Context) (Event, error) {
	for {
		s.mu.Lock()

		if s.state == stClosed {
			s.mu.Unlock()

			return Event{}, ErrClosed
		}

		if s.state != stStreaming || s.stream == nil {
			s.mu.Unlock()

			return Event{}, ErrOutOfOrder
		}

		st := s.stream

		s.touch()
		s.mu.Unlock()

		ev, err := st.Recv(ctx)
		if err != nil {
			return Event{}, s.recvFailed(ctx, err)
		}

		out, done, err := s.accept(ev)
		if err != nil {
			return Event{}, err
		}

		if done {
			return out, nil
		}
	}
}

func (s *ChatSession) recvFailed(ctx context.Context, err error) error {
	if errors.Is(err, io.EOF) {
		err = errors.New("stream ended before completion")
	}

	if ctx.Err() != nil && errors.Is(err, ctx.Err()) && !s.closed() {
		return err // the caller gave up waiting; the session is untouched
	}

	return s.failed(err)
}

// accept turns one provider event into a session event. done is false for an
// event the client does not see.
func (s *ChatSession) accept(ev aiprovider.LLMEvent) (out Event, done bool, err error) {
	switch ev.Type {
	case aiprovider.LLMEventTextDelta:
		return Event{Type: EventText, Text: ev.Text}, true, nil
	case aiprovider.LLMEventCompleted:
		return s.completeTurn(ev)
	default:
		// Tool calls arrive again, whole, in the completed response.
		return Event{}, false, nil
	}
}

func (s *ChatSession) completeTurn(ev aiprovider.LLMEvent) (Event, bool, error) {
	if ev.Response == nil {
		return Event{}, false, s.failed(errors.New("provider completed the turn without a response"))
	}

	s.mu.Lock()

	if s.state == stClosed {
		s.mu.Unlock()

		return Event{}, false, ErrClosed
	}

	st := s.stream
	s.stream = nil
	turn := s.turn
	s.turn = nil
	s.history = append(s.history, ev.Response.Message)
	s.turns++

	out := Event{Type: EventTurnDone}

	if ev.Usage != nil {
		s.sum = addTokens(s.sum, *ev.Usage)
		u := *ev.Usage
		out.Usage = &u
	}

	if calls := ev.Response.Message.ToolCalls; len(calls) > 0 {
		s.pending = calls
		s.state = stToolWait
		out.Type = EventToolCalls
		out.ToolCalls = slices.Clone(calls)
	} else {
		s.state = stIdle
	}

	s.mu.Unlock()

	if out.Type == EventToolCalls {
		endTurn(turn, "tool_calls", out.Usage, nil)
	} else {
		endTurn(turn, "done", out.Usage, nil)
	}

	if st != nil {
		_ = st.Close()
	}

	return out, true, nil
}

// Close ends the session; the spend of its finished turns is recorded. A turn
// still open is not billed, because the provider has not reported it.
func (s *ChatSession) Close() error { return s.end(nil) }

// end closes the session once. failure is why it ended, nil for a normal end.
func (s *ChatSession) end(failure error) error {
	s.mu.Lock()

	if s.state == stClosed {
		s.mu.Unlock()

		return nil
	}

	s.state = stClosed

	st := s.stream
	s.stream = nil
	turn := s.turn
	s.turn = nil
	sum, turns := s.sum, s.turns

	s.stopTimer()
	s.mu.Unlock()

	s.leave()

	// A turn still open when the session ends was cut off, or failed with it.
	if failure != nil {
		endTurn(turn, "failed", nil, failure)
	} else {
		endTurn(turn, "abandoned", nil, nil)
	}

	var closeErr error
	if st != nil {
		closeErr = st.Close()
	}

	s.rn.finish(failure, func(rec *UsageRecord) {
		if turns > 0 {
			rec.Tokens = &sum
		}
	})

	return closeErr
}

func addTokens(a, b aiprovider.TokenUsage) aiprovider.TokenUsage {
	return aiprovider.TokenUsage{
		BaseTokenUsage: aiprovider.BaseTokenUsage{
			PromptTokens:            a.PromptTokens + b.PromptTokens,
			ResponseTokens:          a.ResponseTokens + b.ResponseTokens,
			ThinkingTokens:          a.ThinkingTokens + b.ThinkingTokens,
			CachedReadTokens:        a.CachedReadTokens + b.CachedReadTokens,
			ThoughtsOutsideResponse: a.ThoughtsOutsideResponse || b.ThoughtsOutsideResponse,
		},
		CacheWriteTokens: a.CacheWriteTokens + b.CacheWriteTokens,
	}
}
