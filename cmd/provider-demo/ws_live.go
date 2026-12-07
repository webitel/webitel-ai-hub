package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/coder/websocket"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

type liveClientMsg struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type liveServerMsg struct {
	Type  string                    `json:"type"`
	Text  string                    `json:"text,omitempty"`
	Role  string                    `json:"role,omitempty"`
	Usage *aiprovider.RealtimeUsage `json:"usage,omitempty"`
}

func (s *demoServer) handleGeminiLiveWS(w http.ResponseWriter, r *http.Request) {
	if !allowLocalOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)

		return
	}

	if s.keys["gemini"] == "" {
		http.Error(w, "gemini api key missing on server", http.StatusServiceUnavailable)

		return
	}

	q := r.URL.Query()

	model := strings.TrimSpace(q.Get("model"))
	if model == "" {
		model = "gemini-2.5-flash-native-audio-preview-12-2025"
	}

	inRate := uint32(16000)

	if v := strings.TrimSpace(q.Get("in_rate")); v != "" {
		n, err := strconv.ParseUint(v, 10, 32)
		if err == nil && n > 0 {
			inRate = uint32(n)
		}
	}

	outRate := uint32(24000)

	if v := strings.TrimSpace(q.Get("out_rate")); v != "" {
		n, err := strconv.ParseUint(v, 10, 32)
		if err == nil && n > 0 {
			outRate = uint32(n)
		}
	}

	tools := true

	if v := strings.TrimSpace(q.Get("tools")); v != "" {
		parsed, err := strconv.ParseBool(v)
		if err == nil {
			tools = parsed
		}
	}

	cfg := callConfig{
		Key:     s.keys["gemini"],
		Model:   model,
		BaseURL: strings.TrimSpace(q.Get("base_url")),
	}
	if raw := strings.TrimSpace(q.Get("options")); raw != "" {
		if !json.Valid([]byte(raw)) {
			http.Error(w, "options must be valid JSON", http.StatusBadRequest)

			return
		}

		cfg.Options = json.RawMessage(raw)
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns: []string{"http://127.0.0.1:*", "http://localhost:*", "http://[::1]:*"},
	})
	if err != nil {
		return
	}
	defer conn.Close(websocket.StatusNormalClosure, "")

	ctx := r.Context()

	inner, err := s.d.openGeminiLive(
		ctx,
		cfg,
		q.Get("instructions"),
		q.Get("start"),
		"AUDIO",
		inRate,
		outRate,
		tools,
	)
	if err != nil {
		_ = writeLiveJSON(ctx, conn, liveServerMsg{Type: "error", Text: formatDemoErr(err)})
		_ = conn.Close(websocket.StatusInternalError, "open failed")

		return
	}

	var session aiprovider.RealtimeSession = inner
	if tools {
		session = s.d.attachLive(ctx, inner, func(name, detail string) {
			text := name
			if detail != "" {
				text = name + " — " + detail
			}

			_ = writeLiveJSON(context.Background(), conn, liveServerMsg{Type: "tool_pending", Text: text})
		})
	}
	defer session.Close()

	_ = writeLiveJSON(ctx, conn, liveServerMsg{Type: "ready", Text: "live session open"})

	readCtx, stopRead := context.WithCancel(ctx)
	defer stopRead()

	done := make(chan struct{})

	go func() {
		// Pump writes use Background: canceling Read's context closes the
		// browser socket (coder/websocket), so usage must be sent first.
		usage := pumpLiveEvents(context.Background(), conn, session)
		_ = session.Close()

		writeLiveSessionEnd(conn, usage)
		stopRead()
		close(done)
	}()

