package cohere

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func rawReply(body string) func(http.ResponseWriter, string, map[string]any) {
	return func(w http.ResponseWriter, _ string, _ map[string]any) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, body)
	}
}

func streamOf(t *testing.T, h func(http.ResponseWriter, string, map[string]any)) aiprovider.LLMStream {
	t.Helper()

	s, err := llmFor(t, newVendor(t, h), aiprovider.Endpoint{}).Stream(context.Background(), aiprovider.LLMRequest{Messages: []aiprovider.Message{userText("hi")}})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = s.Close() })

	return s
}

// Only data lines matter: the event type is in the JSON. Anything else a proxy
// or the vendor puts into the stream must be skipped.
func TestStream_FramingNoiseIsSkipped(t *testing.T) {
	t.Parallel()

	body := ": keep-alive\r\n\r\n" +
		"event: message-start\r\ndata: " + evStart + "\r\n\r\n" +
		"data:" + textDelta("a") + "\n\n" + // no space after the colon
		"data: \n\n" + // empty payload
		"id: 7\nretry: 100\n\n" +
		`data: {"type":"debug","prompt":"x"}` + "\n\n" +
		`data: {"type":"citation-start","index":0}` + "\n\n" +
		`data: {"type":"content-delta"}` + "\n\n" + // no delta at all
		`data: {"type":"tool-call-delta","index":0}` + "\n\n" +
		`data: {"type":"tool-call-end","index":9}` + "\n\n" + // a call that never started
		"data: " + textDelta("b") + "\n\n" +
		"data: " + evEnd + "\n\n" +
		"data: [DONE]\n\n"

	events, err := drain(t, streamOf(t, rawReply(body)))
	if err != nil {
		t.Fatal(err)
	}

	last := events[len(events)-1]
	if last.Type != aiprovider.LLMEventCompleted || last.Response.Message.Text() != "ab" {
		t.Errorf("events = %+v, want the text \"ab\" completed", events)
	}
}

func TestStream_FailuresAreFailed(t *testing.T) {
	t.Parallel()

	tests := map[string]struct{ body, want string }{
		"done before message-end": {"data: " + evStart + "\n\ndata: [DONE]\n\n", "ended before message-end"},
		"cut before message-end":  {"data: " + evStart + "\n\n", "ended before message-end"},
		"malformed event":         {"data: {not json\n\n", "bad stream event"},
		"line over the limit":     {"data: " + strings.Repeat("x", maxEventLine+1) + "\n\n", "line is too long"},
		"unknown finish reason":   {"data: " + `{"type":"message-end","delta":{"finish_reason":"WEIRD"}}` + "\n\n", "unknown finish reason"},
		"error in message-end":    {"data: " + `{"type":"message-end","delta":{"error":"model crashed"}}` + "\n\n", "model crashed"},
	}

	for name, tt := range tests {
		events, err := drain(t, streamOf(t, rawReply(tt.body)))
		if !errors.Is(err, aiprovider.ErrFailed) || !strings.Contains(fmt.Sprint(err), tt.want) {
			t.Errorf("%s: err = %v, events = %+v, want ErrFailed with %q", name, err, events, tt.want)
		}
	}
}

// message-end without a reason is a normal end; without a delta it has no usage.
func TestStream_MessageEndDefaults(t *testing.T) {
	t.Parallel()

	for _, end := range []string{`{"type":"message-end"}`, `{"type":"message-end","delta":{}}`} {
		events, err := drain(t, streamOf(t, rawReply("data: "+textDelta("x")+"\n\ndata: "+end+"\n\n")))
		if err != nil {
			t.Fatal(err)
		}

		done := events[len(events)-1]
		if done.Response.FinishReason != aiprovider.FinishStop || done.Usage.PromptTokens != 0 {
			t.Errorf("end %s: finish = %v usage = %+v", end, done.Response.FinishReason, done.Usage)
		}
	}
}

// Events of a call without an index belong to call 0.
func TestStream_ToolCallWithoutIndex(t *testing.T) {
	t.Parallel()

	body := "data: " + `{"type":"tool-call-start","delta":{"message":{"tool_calls":{"id":"c1","type":"function","function":{"name":"find","arguments":""}}}}}` + "\n\n" +
		"data: " + `{"type":"tool-call-delta","delta":{"message":{"tool_calls":{"function":{"arguments":"{\"q\":1}"}}}}}` + "\n\n" +
		"data: " + `{"type":"tool-call-end"}` + "\n\n" +
		"data: " + `{"type":"message-end","delta":{"finish_reason":"TOOL_CALL"}}` + "\n\n"

	events, err := drain(t, streamOf(t, rawReply(body)))
	if err != nil {
		t.Fatal(err)
	}

	if events[0].ToolCall == nil || events[0].ToolCall.Name != "find" || string(events[0].ToolCall.Args) != `{"q":1}` {
		t.Errorf("events = %+v", events)
	}
}

