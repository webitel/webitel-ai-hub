package cohere

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// maxEventLine bounds one SSE line; a longer line is a broken stream.
const maxEventLine = 4 << 20

// Stream implements aiprovider.LLMClient. ctx bounds the whole stream: when it
// ends, the connection closes and a blocked Recv returns.
func (c *client) Stream(ctx context.Context, req aiprovider.LLMRequest) (aiprovider.LLMStream, error) {
	r, err := buildRequest(c.model, req, c.ep.ProviderOptions)
	if err != nil {
		return nil, err
	}

	r.Stream = true

	payload, err := json.Marshal(r)
	if err != nil {
		return nil, aiprovider.Failed(fmt.Errorf("cohere: encode request: %w", err))
	}

	resp, err := c.api.do(ctx, "/v2/chat", "application/json", "text/event-stream", strings.NewReader(string(payload))) //nolint:bodyclose // the stream owns the body and Close releases it
	if err != nil {
		return nil, mapError(err)
	}

	return &llmStream{model: c.model, body: resp.Body, lines: bufio.NewReader(resp.Body)}, nil
}

// llmStream turns SSE events into Hub events. It folds the events into one
// answer, so the final response is built by the same code as a unary call.
type llmStream struct {
	model   string
	body    io.ReadCloser
	lines   *bufio.Reader
	ans     answer
	text    strings.Builder
	plan    strings.Builder
	calls   map[int]*pendingCall
	pending []aiprovider.LLMEvent
	done    bool
}

// pendingCall is a tool call that arrives in fragments.
type pendingCall struct {
	id   string
	name string
	args strings.Builder
}

func (s *llmStream) Recv(ctx context.Context) (aiprovider.LLMEvent, error) {
	for len(s.pending) == 0 {
		if err := ctx.Err(); err != nil {
			return aiprovider.LLMEvent{}, aiprovider.MapStatus(0, err)
		}

		if s.done {
			return aiprovider.LLMEvent{}, io.EOF
		}

		if err := s.advance(); err != nil {
			s.done = true

			return aiprovider.LLMEvent{}, err
		}
	}

	ev := s.pending[0]
	s.pending = s.pending[1:]

	return ev, nil
}

func (s *llmStream) advance() error {
	payload, err := s.nextData()

	switch {
	case errors.Is(err, io.EOF):
		return aiprovider.Failed(errors.New("cohere: stream ended before message-end"))
	case err != nil:
		return mapError(err)
	}

	var ev streamEvent
	if err := json.Unmarshal([]byte(payload), &ev); err != nil {
		return aiprovider.Failed(fmt.Errorf("cohere: bad stream event: %w", err))
	}

	return s.handle(&ev)
}

// nextData returns the payload of the next SSE data line; io.EOF marks the end
// of the stream, by the connection or by the [DONE] marker. Comment lines, event
// names and blank lines carry nothing this adapter needs, since the event type
// is in the JSON.
func (s *llmStream) nextData() (string, error) {
	for {
		line, err := s.readLine()
		if err != nil {
			return "", err
		}

		payload, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}

		payload = strings.TrimPrefix(payload, " ")

		switch payload {
		case "":
			continue
		case "[DONE]":
			return "", io.EOF
		}

		return payload, nil
	}
}

// readLine reads one line without its line ending. A last line without an
// ending is returned and the next call reports io.EOF.
func (s *llmStream) readLine() (string, error) {
	var sb strings.Builder

	for {
		part, isPrefix, err := s.lines.ReadLine()
		if err != nil {
			return "", err
		}

		if sb.Len()+len(part) > maxEventLine {
			return "", aiprovider.Failed(errors.New("cohere: stream line is too long"))
		}

		sb.Write(part)

		if !isPrefix {
			return sb.String(), nil
		}
	}
}

func (s *llmStream) handle(ev *streamEvent) error {
	msg := ev.message()

	switch ev.Type {
	case "message-start":
		s.ans.id = ev.ID
	case "content-start", "content-delta":
		if msg != nil {
			s.addText(msg.text())
		}
	case "tool-plan-delta":
		if msg != nil {
			s.plan.WriteString(msg.ToolPlan)
		}
	case "tool-call-start":
		if msg != nil {
			s.startCall(index(ev.Index), msg.call())
		}
	case "tool-call-delta":
		if tc := msg.call(); tc != nil {
			s.callFragment(index(ev.Index), tc.Function.Arguments)
		}
	case "tool-call-end":
		return s.endCall(index(ev.Index))
	case "message-end":
		return s.complete(ev.Delta)
	}

	// Content-end, citations, debug and unknown types are not part of the answer.
	return nil
}

func (e *streamEvent) message() *streamMessage {
	if e.Delta == nil {
		return nil
	}

	return e.Delta.Message
}

// addText emits visible text. Thinking deltas carry no text and are skipped.
func (s *llmStream) addText(t *string) {
	if t == nil || *t == "" {
		return
	}

	s.text.WriteString(*t)
	s.pending = append(s.pending, aiprovider.LLMEvent{Type: aiprovider.LLMEventTextDelta, Text: *t})
}

func (s *llmStream) startCall(i int, tc *toolCall) {
	if tc == nil {
		return
	}

	call := &pendingCall{id: tc.ID, name: tc.Function.Name}
	call.args.WriteString(tc.Function.Arguments)

	if s.calls == nil {
		s.calls = make(map[int]*pendingCall)
	}

	s.calls[i] = call
}

func (s *llmStream) callFragment(i int, args string) {
	if call := s.calls[i]; call != nil {
		call.args.WriteString(args)
	}
}

func (s *llmStream) endCall(i int) error {
	call := s.calls[i]
	if call == nil {
		return nil
	}

	tc, err := hubToolCall(toolCall{ID: call.id, Function: toolFunction{Name: call.name, Arguments: call.args.String()}})
	if err != nil {
		return err
	}

	delete(s.calls, i)

	s.ans.calls = append(s.ans.calls, tc)
	s.pending = append(s.pending, aiprovider.LLMEvent{Type: aiprovider.LLMEventToolCall, ToolCall: &tc})

	return nil
}

func (s *llmStream) complete(delta *streamDelta) error {
	if delta == nil {
		delta = &streamDelta{}
	}

	if delta.Error != "" {
		return aiprovider.Failed(errors.New("cohere: " + delta.Error))
	}

	s.ans.reason = "COMPLETE"
	if delta.FinishReason != "" {
		s.ans.reason = delta.FinishReason
	}

	s.ans.usage = delta.Usage
	s.ans.toolPlan = s.plan.String()

	if s.text.Len() > 0 {
		s.ans.texts = []string{s.text.String()}
	}

	resp, usage, err := s.ans.finish(s.model)
	if err != nil {
		return err
	}

	s.done = true
	s.pending = append(s.pending, aiprovider.LLMEvent{Type: aiprovider.LLMEventCompleted, Response: &resp, Usage: &usage})

	return nil
}

// Close stops the stream. It is safe to call more than once.
func (s *llmStream) Close() error {
	s.done = true

	return s.body.Close()
}

func index(p *int) int {
	if p == nil {
		return 0
	}

	return *p
}