readLoop:
	for {
		typ, data, err := conn.Read(readCtx)
		if err != nil {
			break
		}

		switch typ {
		case websocket.MessageBinary:
			// After end_call the host closes the vendor session while the
			// browser may still flush mic frames. That is hangup, not a failure.
			if err := session.SendAudio(ctx, data); err != nil {
				break readLoop
			}
		case websocket.MessageText:
			var msg liveClientMsg
			if err := json.Unmarshal(data, &msg); err != nil {
				_ = writeLiveJSON(context.Background(), conn, liveServerMsg{Type: "error", Text: "bad client json"})

				continue
			}

			switch strings.ToLower(msg.Type) {
			case "text":
				err := session.SendText(ctx, msg.Text)
				if err == nil {
					continue
				}

				_ = writeLiveJSON(context.Background(), conn, liveServerMsg{Type: "error", Text: err.Error()})

				break readLoop
			case "hangup":
				break readLoop
			default:
				_ = writeLiveJSON(context.Background(), conn, liveServerMsg{Type: "error", Text: "unknown type"})
			}
		}
	}

	_ = session.Close()

	<-done
}

// writeLiveSessionEnd pushes usage then ended while the browser socket is still open.
func writeLiveSessionEnd(conn *websocket.Conn, usage aiprovider.RealtimeUsage) {
	bg := context.Background()
	_ = writeLiveJSON(bg, conn, liveServerMsg{
		Type:  "usage",
		Text:  formatRealtimeUsage(usage),
		Usage: &usage,
	})
	_ = writeLiveJSON(bg, conn, liveServerMsg{Type: "ended", Text: "live session ended"})
}

// pumpLiveEvents forwards session events to the browser until the session ends
// and returns the summed usage. The session ends with io.EOF; any other error
// is shown to the browser.
func pumpLiveEvents(ctx context.Context, conn *websocket.Conn, session aiprovider.RealtimeSession) aiprovider.RealtimeUsage {
	var usage aiprovider.RealtimeUsage

	for {
		ev, err := session.Recv(ctx)
		if errors.Is(err, io.EOF) {
			return usage
		}

		if err != nil {
			_ = writeLiveJSON(ctx, conn, liveServerMsg{Type: "error", Text: formatDemoErr(err)})

			return usage
		}

		switch ev.Type {
		case aiprovider.EventAudioOut:
			if len(ev.Audio) == 0 {
				continue
			}

			err = conn.Write(ctx, websocket.MessageBinary, ev.Audio)
		case aiprovider.EventTranscriptPartial:
			err = writeLiveJSON(ctx, conn, liveServerMsg{Type: "transcript_partial", Text: ev.Text, Role: string(ev.Role)})
		case aiprovider.EventTranscriptFinal:
			err = writeLiveJSON(ctx, conn, liveServerMsg{Type: "transcript_final", Text: ev.Text, Role: string(ev.Role)})
		case aiprovider.EventTurnComplete:
			err = writeLiveJSON(ctx, conn, liveServerMsg{Type: "turn_complete"})
		case aiprovider.EventInterrupted:
			err = writeLiveJSON(ctx, conn, liveServerMsg{Type: "interrupted"})
		case aiprovider.EventUsage:
			if u, ok := realtimeUsageOf(ev); ok {
				usage = addRealtimeUsage(usage, u)
				err = writeLiveJSON(ctx, conn, liveServerMsg{Type: "usage_delta", Text: formatUsageLine(u, usage)})
			}
		case aiprovider.EventToolCall:
			// Host-executed tools are swallowed by liveToolHost.
			// Without tools attached, surface the name for observability.
			text := ""
			if ev.ToolCall != nil {
				text = ev.ToolCall.Name
			}

			err = writeLiveJSON(ctx, conn, liveServerMsg{Type: "tool_call", Text: text})
		case aiprovider.EventUnspecified:
		}

		if err != nil {
			return usage
		}
	}
}

func writeLiveJSON(ctx context.Context, conn *websocket.Conn, msg liveServerMsg) error {
	payload, err := json.Marshal(msg)
	if err != nil {
		return err
	}

	return conn.Write(ctx, websocket.MessageText, payload)
}