func TestStream_RejectedOpenKeepsClassAndRetryAfter(t *testing.T) {
	t.Parallel()

	v := newVendor(t, func(w http.ResponseWriter, _ string, _ map[string]any) {
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"message":"slow down"}`)
	})

	_, err := llmFor(t, v, aiprovider.Endpoint{}).Stream(context.Background(), aiprovider.LLMRequest{Messages: []aiprovider.Message{userText("hi")}})
	if d, ok := aiprovider.RetryAfter(err); !errors.Is(err, aiprovider.ErrQuotaExceeded) || !ok || d != 5*time.Second {
		t.Errorf("err = %v, retry-after = %v %v", err, d, ok)
	}
}

// ---- unary edge cases ----

func TestAPI_BadOriginIsAFailure(t *testing.T) {
	t.Parallel()

	err := newAPI(nil, "https://bad host", "k").call(context.Background(), "/v2/chat", chatBody(), &chatResponse{})
	if !errors.Is(mapError(err), aiprovider.ErrFailed) {
		t.Errorf("err = %v, want ErrFailed", err)
	}
}

func TestStatusErrorText(t *testing.T) {
	t.Parallel()

	if got := (&statusError{status: 502}).Error(); got != "cohere: HTTP 502" {
		t.Errorf("text = %q", got)
	}
}

// endless is `{"a":"` followed by x forever.
type endless struct{ sent bool }

func (e *endless) Read(p []byte) (int, error) {
	if !e.sent {
		e.sent = true

		return copy(p, `{"a":"`), nil
	}

	for i := range p {
		p[i] = 'x'
	}

	return len(p), nil
}

func TestDecode_Limits(t *testing.T) {
	t.Parallel()

	var out map[string]any

	if err := decodeLimit(&endless{}, &out, 1024); !errors.Is(err, aiprovider.ErrFailed) || !strings.Contains(fmt.Sprint(err), "too large") {
		t.Errorf("endless body: err = %v, want a too-large failure", err)
	}

	// The caller's deadline stays a deadline.
	if err := decode(errReader{context.DeadlineExceeded}, &out); !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, aiprovider.ErrFailed) {
		t.Errorf("deadline: err = %v", err)
	}
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

func TestFactory_RejectsBadOriginAndTier(t *testing.T) {
	t.Parallel()

	key := aiprovider.Credential{Kind: aiprovider.CredentialAPIKey, Secret: "k"}

	if _, err := newFactory(nil).api(aiprovider.TierConsumer, aiprovider.Endpoint{EffectiveModel: "m", BaseURL: "http://insecure.example"}, key); !errors.Is(err, aiprovider.ErrInvalidRequest) {
		t.Errorf("http origin: err = %v, want ErrInvalidRequest", err)
	}

	if _, err := newFactory(nil).api(aiprovider.Tier("moon"), aiprovider.Endpoint{EffectiveModel: "m"}, key); !errors.Is(err, aiprovider.ErrInvalidRequest) {
		t.Errorf("unknown tier: err = %v, want ErrInvalidRequest", err)
	}
}

func TestTranscribe_UnreadableAudioIsAFailureWithoutACall(t *testing.T) {
	t.Parallel()

	c, v := transcriber(t, replyText("x"))

	_, _, err := c.Transcribe(context.Background(), aiprovider.TranscribeRequest{Audio: errReader{errors.New("disk gone")}, MIME: "audio/wav", Language: "en"})
	if !errors.Is(err, aiprovider.ErrFailed) || v.calls() != 0 {
		t.Errorf("err = %v, calls = %d, want ErrFailed and no call", err, v.calls())
	}
}

func TestTranscribe_BadAnswerIsAFailure(t *testing.T) {
	t.Parallel()

	c, _ := transcriber(t, func(w http.ResponseWriter, _ string, _ map[string]any) { _, _ = io.WriteString(w, `{"text":`) })

	if _, _, err := c.Transcribe(context.Background(), aiprovider.TranscribeRequest{Audio: strings.NewReader("a"), MIME: "audio/wav", Language: "en"}); !errors.Is(err, aiprovider.ErrFailed) {
		t.Errorf("err = %v, want ErrFailed", err)
	}
}
