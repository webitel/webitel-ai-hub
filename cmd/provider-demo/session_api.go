package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/google/uuid"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/static"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// The chat-session transport: what a service in front of hub.ChatSession looks
// like. The client opens a session once, then sends messages and tool results;
// history and provider state stay in the hub, the spend is one ledger record
// when the session ends. Every call is one request and one reply, so the demo
// has no connection state of its own: a session is reached by its id.

var (
	errBadSessionID = errors.New("session id is not a uuid")
	errNoSession    = errors.New("no such open session")
)

// toolResultBody is a tool result as the client sends it back.
type toolResultBody = aiprovider.ToolResult

// openedView is a freshly opened session.
type openedView struct {
	ID      string `json:"id"`
	State   string `json:"state"`
	TraceID string `json:"trace_id,omitempty"`
}

// turnView is one finished turn of a session.
type turnView struct {
	Text      string                `json:"text"`
	End       string                `json:"end"` // "done" or "tool_calls"
	ToolCalls []aiprovider.ToolCall `json:"tool_calls,omitempty"`
	Usage     string                `json:"usage"`
}

// openChatSession opens a session on the provider's chat profile.
//
// The session's life is bound to ctx, and the context of a plain HTTP request
// ends with its reply, so the caller passes one that outlives the request. A
// service on a WebSocket would pass the connection's context instead and get
// "a dropped connection closes the session" for free.
func (d *demoHub) openChatSession(ctx context.Context, provider string, cfg callConfig, body chatBody) (openedView, error) {
	tools := chatToolsEnabled(body)
	opts := hub.ChatOptions{Instructions: resolveInstructions(body.Instructions, tools)}

	if tools {
		opts.Tools = demoToolSchemas()
	}

	ctx = static.WithOverride(ctx, cfg.override())

	s, err := d.hub.OpenChat(ctx, chatProfile(provider), opts)
	if err != nil {
		return openedView{}, err
	}

	return openedView{ID: s.ID().String(), State: "idle", TraceID: s.TraceID()}, nil
}

// chatSession finds the open session a request names.
func (d *demoHub) chatSession(rawID string) (*hub.ChatSession, error) {
	id, err := uuid.Parse(rawID)
	if err != nil {
		return nil, errBadSessionID
	}

	s, ok := d.hub.ChatSession(id)
	if !ok {
		return nil, errNoSession
	}

	return s, nil
}

// readTurn reads the open turn to its end event, passing each piece of text on.
func readTurn(ctx context.Context, s *hub.ChatSession, onText func(string)) (string, hub.Event, error) {
	var text string

	for {
		ev, err := s.Recv(ctx)
		if err != nil {
			return "", hub.Event{}, err
		}

		if ev.Type != hub.EventText {
			return text, ev, nil
		}

		text += ev.Text

		if onText != nil {
			onText(ev.Text)
		}
	}
}

// runTurn reads the open turn and says how it ended.
func runTurn(ctx context.Context, s *hub.ChatSession) (turnView, error) {
	text, end, err := readTurn(ctx, s, nil)
	if err != nil {
		return turnView{}, err
	}

	v := turnView{Text: text, End: "done", Usage: turnUsageText(end)}
	if end.Type == hub.EventToolCalls {
		v.End, v.ToolCalls = "tool_calls", end.ToolCalls
	}

	return v, nil
}

// turnOrFailure reads the turn; a failure carries the session's trace.
func turnOrFailure(ctx context.Context, s *hub.ChatSession) (any, error) {
	v, err := runTurn(ctx, s)
	if err != nil {
		return nil, withTrace(err, s.TraceID())
	}

	return v, nil
}

func turnUsageText(ev hub.Event) string {
	if ev.Usage == nil {
		return "none"
	}

	return tokensText(ev.Usage.BaseTokenUsage)
}

// statusOf maps a failure to the status the client should see.
func statusOf(err error) int {
	switch {
	case errors.Is(err, errBadSessionID):
		return http.StatusBadRequest
	case errors.Is(err, errNoSession), errors.Is(err, hub.ErrClosed), errors.Is(err, hub.ErrIdleTimeout):
		return http.StatusNotFound
	case errors.Is(err, hub.ErrOutOfOrder), errors.Is(err, hub.ErrToolResults):
		return http.StatusConflict
	case errors.Is(err, hub.ErrTooManySessions):
		return http.StatusTooManyRequests
	default:
		return http.StatusBadGateway
	}
}

// localBody decodes a local caller's JSON body, runs fn and writes its result.
func localBody[T any](w http.ResponseWriter, r *http.Request, fn func(T) (any, error)) {
	if !allowLocalOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)

		return
	}

	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, "read body", http.StatusBadRequest)

		return
	}

	var body T
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &body); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)

			return
		}
	}

	out, err := fn(body)
	if err != nil {
		writeFailure(w, err)

		return
	}

	writeJSON(w, http.StatusOK, out)
}

func (s *demoServer) handleSessionOpen(provider, key, defaultModel string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		withJSON(w, r, key, func(cfg callConfig, body chatBody) (any, error) {
			if cfg.Model == "" {
				cfg.Model = defaultModel
			}

			return s.d.openChatSession(context.WithoutCancel(r.Context()), provider, cfg, body)
		})
	}
}

func (s *demoServer) handleSessionSend(w http.ResponseWriter, r *http.Request) {
	localBody(w, r, func(body struct {
		Text string `json:"text"`
	}) (any, error) {
		sess, err := s.d.chatSession(r.PathValue("id"))
		if err != nil {
			return nil, err
		}

		if err := sess.Send(body.Text); err != nil {
			return nil, withTrace(err, sess.TraceID())
		}

		return turnOrFailure(r.Context(), sess)
	})
}

func (s *demoServer) handleSessionToolResults(w http.ResponseWriter, r *http.Request) {
	localBody(w, r, func(body struct {
		Results []toolResultBody `json:"results"`
	}) (any, error) {
		sess, err := s.d.chatSession(r.PathValue("id"))
		if err != nil {
			return nil, err
		}

		if err := sess.SendToolResults(body.Results); err != nil {
			return nil, withTrace(err, sess.TraceID())
		}

		return turnOrFailure(r.Context(), sess)
	})
}

func (s *demoServer) handleSessionClose(w http.ResponseWriter, r *http.Request) {
	localBody(w, r, func(struct{}) (any, error) {
		sess, err := s.d.chatSession(r.PathValue("id"))
		if err != nil {
			return nil, err
		}

		if err := sess.Close(); err != nil {
			return nil, err
		}

		return map[string]bool{"closed": true}, nil
	})
}

// handleDemoTools is the client side of a tool call: a real client runs the
// tool itself and answers the session; the browser asks the demo to do it.
func (s *demoServer) handleDemoTools(w http.ResponseWriter, r *http.Request) {
	localBody(w, r, func(body struct {
		Session string                `json:"session"` // optional: the session the calls belong to
		Calls   []aiprovider.ToolCall `json:"calls"`
	}) (any, error) {
		ctx := r.Context()

		// A client in another process would send a traceparent instead; here the
		// session is local, so its span is taken from it directly.
		if body.Session != "" {
			sess, err := s.d.chatSession(body.Session)
			if err != nil {
				return nil, err
			}

			ctx = withConversation(sess.TraceContext(ctx), sess.ID())
		}

		results := make([]toolResultBody, 0, len(body.Calls))
		for _, c := range body.Calls {
			results = append(results, s.d.tools.run(ctx, c, nil))
		}

		return map[string]any{"results": results}, nil
	})
}
